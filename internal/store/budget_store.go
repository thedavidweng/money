package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/thedavidweng/money/internal/core"
)

func (s *SQLiteStore) ListBudgets(ctx context.Context) ([]core.Budget, error) {
	budgetStmt, err := s.cachedStmt(ctx, "budget-list", 0, func(int) string {
		return `
SELECT id, name, currency, period, start_date, end_date, created_at, updated_at
FROM budgets`
	})
	if err != nil {
		return nil, err
	}
	rows, err := budgetStmt.QueryContext(ctx)
	if err != nil {
		return nil, err
	}
	interned := make(map[string]string, 512)
	budgets := make([]core.Budget, 0, 64)
	var id, name, currency, period, startDate, endDate, createdAt, updatedAt sql.RawBytes
	for rows.Next() {
		id, name, currency, period, startDate, endDate, createdAt, updatedAt = nil, nil, nil, nil, nil, nil, nil, nil
		if err := rows.Scan(&id, &name, &currency, &period, &startDate, &endDate, &createdAt, &updatedAt); err != nil {
			_ = rows.Close()
			return nil, err
		}
		budgets = append(budgets, core.Budget{
			ID:         internRawString(interned, id),
			Name:       internRawString(interned, name),
			Currency:   internRawString(interned, currency),
			Period:     internRawString(interned, period),
			StartDate:  internRawString(interned, startDate),
			EndDate:    internRawString(interned, endDate),
			CreatedAt:  internRawString(interned, createdAt),
			UpdatedAt:  internRawString(interned, updatedAt),
			Categories: []core.BudgetCategory{},
		})
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if len(budgets) == 0 {
		return budgets, nil
	}
	sort.Sort(budgetsByListOrder(budgets))

	budgetIndex := make(map[string]int, len(budgets))
	for i := range budgets {
		budgetIndex[budgets[i].ID] = i
	}
	categoryStmt, err := s.cachedStmt(ctx, "budget-categories", 0, func(int) string {
		return `
SELECT id, budget_id, category_id, name, limit_minor_units, currency, created_at, updated_at
FROM budget_categories`
	})
	if err != nil {
		return nil, err
	}
	categoryRows, err := categoryStmt.QueryContext(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = categoryRows.Close() }()
	var budgetIDRaw, categoryID sql.RawBytes
	var limitMinorUnits int64
	formattedLimits := make(map[formattedLimitKey]string)
	for categoryRows.Next() {
		id, name, currency, period, startDate, endDate, createdAt, updatedAt = nil, nil, nil, nil, nil, nil, nil, nil
		budgetIDRaw, categoryID = nil, nil
		if err := categoryRows.Scan(&id, &budgetIDRaw, &categoryID, &name, &limitMinorUnits, &currency, &createdAt, &updatedAt); err != nil {
			return nil, err
		}
		budgetID := internRawString(interned, budgetIDRaw)
		idx, ok := budgetIndex[budgetID]
		if !ok {
			continue
		}
		currencyString := internRawString(interned, currency)
		limitKey := formattedLimitKey{amount: limitMinorUnits, currency: currencyString}
		limit, ok := formattedLimits[limitKey]
		if !ok {
			limit = core.FormatMinorUnits(limitMinorUnits, currencyString)
			formattedLimits[limitKey] = limit
		}
		bc := core.BudgetCategory{
			ID:              internRawString(interned, id),
			BudgetID:        budgetID,
			Name:            internRawString(interned, name),
			LimitMinorUnits: limitMinorUnits,
			Limit:           limit,
			Currency:        currencyString,
			CreatedAt:       internRawString(interned, createdAt),
			UpdatedAt:       internRawString(interned, updatedAt),
		}
		if len(categoryID) != 0 {
			categoryIDString := internRawString(interned, categoryID)
			bc.CategoryID = &categoryIDString
		}
		if budgets[idx].Categories == nil || cap(budgets[idx].Categories) == 0 {
			budgets[idx].Categories = make([]core.BudgetCategory, 0, 4)
		}
		budgets[idx].Categories = append(budgets[idx].Categories, bc)
	}
	if err := categoryRows.Err(); err != nil {
		return nil, err
	}
	for i := range budgets {
		sort.Sort(budgetCategoriesByName(budgets[i].Categories))
	}
	return budgets, nil
}

type budgetsByListOrder []core.Budget

func (budgets budgetsByListOrder) Len() int { return len(budgets) }

func (budgets budgetsByListOrder) Less(i, j int) bool {
	if budgets[i].StartDate != budgets[j].StartDate {
		return budgets[i].StartDate > budgets[j].StartDate
	}
	if budgets[i].Name != budgets[j].Name {
		return budgets[i].Name < budgets[j].Name
	}
	return budgets[i].ID < budgets[j].ID
}

func (budgets budgetsByListOrder) Swap(i, j int) { budgets[i], budgets[j] = budgets[j], budgets[i] }

type budgetCategoriesByName []core.BudgetCategory

func (categories budgetCategoriesByName) Len() int { return len(categories) }

func (categories budgetCategoriesByName) Less(i, j int) bool {
	if categories[i].Name != categories[j].Name {
		return categories[i].Name < categories[j].Name
	}
	return categories[i].ID < categories[j].ID
}

func (categories budgetCategoriesByName) Swap(i, j int) {
	categories[i], categories[j] = categories[j], categories[i]
}

type formattedLimitKey struct {
	amount   int64
	currency string
}

func internRawString(interned map[string]string, value sql.RawBytes) string {
	if internedValue, ok := interned[string(value)]; ok {
		return internedValue
	}
	internedValue := string(value)
	interned[internedValue] = internedValue
	return internedValue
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
		bc, err := scanBudgetCategoryRow(rows)
		if err != nil {
			return nil, err
		}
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
