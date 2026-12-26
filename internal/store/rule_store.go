package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/ncruces/go-sqlite3"
	sqlitedriver "github.com/ncruces/go-sqlite3/driver"
	"github.com/thedavidweng/money/internal/core"
)

func listRules(ctx context.Context, q sqlExecer) ([]core.Rule, error) {
	rows, err := q.QueryContext(ctx, `
SELECT id, name, condition_field, condition_op, condition_value, action_type, action_value, priority, enabled, created_at, updated_at
FROM rules
WHERE enabled = 1
ORDER BY priority DESC, created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var rules []core.Rule
	for rows.Next() {
		var r core.Rule
		var enabled int
		if err := rows.Scan(&r.ID, &r.Name, &r.ConditionField, &r.ConditionOp, &r.ConditionValue, &r.ActionType, &r.ActionValue, &r.Priority, &enabled, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		r.Enabled = enabled == 1
		rules = append(rules, r)
	}
	return rules, rows.Err()
}

func (s *SQLiteStore) ListRules(ctx context.Context) ([]core.Rule, error) {
	return listRules(ctx, s.db)
}

func (s *SQLiteStore) CreateRule(ctx context.Context, in *core.Rule) (core.Rule, error) {
	rule := *in
	now := time.Now().UTC().Format(time.RFC3339)
	if rule.ID == "" {
		id, err := core.NewLocalID("rule_")
		if err != nil {
			return core.Rule{}, err
		}
		rule.ID = id
	}
	if rule.CreatedAt == "" {
		rule.CreatedAt = now
	}
	if rule.UpdatedAt == "" {
		rule.UpdatedAt = now
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO rules (id, name, condition_field, condition_op, condition_value, action_type, action_value, priority, enabled, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rule.ID, rule.Name, rule.ConditionField, rule.ConditionOp, rule.ConditionValue, rule.ActionType, rule.ActionValue, rule.Priority, boolInt(rule.Enabled), rule.CreatedAt, rule.UpdatedAt)
	if err != nil {
		return core.Rule{}, err
	}
	return rule, nil
}

func (s *SQLiteStore) UpdateRule(ctx context.Context, rule *core.Rule) (core.Rule, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.ExecContext(ctx, `
UPDATE rules SET name = ?, condition_field = ?, condition_op = ?, condition_value = ?, action_type = ?, action_value = ?, priority = ?, enabled = ?, updated_at = ?
WHERE id = ?`,
		rule.Name, rule.ConditionField, rule.ConditionOp, rule.ConditionValue, rule.ActionType, rule.ActionValue, rule.Priority, boolInt(rule.Enabled), now, rule.ID)
	if err != nil {
		return core.Rule{}, err
	}
	return *rule, nil
}

func (s *SQLiteStore) DeleteRule(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM rules WHERE id = ?`, id)
	return err
}

