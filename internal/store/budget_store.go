package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/thedavidweng/money/internal/core"
)

func (s *SQLiteStore) ListBudgets(ctx context.Context) ([]core.Budget, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, name, currency, period, start_date, end_date, created_at, updated_at
FROM budgets
ORDER BY start_date DESC, name ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	budgets := []core.Budget{}
	for rows.Next() {
		var b core.Budget
		if err := rows.Scan(&b.ID, &b.Name, &b.Currency, &b.Period, &b.StartDate, &b.EndDate, &b.CreatedAt, &b.UpdatedAt); err != nil {
			return nil, err
		}
		budgets = append(budgets, b)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(budgets) == 0 {
		return budgets, nil
	}
	ids := make([]any, len(budgets))
	placeholders := make([]string, len(budgets))
	categoryMap := make(map[string][]core.BudgetCategory, len(budgets))
	for i := range budgets {
		ids[i] = budgets[i].ID
		placeholders[i] = "?"
		categoryMap[budgets[i].ID] = []core.BudgetCategory{}
	}
	categoryQuery := `
SELECT id, budget_id, category_id, name, limit_minor_units, currency, created_at, updated_at
FROM budget_categories
WHERE budget_id IN (` + strings.Join(placeholders, ",") + `)
ORDER BY budget_id ASC, name ASC, id ASC`
	categoryRows, err := s.db.QueryContext(ctx, categoryQuery, ids...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = categoryRows.Close() }()
	for categoryRows.Next() {
		var bc core.BudgetCategory
		var categoryID sql.NullString
		if err := categoryRows.Scan(&bc.ID, &bc.BudgetID, &categoryID, &bc.Name, &bc.LimitMinorUnits, &bc.Currency, &bc.CreatedAt, &bc.UpdatedAt); err != nil {
			return nil, err
		}
		bc.CategoryID = stringPtr(categoryID)
		bc.Limit = core.FormatMinorUnits(bc.LimitMinorUnits, bc.Currency)
		categoryMap[bc.BudgetID] = append(categoryMap[bc.BudgetID], bc)
	}
	if err := categoryRows.Err(); err != nil {
		return nil, err
	}
	for i := range budgets {
		budgets[i].Categories = categoryMap[budgets[i].ID]
	}
	return budgets, nil
}

func (s *SQLiteStore) GetBudget(ctx context.Context, id string) (core.Budget, error) {
	var b core.Budget
	if err := s.db.QueryRowContext(ctx, `
SELECT id, name, currency, period, start_date, end_date, created_at, updated_at
FROM budgets WHERE id = ?`, id).Scan(&b.ID, &b.Name, &b.Currency, &b.Period, &b.StartDate, &b.EndDate, &b.CreatedAt, &b.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return core.Budget{}, fmt.Errorf("budget %s not found", id)
		}
		return core.Budget{}, err
	}
	cats, err := s.ListBudgetCategories(ctx, b.ID)
	if err != nil {
		return core.Budget{}, err
	}
	b.Categories = cats
	return b, nil
}

func (s *SQLiteStore) CreateBudget(ctx context.Context, in *core.Budget) (core.Budget, error) {
	budget := *in
	now := time.Now().UTC().Format(time.RFC3339)
	if budget.ID == "" {
		id, err := core.NewLocalID("bdg_")
		if err != nil {
			return core.Budget{}, err
		}
		budget.ID = id
	}
	if budget.CreatedAt == "" {
		budget.CreatedAt = now
	}
	if budget.UpdatedAt == "" {
		budget.UpdatedAt = now
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO budgets (id, name, currency, period, start_date, end_date, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		budget.ID, budget.Name, budget.Currency, budget.Period, budget.StartDate, budget.EndDate, budget.CreatedAt, budget.UpdatedAt)
	if err != nil {
		return core.Budget{}, err
	}
	return budget, nil
}

func (s *SQLiteStore) UpdateBudget(ctx context.Context, budget *core.Budget) (core.Budget, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.ExecContext(ctx, `
UPDATE budgets SET name = ?, currency = ?, period = ?, start_date = ?, end_date = ?, updated_at = ?
WHERE id = ?`,
		budget.Name, budget.Currency, budget.Period, budget.StartDate, budget.EndDate, now, budget.ID)
	if err != nil {
		return core.Budget{}, err
	}
	return s.GetBudget(ctx, budget.ID)
}

func (s *SQLiteStore) DeleteBudget(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM budgets WHERE id = ?`, id)
	return err
}

func (s *SQLiteStore) ListBudgetCategories(ctx context.Context, budgetID string) ([]core.BudgetCategory, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, budget_id, category_id, name, limit_minor_units, currency, created_at, updated_at
FROM budget_categories
WHERE budget_id = ?
ORDER BY name ASC, id ASC`, budgetID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	items := []core.BudgetCategory{}
	for rows.Next() {
		var bc core.BudgetCategory
		var categoryID sql.NullString
		if err := rows.Scan(&bc.ID, &bc.BudgetID, &categoryID, &bc.Name, &bc.LimitMinorUnits, &bc.Currency, &bc.CreatedAt, &bc.UpdatedAt); err != nil {
			return nil, err
		}
		bc.CategoryID = stringPtr(categoryID)
		bc.Limit = core.FormatMinorUnits(bc.LimitMinorUnits, bc.Currency)
		items = append(items, bc)
	}
	return items, rows.Err()
}

func (s *SQLiteStore) CreateBudgetCategory(ctx context.Context, in *core.BudgetCategory) (core.BudgetCategory, error) {
	bc := *in
	now := time.Now().UTC().Format(time.RFC3339)
	if bc.ID == "" {
		id, err := core.NewLocalID("bc_")
		if err != nil {
			return core.BudgetCategory{}, err
		}
		bc.ID = id
	}
	if bc.CreatedAt == "" {
		bc.CreatedAt = now
	}
	if bc.UpdatedAt == "" {
		bc.UpdatedAt = now
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO budget_categories (id, budget_id, category_id, name, limit_minor_units, currency, created_at, updated_at)
VALUES (?, ?, NULLIF(?, ''), ?, ?, ?, ?, ?)`,
		bc.ID, bc.BudgetID, nullString(bc.CategoryID), bc.Name, bc.LimitMinorUnits, bc.Currency, bc.CreatedAt, bc.UpdatedAt)
	if err != nil {
		return core.BudgetCategory{}, err
	}
	bc.Limit = core.FormatMinorUnits(bc.LimitMinorUnits, bc.Currency)
	return bc, nil
}

func (s *SQLiteStore) DeleteBudgetCategory(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM budget_categories WHERE id = ?`, id)
	return err
}
