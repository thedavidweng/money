package store

import (
	"context"
	"fmt"
	"testing"

	"github.com/thedavidweng/money/internal/core"
)

func BenchmarkListTransactions(b *testing.B) {
	ctx := context.Background()
	db, err := OpenDemo(ctx)
	if err != nil {
		b.Fatalf("open demo: %v", err)
	}
	defer func() { _ = db.Close() }()

	query := TransactionListQuery{RemovedMode: RemovedExclude, Limit: 50}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := db.ListTransactions(ctx, &query); err != nil {
			b.Fatalf("list transactions: %v", err)
		}
	}
}

func BenchmarkSearchTransactions(b *testing.B) {
	ctx := context.Background()
	db, err := OpenDemo(ctx)
	if err != nil {
		b.Fatalf("open demo: %v", err)
	}
	defer func() { _ = db.Close() }()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := db.SearchTransactions(ctx, "Coffee", 50); err != nil {
			b.Fatalf("search transactions: %v", err)
		}
	}
}

func BenchmarkApplyRules(b *testing.B) {
	ctx := context.Background()

	// Pre-flight: verify demo has categories so we can seed rules.
	probe, err := OpenDemo(ctx)
	if err != nil {
		b.Fatalf("open demo: %v", err)
	}
	categories, err := probe.ListCategories(ctx)
	if err != nil || len(categories) == 0 {
		_ = probe.Close()
		b.Skip("demo has no categories")
	}
	catID := categories[0].ID
	_ = probe.Close()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// Re-open demo DB each iteration so ApplyRules sees un-categorized
		// transactions every time, measuring fresh-rule application rather
		// than steady-state idempotent updates.
		b.StopTimer()
		db, err := OpenDemo(ctx)
		if err != nil {
			b.Fatalf("open demo: %v", err)
		}
		benchRules := []core.Rule{
			{Name: "bench-coffee", ConditionField: "merchant_name", ConditionOp: "contains", ConditionValue: "Blue Bottle", ActionType: "set_category", ActionValue: catID, Priority: 10, Enabled: true},
			{Name: "bench-rent", ConditionField: "merchant_name", ConditionOp: "contains", ConditionValue: "Rent", ActionType: "set_category", ActionValue: catID, Priority: 9, Enabled: true},
			{Name: "bench-grocery", ConditionField: "merchant_name", ConditionOp: "contains", ConditionValue: "Grocery", ActionType: "set_category", ActionValue: catID, Priority: 8, Enabled: true},
		}
		for i := range benchRules {
			if _, err := db.CreateRule(ctx, &benchRules[i]); err != nil {
				_ = db.Close()
				b.Fatalf("create rule: %v", err)
			}
		}
		b.StartTimer()

		if _, err := db.ApplyRules(ctx); err != nil {
			_ = db.Close()
			b.Fatalf("apply rules: %v", err)
		}

		b.StopTimer()
		_ = db.Close()
		b.StartTimer()
	}
}

func BenchmarkListBudgets(b *testing.B) {
	ctx := context.Background()
	db, err := OpenDemo(ctx)
	if err != nil {
		b.Fatalf("open demo: %v", err)
	}
	defer func() { _ = db.Close() }()

	for i := 0; i < 50; i++ {
		budget, err := db.CreateBudget(ctx, &core.Budget{
			Name: fmt.Sprintf("benchmark budget %02d", i), Currency: "USD", Period: "monthly",
			StartDate: "2026-01-01", EndDate: "2026-12-31",
		})
		if err != nil {
			b.Fatalf("create budget: %v", err)
		}
		for j := 0; j < 3; j++ {
			if _, err := db.CreateBudgetCategory(ctx, &core.BudgetCategory{
				BudgetID: budget.ID, Name: fmt.Sprintf("category %d", j), LimitMinorUnits: int64(10000 * (j + 1)), Currency: "USD",
			}); err != nil {
				b.Fatalf("create budget category: %v", err)
			}
		}
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		budgets, err := db.ListBudgets(ctx)
		if err != nil {
			b.Fatalf("list budgets: %v", err)
		}
		if len(budgets) != 50 {
			b.Fatalf("listed %d budgets, want 50", len(budgets))
		}
	}
}

func BenchmarkApplyRulesLarge(b *testing.B) {
	ctx := context.Background()
	db, err := OpenDemo(ctx)
	if err != nil {
		b.Fatalf("open demo: %v", err)
	}
	defer func() { _ = db.Close() }()

	categories, err := db.ListCategories(ctx)
	if err != nil || len(categories) == 0 {
		b.Skip("demo has no categories")
	}
	tx, err := db.db.BeginTx(ctx, nil)
	if err != nil {
		b.Fatalf("begin seed: %v", err)
	}
	stmt, err := tx.PrepareContext(ctx, `
INSERT INTO transactions (
  id, account_id, source_kind, date, amount_minor_units, currency, name, merchant_name,
  category_source, pending, removed, needs_review, created_at, updated_at
) VALUES (?, 'acc_demo_checking', 'manual', '2026-05-01', ?, 'USD', ?, ?, 'none', 0, 0, 0, '2026-05-01T00:00:00Z', '2026-05-01T00:00:00Z')`)
	if err != nil {
		_ = tx.Rollback()
		b.Fatalf("prepare seed: %v", err)
	}
	for i := 0; i < 1000; i++ {
		name := fmt.Sprintf("bench merchant %04d", i)
		if _, err := stmt.ExecContext(ctx, fmt.Sprintf("tx_bench_%04d", i), -100-i, name, name); err != nil {
			_ = stmt.Close()
			_ = tx.Rollback()
			b.Fatalf("seed transaction: %v", err)
		}
	}
	if err := stmt.Close(); err != nil {
		_ = tx.Rollback()
		b.Fatalf("close seed statement: %v", err)
	}
	if err := tx.Commit(); err != nil {
		b.Fatalf("commit seed: %v", err)
	}
	if _, err := db.CreateRule(ctx, &core.Rule{
		Name: "benchmark-large", ConditionField: "merchant_name", ConditionOp: "contains", ConditionValue: "bench merchant",
		ActionType: "set_category", ActionValue: categories[0].ID, Priority: 10, Enabled: true,
	}); err != nil {
		b.Fatalf("create rule: %v", err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		result, err := db.ApplyRules(ctx)
		if err != nil {
			b.Fatalf("apply rules: %v", err)
		}
		if result.TransactionsUpdated != 1000 {
			b.Fatalf("updated %d transactions, want 1000", result.TransactionsUpdated)
		}
	}
}