func (s *SQLiteStore) ApplyRules(ctx context.Context) (core.ApplyRulesResult, error) {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return core.ApplyRulesResult{}, err
	}
	defer func() { _ = conn.Close() }()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return core.ApplyRulesResult{}, err
	}
	defer func() { _ = tx.Rollback() }()

	rules, err := listRules(ctx, tx)
	if err != nil {
		return core.ApplyRulesResult{}, err
	}
	compiled := compileRules(rules)
	matched := 0
	if len(compiled) != 0 {
		if err := s.resolveRuleCategoryNames(ctx, tx, compiled); err != nil {
			return core.ApplyRulesResult{}, err
		}
		var updates [][]int64
		var unknownActions []bool
		matched, updates, unknownActions, err = s.scanRuleMatches(ctx, conn, tx, compiled)
		if err != nil {
			return core.ApplyRulesResult{}, err
		}
		for i := range compiled {
			if unknownActions[i] {
				return core.ApplyRulesResult{}, fmt.Errorf("unknown rule action type: %s", compiled[i].rule.ActionType)
			}
		}
		changed := false
		for i := range updates {
			if len(updates[i]) != 0 {
				changed = true
				break
			}
		}
		if changed {
			if err := s.applyRuleUpdates(ctx, tx, compiled, updates); err != nil {
				return core.ApplyRulesResult{}, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return core.ApplyRulesResult{}, err
	}
	return core.ApplyRulesResult{TransactionsUpdated: matched}, nil
}

type compiledRule struct {
	rule           core.Rule
	conditionBytes []byte
	actionBytes    []byte
	categoryName   sql.NullString
	categoryBytes  []byte
}

func compileRules(rules []core.Rule) []compiledRule {
	compiled := make([]compiledRule, 0, len(rules))
	for i := range rules {
		rule := rules[i]
		if rule.ConditionField != "merchant_name" && rule.ConditionField != "name" {
			continue
		}
		if rule.ConditionOp != "contains" && rule.ConditionOp != "equals" {
			continue
		}
		compiled = append(compiled, compiledRule{rule: rule, conditionBytes: asciiLowerBytes(rule.ConditionValue), actionBytes: []byte(rule.ActionValue)})
	}
	return compiled
}

func (s *SQLiteStore) resolveRuleCategoryNames(ctx context.Context, tx *sql.Tx, compiled []compiledRule) error {
	ids := make([]string, 0, len(compiled))
	seen := make(map[string]struct{}, len(compiled))
	for i := range compiled {
		if compiled[i].rule.ActionType != "set_category" {
			continue
		}
		id := compiled[i].rule.ActionValue
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil
	}
	names := make(map[string]sql.NullString, len(ids))
	if len(ids) == 1 {
		stmt, err := s.txStmt(ctx, tx, "rule-category-name", 1, func(int) string {
			return `SELECT name FROM categories WHERE id = ?`
		})
		if err != nil {
			return err
		}
		var name sql.NullString
		if err := stmt.QueryRowContext(ctx, ids[0]).Scan(&name); err != nil {
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		} else if name.String == "" {
			name.Valid = false
		}
		names[ids[0]] = name
	} else {
		for start := 0; start < len(ids); start += 250 {
			end := min(start+250, len(ids))
			chunk := ids[start:end]
			args := make([]any, len(chunk))
			for i, id := range chunk {
				args[i] = id
			}
			stmt, err := s.txStmt(ctx, tx, "rule-category-names", len(chunk), func(rows int) string {
				return `SELECT id, name FROM categories WHERE id IN (` + s.stmts.placeholderList(rows) + `)`
			})
			if err != nil {
				return err
			}
			rows, err := stmt.QueryContext(ctx, args...)
			if err != nil {
				return err
			}
			for rows.Next() {
				var id string
				var name sql.NullString
				if err := rows.Scan(&id, &name); err != nil {
					_ = rows.Close()
					return err
				}
				if name.String == "" {
					name.Valid = false
				}
				names[id] = name
			}
			if err := rows.Err(); err != nil {
				_ = rows.Close()
				return err
			}
			if err := rows.Close(); err != nil {
				return err
			}
		}
	}
	for i := range compiled {
		if compiled[i].rule.ActionType == "set_category" {
			compiled[i].categoryName = names[compiled[i].rule.ActionValue]
			compiled[i].categoryBytes = []byte(compiled[i].categoryName.String)
		}
	}
	return nil
}

type ruleTransactionRow struct {
	rowid          int64
	merchantName   sql.RawBytes
	name           sql.RawBytes
	categoryID     sql.RawBytes
	categoryName   sql.RawBytes
	categorySource sql.RawBytes
	note           sql.RawBytes
}

type ruleScanPlan struct {
	sql      string
	merchant bool
	name     bool
	category bool
	note     bool
}

func newRuleScanPlan(compiled []compiledRule) ruleScanPlan {
	var plan ruleScanPlan
	for i := range compiled {
		rule := &compiled[i].rule
		if rule.ConditionField == "merchant_name" {
			plan.merchant = true
		} else {
			plan.name = true
		}
		switch rule.ActionType {
		case "set_category":
			plan.category = true
		case "set_note":
			plan.note = true
		}
	}
	columns := "rowid"
	if plan.merchant {
		columns += ", merchant_name"
	}
	if plan.name {
		columns += ", name"
	}
	if plan.category {
		columns += ", category_id, category_name, category_source"
	}
	if plan.note {
		columns += ", note"
	}
	plan.sql = `SELECT ` + columns + `
FROM transactions NOT INDEXED
WHERE removed = 0 AND rowid > ?
ORDER BY rowid
LIMIT ?`
	return plan
}

func (plan *ruleScanPlan) cacheKey() int {
	key := 0
	if plan.merchant {
		key |= 1
	}
	if plan.name {
		key |= 2
	}
	if plan.category {
		key |= 4
	}
	if plan.note {
		key |= 8
	}
	return key
}

func scanRuleRow(rows *sql.Rows, plan *ruleScanPlan, row *ruleTransactionRow) error {
	var dest [7]any
	count := 0
	dest[count] = &row.rowid
	count++
	if plan.merchant {
		dest[count] = &row.merchantName
		count++
	}
	if plan.name {
		dest[count] = &row.name
		count++
	}
	if plan.category {
		dest[count] = &row.categoryID
		dest[count+1] = &row.categoryName
		dest[count+2] = &row.categorySource
		count += 3
	}
	if plan.note {
		dest[count] = &row.note
		count++
	}
	return rows.Scan(dest[:count]...)
}

var errRawSQLiteScanUnsupported = errors.New("sqlite driver does not expose a raw connection")

func scanRuleRowValues(compiled []compiledRule, row *ruleTransactionRow, updates [][]int64, unknownActions []bool) int {
	ruleIdx := firstCompiledRuleMatch(compiled, row)
	if ruleIdx < 0 {
		return 0
	}
	actionType := compiled[ruleIdx].rule.ActionType
	if actionType != "set_category" && actionType != "set_note" {
		unknownActions[ruleIdx] = true
		return 1
	}
	if !compiledRuleUnchanged(&compiled[ruleIdx], row) {
		updates[ruleIdx] = append(updates[ruleIdx], row.rowid)
	}
	return 1
}

func scanNativeRuleRow(stmt *sqlite3.Stmt, plan *ruleScanPlan, row *ruleTransactionRow) {
	count := 1
	row.rowid = stmt.ColumnInt64(0)
	if plan.merchant {
		row.merchantName = sql.RawBytes(stmt.ColumnRawText(count))
		count++
	}
	if plan.name {
		row.name = sql.RawBytes(stmt.ColumnRawText(count))
		count++
	}
	if plan.category {
		row.categoryID = sql.RawBytes(stmt.ColumnRawText(count))
		row.categoryName = sql.RawBytes(stmt.ColumnRawText(count + 1))
		row.categorySource = sql.RawBytes(stmt.ColumnRawText(count + 2))
		count += 3
	}
	if plan.note {
		row.note = sql.RawBytes(stmt.ColumnRawText(count))
	}
}

func (s *SQLiteStore) scanRuleMatchesNative(ctx context.Context, conn *sqlite3.Conn, compiled []compiledRule, plan *ruleScanPlan, updates [][]int64, unknownActions []bool) (int, error) {
	stmt, err := s.nativeStmt(conn, "rule-scan", plan.cacheKey(), func(int) string { return plan.sql })
	if err != nil {
		return 0, err
	}
	defer func() { _ = stmt.Reset() }()

	oldInterrupt := conn.SetInterrupt(ctx)
	defer conn.SetInterrupt(oldInterrupt)

	const chunkSize = 2000
	lastRowID := int64(0)
	matched := 0
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if err := stmt.Reset(); err != nil {
			return 0, err
		}
		if err := stmt.BindInt64(1, lastRowID); err != nil {
			return 0, err
		}
		if err := stmt.BindInt(2, chunkSize); err != nil {
			return 0, err
		}
		count := 0
		maxRowID := lastRowID
		var row ruleTransactionRow
		for stmt.Step() {
			row = ruleTransactionRow{}
			scanNativeRuleRow(stmt, plan, &row)
			count++
			maxRowID = row.rowid
			matched += scanRuleRowValues(compiled, &row, updates, unknownActions)
		}
		if err := stmt.Err(); err != nil {
			return 0, err
		}
		if count < chunkSize {
			break
		}
		lastRowID = maxRowID
	}
	return matched, nil
}

