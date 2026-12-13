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
	if len(rules) == 0 {
		return core.ApplyRulesResult{}, nil
	}

	var caseArgs []any
	var whereArgs []any
	var conditions []string
	var caseClauses []string
	allowedFields := map[string]string{
		"merchant_name": "t.merchant_name",
		"name":          "t.name",
	}
	for i := range rules {
		rule := &rules[i]
		col, ok := allowedFields[rule.ConditionField]
		if !ok {
			continue
		}
		var cond string
		var val string
		switch rule.ConditionOp {
		case "contains":
			val = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(rule.ConditionValue)
			cond = fmt.Sprintf("LOWER(%s) LIKE '%%' || LOWER(?) || '%%' ESCAPE '\\'", col)
		case "equals":
			val = rule.ConditionValue
			cond = fmt.Sprintf("LOWER(%s) = LOWER(?)", col)
		default:
			continue
		}
		caseArgs = append(caseArgs, val)
		whereArgs = append(whereArgs, val)
		conditions = append(conditions, "("+cond+")")
		caseClauses = append(caseClauses, fmt.Sprintf("WHEN %s THEN %d", cond, i))
	}

	if len(conditions) == 0 {
		return core.ApplyRulesResult{}, nil
	}

	query := fmt.Sprintf(`
SELECT t.id, %s AS rule_idx
FROM transactions t
WHERE t.removed = 0 AND (%s)
`, "CASE "+strings.Join(caseClauses, " ")+" END", strings.Join(conditions, " OR "))

	rows, err := s.db.QueryContext(ctx, query, append(caseArgs, whereArgs...)...)
	if err != nil {
		return core.ApplyRulesResult{}, err
	}
	matchesByRule := make(map[int][]string)
	updated := 0
	for rows.Next() {
		var txID string
		var ruleIdx int
		if err := rows.Scan(&txID, &ruleIdx); err != nil {
			_ = rows.Close()
			return core.ApplyRulesResult{}, err
		}
		matchesByRule[ruleIdx] = append(matchesByRule[ruleIdx], txID)
		updated++
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return core.ApplyRulesResult{}, err
	}
	if err := rows.Close(); err != nil {
		return core.ApplyRulesResult{}, err
	}
	if updated == 0 {
		return core.ApplyRulesResult{}, nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return core.ApplyRulesResult{}, err
	}
	defer func() { _ = tx.Rollback() }()

	for ruleIdx := range rules {
		txIDs := matchesByRule[ruleIdx]
		if len(txIDs) == 0 {
			continue
		}
		if err := applyRuleActionTx(ctx, tx, txIDs, &rules[ruleIdx]); err != nil {
			return core.ApplyRulesResult{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return core.ApplyRulesResult{}, err
	}
	return core.ApplyRulesResult{TransactionsUpdated: updated}, nil
}

func applyRuleActionTx(ctx context.Context, tx *sql.Tx, txIDs []string, rule *core.Rule) error {
	var updateSQL string
	args := []any{}
	switch rule.ActionType {
	case "set_category":
		var categoryName string
		_ = tx.QueryRowContext(ctx, `SELECT name FROM categories WHERE id = ?`, rule.ActionValue).Scan(&categoryName)
		updateSQL = `UPDATE transactions SET category_id = ?, category_name = NULLIF(?, ''), category_source = 'local' WHERE id IN (%s)`
		args = append(args, rule.ActionValue, categoryName)
	case "set_note":
		updateSQL = `UPDATE transactions SET note = ? WHERE id IN (%s)`
		args = append(args, rule.ActionValue)
	default:
		return fmt.Errorf("unknown rule action type: %s", rule.ActionType)
	}
	for start := 0; start < len(txIDs); start += 500 {
		end := min(start+500, len(txIDs))
		chunk := txIDs[start:end]
		chunkArgs := append([]any{}, args...)
		placeholders := make([]string, len(chunk))
		for i, txID := range chunk {
			placeholders[i] = "?"
			chunkArgs = append(chunkArgs, txID)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(updateSQL, strings.Join(placeholders, ",")), chunkArgs...); err != nil {
			return err
		}
	}
	return nil
}
