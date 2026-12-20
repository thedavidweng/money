package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/thedavidweng/money/internal/core"
)

func (s *SQLiteStore) ListRules(ctx context.Context) ([]core.Rule, error) {
	rows, err := s.db.QueryContext(ctx, `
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
	rules, err := s.ListRules(ctx)
	if err != nil {
		return core.ApplyRulesResult{}, err
	}
	compiled := compileRules(rules)
	if len(compiled) == 0 {
		return core.ApplyRulesResult{}, nil
	}

	matchCounts := make([]int, len(compiled))
	pendingCounts := make([]int, len(compiled))
	matched := 0
	for i := range compiled {
		whereSQL, whereArgs := compiledRuleMatchWhere(compiled, i)
		noChangeSQL, noChangeArgs, actionKnown := compiledRuleNoChange(&compiled[i].rule)
		countArgs := append(append([]any{}, noChangeArgs...), whereArgs...)
		query := `SELECT count(*), COALESCE(sum(CASE WHEN NOT (` + noChangeSQL + `) THEN 1 ELSE 0 END), 0) FROM transactions t WHERE ` + whereSQL
		if err := s.db.QueryRowContext(ctx, query, countArgs...).Scan(&matchCounts[i], &pendingCounts[i]); err != nil {
			return core.ApplyRulesResult{}, err
		}
		if matchCounts[i] > 0 && !actionKnown {
			return core.ApplyRulesResult{}, fmt.Errorf("unknown rule action type: %s", compiled[i].rule.ActionType)
		}
		matched += matchCounts[i]
	}
	if matched == 0 {
		return core.ApplyRulesResult{}, nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return core.ApplyRulesResult{}, err
	}
	defer func() { _ = tx.Rollback() }()
	for ruleIdx := range compiled {
		if matchCounts[ruleIdx] == 0 {
			continue
		}
		if pendingCounts[ruleIdx] == 0 {
			continue
		}
		if err := applyRuleActionTx(ctx, tx, compiled, ruleIdx, matchCounts[ruleIdx]); err != nil {
			return core.ApplyRulesResult{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return core.ApplyRulesResult{}, err
	}
	return core.ApplyRulesResult{TransactionsUpdated: matched}, nil
}

type compiledRule struct {
	rule           core.Rule
	conditionSQL   string
	conditionValue string
}

func compileRules(rules []core.Rule) []compiledRule {
	allowedFields := map[string]string{
		"merchant_name": "t.merchant_name",
		"name":          "t.name",
	}
	compiled := make([]compiledRule, 0, len(rules))
	for i := range rules {
		rule := rules[i]
		col, ok := allowedFields[rule.ConditionField]
		if !ok {
			continue
		}
		var condition string
		value := rule.ConditionValue
		switch rule.ConditionOp {
		case "contains":
			value = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(rule.ConditionValue)
			condition = fmt.Sprintf("LOWER(%s) LIKE '%%' || LOWER(?) || '%%' ESCAPE '\\'", col)
		case "equals":
			condition = fmt.Sprintf("LOWER(%s) = LOWER(?)", col)
		default:
			continue
		}
		compiled = append(compiled, compiledRule{rule: rule, conditionSQL: condition, conditionValue: value})
	}
	return compiled
}

func compiledRuleMatchWhere(compiled []compiledRule, ruleIdx int) (where string, args []any) {
	rule := compiled[ruleIdx]
	args = []any{rule.conditionValue}
	where = "t.removed = 0 AND (" + rule.conditionSQL + ")"
	if ruleIdx > 0 {
		higher := make([]string, ruleIdx)
		for i := 0; i < ruleIdx; i++ {
			higher[i] = "COALESCE((" + compiled[i].conditionSQL + "), 0)"
			args = append(args, compiled[i].conditionValue)
		}
		where += " AND NOT (" + strings.Join(higher, " OR ") + ")"
	}
	return where, args
}

func compiledRuleNoChange(rule *core.Rule) (condition string, args []any, known bool) {
	switch rule.ActionType {
	case "set_category":
		return `(category_id IS ? AND category_name IS NULLIF((SELECT name FROM categories WHERE id = ?), '') AND category_source = 'local')`, []any{rule.ActionValue, rule.ActionValue}, true
	case "set_note":
		return `note IS ?`, []any{rule.ActionValue}, true
	default:
		return `0`, nil, false
	}
}

func applyRuleActionTx(ctx context.Context, tx *sql.Tx, compiled []compiledRule, ruleIdx, matchCount int) error {
	rule := &compiled[ruleIdx].rule
	var setSQL string
	var noChangeSQL string
	var setArgs, noChangeArgs []any
	switch rule.ActionType {
	case "set_category":
		setSQL = `category_id = ?, category_name = NULLIF((SELECT name FROM categories WHERE id = ?), ''), category_source = 'local'`
		noChangeSQL = ` AND (category_id IS NOT ? OR category_name IS NOT NULLIF((SELECT name FROM categories WHERE id = ?), '') OR category_source != 'local')`
		setArgs = []any{rule.ActionValue, rule.ActionValue}
		noChangeArgs = []any{rule.ActionValue, rule.ActionValue}
	case "set_note":
		setSQL = `note = ?`
		noChangeSQL = ` AND note IS NOT ?`
		setArgs = []any{rule.ActionValue}
		noChangeArgs = []any{rule.ActionValue}
	default:
		return fmt.Errorf("unknown rule action type: %s", rule.ActionType)
	}

	whereSQL, whereArgs := compiledRuleMatchWhere(compiled, ruleIdx)
	const chunkSize = 1000
	lastRowID := int64(0)
	for remaining := matchCount; remaining > 0; remaining -= chunkSize {
		limit := min(chunkSize, remaining)
		selectSQL := `SELECT rowid FROM transactions t WHERE ` + whereSQL + ` AND t.rowid > ? ORDER BY t.rowid LIMIT ?`
		selectArgs := append(append([]any{}, whereArgs...), lastRowID, limit)
		var maxRowID int64
		if err := tx.QueryRowContext(ctx, `SELECT max(rowid) FROM (`+selectSQL+`)`, selectArgs...).Scan(&maxRowID); err != nil {
			return err
		}
		updateArgs := append(append([]any{}, setArgs...), whereArgs...)
		updateArgs = append(updateArgs, lastRowID, limit)
		updateSQL := `UPDATE transactions
SET ` + setSQL + `
WHERE rowid IN (` + selectSQL + `)` + noChangeSQL
		updateArgs = append(updateArgs, noChangeArgs...)
		if _, err := tx.ExecContext(ctx, updateSQL, updateArgs...); err != nil {
			return err
		}
		lastRowID = maxRowID
	}
	return nil
}