func scanRuleMatchesSQL(ctx context.Context, stmt *sql.Stmt, compiled []compiledRule, plan *ruleScanPlan, updates [][]int64, unknownActions []bool) (int, error) {
	const chunkSize = 2000
	lastRowID := int64(0)
	matched := 0
	for {
		rows, err := stmt.QueryContext(ctx, lastRowID, chunkSize)
		if err != nil {
			return 0, err
		}
		count := 0
		maxRowID := lastRowID
		var row ruleTransactionRow
		for rows.Next() {
			row = ruleTransactionRow{}
			if err := scanRuleRow(rows, plan, &row); err != nil {
				_ = rows.Close()
				return 0, err
			}
			count++
			maxRowID = row.rowid
			matched += scanRuleRowValues(compiled, &row, updates, unknownActions)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return 0, err
		}
		if err := rows.Close(); err != nil {
			return 0, err
		}
		if count < chunkSize {
			break
		}
		lastRowID = maxRowID
	}
	return matched, nil
}

func (s *SQLiteStore) scanRuleMatches(ctx context.Context, conn *sql.Conn, tx *sql.Tx, compiled []compiledRule) (matched int, updates [][]int64, unknownActions []bool, err error) {
	updates = make([][]int64, len(compiled))
	unknownActions = make([]bool, len(compiled))
	plan := newRuleScanPlan(compiled)

	nativeErr := conn.Raw(func(driverConn any) error {
		rawDriverConn, ok := driverConn.(sqlitedriver.Conn)
		if !ok {
			return errRawSQLiteScanUnsupported
		}
		var err error
		matched, err = s.scanRuleMatchesNative(ctx, rawDriverConn.Raw(), compiled, &plan, updates, unknownActions)
		return err
	})
	if nativeErr == nil {
		return matched, updates, unknownActions, nil
	}
	if !errors.Is(nativeErr, errRawSQLiteScanUnsupported) {
		return 0, nil, nil, nativeErr
	}

	stmt, err := s.txStmt(ctx, tx, "rule-scan", plan.cacheKey(), func(int) string { return plan.sql })
	if err != nil {
		return 0, nil, nil, err
	}
	matched, err = scanRuleMatchesSQL(ctx, stmt, compiled, &plan, updates, unknownActions)
	if err != nil {
		return 0, nil, nil, err
	}
	return matched, updates, unknownActions, nil
}

