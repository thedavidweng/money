package store

import (
	"context"
	"testing"

	"github.com/thedavidweng/money/internal/core"
)

func TestListBudgetsHydratesCategoriesInSortedOrder(t *testing.T) {
	ctx := context.Background()
	db, err := OpenDemo(ctx)
	if err != nil {
		t.Fatalf("open demo: %v", err)
	}
	defer func() { _ = db.Close() }()

	alpha, err := db.CreateBudget(ctx, &core.Budget{
		Name: "alpha", Currency: "USD", Period: "monthly", StartDate: "2026-02-01", EndDate: "2026-02-28",
	})
	if err != nil {
		t.Fatalf("create alpha budget: %v", err)
	}
	if _, err := db.CreateBudget(ctx, &core.Budget{
		Name: "zulu", Currency: "USD", Period: "monthly", StartDate: "2026-01-01", EndDate: "2026-01-31",
	}); err != nil {
		t.Fatalf("create zulu budget: %v", err)
	}
	if _, err := db.CreateBudgetCategory(ctx, &core.BudgetCategory{
		BudgetID: alpha.ID, Name: "zeta", LimitMinorUnits: 20000, Currency: "USD",
	}); err != nil {
		t.Fatalf("create zeta category: %v", err)
	}
	categoryID := "cat_demo_food"
	if _, err := db.CreateBudgetCategory(ctx, &core.BudgetCategory{
		BudgetID: alpha.ID, CategoryID: &categoryID, Name: "alpha category", LimitMinorUnits: 10000, Currency: "USD",
	}); err != nil {
		t.Fatalf("create alpha category: %v", err)
	}

	budgets, err := db.ListBudgets(ctx)
	if err != nil {
		t.Fatalf("list budgets: %v", err)
	}
	if len(budgets) != 2 {
		t.Fatalf("budget count = %d, want 2", len(budgets))
	}
	if budgets[0].Name != "alpha" || budgets[1].Name != "zulu" {
		t.Fatalf("budget order = %q, %q; want alpha, zulu", budgets[0].Name, budgets[1].Name)
	}
	categories := budgets[0].Categories
	if len(categories) != 2 {
		t.Fatalf("alpha category count = %d, want 2", len(categories))
	}
	if categories[0].Name != "alpha category" || categories[1].Name != "zeta" {
		t.Fatalf("category order = %q, %q; want alpha category, zeta", categories[0].Name, categories[1].Name)
	}
	if categories[0].CategoryID == nil || *categories[0].CategoryID != categoryID {
		t.Fatalf("category id = %v, want %s", categories[0].CategoryID, categoryID)
	}
	if categories[0].Limit != "100.00" || categories[1].Limit != "200.00" {
		t.Fatalf("limits = %q, %q; want 100.00, 200.00", categories[0].Limit, categories[1].Limit)
	}
	if categories[1].CategoryID != nil {
		t.Fatalf("zeta category id = %v, want nil", *categories[1].CategoryID)
	}
}