func firstCompiledRuleMatch(compiled []compiledRule, row *ruleTransactionRow) int {
	for i := range compiled {
		rule := &compiled[i]
		var value sql.RawBytes
		if rule.rule.ConditionField == "merchant_name" {
			if row.merchantName == nil {
				continue
			}
			value = row.merchantName
		} else {
			if row.name == nil {
				continue
			}
			value = row.name
		}
		if rule.rule.ConditionOp == "contains" {
			if containsASCIIBytes(value, rule.conditionBytes) {
				return i
			}
			continue
		}
		if equalsASCIIBytes(value, rule.conditionBytes) {
			return i
		}
	}
	return -1
}

func compiledRuleUnchanged(rule *compiledRule, row *ruleTransactionRow) bool {
	switch rule.rule.ActionType {
	case "set_category":
		return row.categoryID != nil && bytes.Equal(row.categoryID, rule.actionBytes) &&
			ruleCategoryNameEquals(row.categoryName, rule.categoryName, rule.categoryBytes) && rawBytesEqualString(row.categorySource, "local")
	case "set_note":
		return row.note != nil && bytes.Equal(row.note, rule.actionBytes)
	default:
		return false
	}
}

func ruleCategoryNameEquals(value sql.RawBytes, target sql.NullString, targetBytes []byte) bool {
	if !target.Valid {
		return value == nil
	}
	return value != nil && bytes.Equal(value, targetBytes)
}

func rawBytesEqualString(value sql.RawBytes, target string) bool {
	if len(value) != len(target) {
		return false
	}
	for i := 0; i < len(value); i++ {
		if value[i] != target[i] {
			return false
		}
	}
	return true
}

func (s *SQLiteStore) applyRuleUpdates(ctx context.Context, tx *sql.Tx, compiled []compiledRule, updates [][]int64) error {
	const chunkSize = 1000
	for ruleIdx, rowids := range updates {
		if len(rowids) == 0 {
			continue
		}
		rule := &compiled[ruleIdx]
		for start := 0; start < len(rowids); start += chunkSize {
			end := min(start+chunkSize, len(rowids))
			chunk := rowids[start:end]
			var sqlText string
			args := make([]any, 0, len(chunk)+2)
			switch rule.rule.ActionType {
			case "set_category":
				sqlText = s.stmts.sqlText("rule-update-category", len(chunk), ruleCategoryUpdateSQL)
				args = append(args, rule.rule.ActionValue, nullStringValue(rule.categoryName))
			case "set_note":
				sqlText = s.stmts.sqlText("rule-update-note", len(chunk), ruleNoteUpdateSQL)
				args = append(args, rule.rule.ActionValue)
			default:
				return fmt.Errorf("unknown rule action type: %s", rule.rule.ActionType)
			}
			for _, rowid := range chunk {
				args = append(args, rowid)
			}
			if _, err := tx.ExecContext(ctx, sqlText, args...); err != nil {
				return err
			}
		}
	}
	return nil
}

func ruleCategoryUpdateSQL(rows int) string {
	return `UPDATE transactions SET category_id = ?, category_name = ?, category_source = 'local' WHERE rowid IN (` + placeholderCSV(rows) + `)`
}

func ruleNoteUpdateSQL(rows int) string {
	return `UPDATE transactions SET note = ? WHERE rowid IN (` + placeholderCSV(rows) + `)`
}

func asciiLowerBytes(value string) []byte {
	buf := []byte(value)
	for i, c := range buf {
		buf[i] = asciiLowerByte(c)
	}
	return buf
}

func asciiLowerByte(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

func equalsASCIIBytes(value sql.RawBytes, lowercaseNeedle []byte) bool {
	if len(value) != len(lowercaseNeedle) {
		return false
	}
	if !hasASCIIUpper(value) {
		return bytes.Equal(value, lowercaseNeedle)
	}
	for i := 0; i < len(value); i++ {
		if asciiLowerByte(value[i]) != lowercaseNeedle[i] {
			return false
		}
	}
	return true
}

func containsASCIIBytes(value sql.RawBytes, lowercaseNeedle []byte) bool {
	if i := bytes.IndexByte(lowercaseNeedle, 0); i >= 0 {
		lowercaseNeedle = lowercaseNeedle[:i]
	}
	if i := bytes.IndexByte(value, 0); i >= 0 {
		value = value[:i]
	}
	if len(lowercaseNeedle) == 0 {
		return true
	}
	if len(lowercaseNeedle) > len(value) {
		return false
	}
	if !hasASCIIUpper(value) {
		return bytes.Contains(value, lowercaseNeedle)
	}
	first := lowercaseNeedle[0]
	for start := 0; start+len(lowercaseNeedle) <= len(value); start++ {
		if asciiLowerByte(value[start]) != first {
			continue
		}
		if equalsASCIIBytes(value[start:start+len(lowercaseNeedle)], lowercaseNeedle) {
			return true
		}
	}
	return false
}

func hasASCIIUpper(value []byte) bool {
	for _, c := range value {
		if c >= 'A' && c <= 'Z' {
			return true
		}
	}
	return false
}
