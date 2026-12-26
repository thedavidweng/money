package store

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/thedavidweng/money/internal/core"
)

func BenchmarkUpsertTransactionsBatch(b *testing.B) {
	ctx := context.Background()
	db, err := OpenDemo(ctx)
	if err != nil {
		b.Fatalf("open demo: %v", err)
	}
	defer func() { _ = db.Close() }()

	if err := db.StoreLinkedProviderItem(ctx, &LinkedProviderItem{
		Institution: LinkedInstitution{ID: "inst_bench_batch", Name: "Bench Bank", Provider: "plaid", ProviderInstitutionID: "ins_bench_batch"},
		Item: LinkedItem{
			ID:                     "pi_bench_batch",
			Provider:               "plaid",
			InstitutionID:          "inst_bench_batch",
			ProviderExternalItemID: "item_bench_batch",
			EncryptedAccessToken:   []byte("token"),
			Status:                 "active",
			Products:               []string{"transactions"},
		},
	}); err != nil {
		b.Fatalf("store linked item: %v", err)
	}
	if err := db.UpsertAccount(ctx, &core.FinancialAccount{
		ProviderItemID:           "pi_bench_batch",
		ProviderAccountID:        "acc_bench_batch",
		Name:                     "Bench Checking",
		Type:                     "depository",
		Subtype:                  "checking",
		CurrentBalanceMinorUnits: 50000,
		Currency:                 "USD",
	}); err != nil {
		b.Fatalf("upsert account: %v", err)
	}

	category := "Benchmark"
	transactions := make([]core.ProviderTransaction, 500)
	for i := range transactions {
		transactions[i] = core.ProviderTransaction{
			ProviderItemID:        "pi_bench_batch",
			ProviderTransactionID: fmt.Sprintf("tx_bench_batch_%d", i),
			ProviderAccountID:     "acc_bench_batch",
			Date:                  "2026-06-01",
			AmountMinorUnits:      int64(-(i + 1) * 100),
			Name:                  fmt.Sprintf("Benchmark transaction %d", i),
			MerchantName:          "Benchmark merchant",
			ProviderCategory:      &category,
			Currency:              "USD",
		}
	}

	b.ResetTimer()
	for range b.N {
		if err := db.UpsertTransactions(ctx, transactions); err != nil {
			b.Fatalf("batch upsert transactions: %v", err)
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
	seedBenchmarkTransactions(b, ctx, db, 1000, 0)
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

func BenchmarkApplyRulesMultiRule(b *testing.B) {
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
	seedBenchmarkTransactions(b, ctx, db, 1000, 0)
	for i := range 12 {
		if _, err := db.CreateRule(ctx, &core.Rule{
			Name: fmt.Sprintf("benchmark-multi-miss-%d", i), ConditionField: "merchant_name", ConditionOp: "contains", ConditionValue: fmt.Sprintf("absent merchant %d", i),
			ActionType: "set_category", ActionValue: categories[0].ID, Priority: 20 - i, Enabled: true,
		}); err != nil {
			b.Fatalf("create miss rule: %v", err)
		}
	}
	if _, err := db.CreateRule(ctx, &core.Rule{
		Name: "benchmark-multi-match", ConditionField: "merchant_name", ConditionOp: "contains", ConditionValue: "bench merchant",
		ActionType: "set_category", ActionValue: categories[0].ID, Priority: 0, Enabled: true,
	}); err != nil {
		b.Fatalf("create match rule: %v", err)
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

func BenchmarkUpsertImportedTransactionsSingle(b *testing.B) {
	ctx := context.Background()
	db, err := OpenDemo(ctx)
	if err != nil {
		b.Fatalf("open demo: %v", err)
	}
	defer func() { _ = db.Close() }()
	txs, hashes := benchmarkImportedTransactions(500)

	b.ResetTimer()
	for range b.N {
		resetBenchmarkImportedTransactions(b, ctx, db)
		for i := range txs {
			inserted, _, err := db.UpsertImportedTransaction(ctx, &txs[i], hashes[i])
			if err != nil {
				b.Fatalf("upsert imported transaction: %v", err)
			}
			if !inserted {
				b.Fatal("imported transaction was not inserted")
			}
		}
	}
}

type importedTransactionsBatchStore interface {
	UpsertImportedTransactions(ctx context.Context, txs []core.Transaction, sourceRowHashes []string) ([]bool, [][]string, error)
}

func BenchmarkUpsertImportedTransactionsBatch(b *testing.B) {
	ctx := context.Background()
	db, err := OpenDemo(ctx)
	if err != nil {
		b.Fatalf("open demo: %v", err)
	}
	defer func() { _ = db.Close() }()
	batchDB, ok := any(db).(importedTransactionsBatchStore)
	if !ok {
		b.Skip("SQLiteStore does not implement UpsertImportedTransactions")
	}
	txs, hashes := benchmarkImportedTransactions(500)

	b.ResetTimer()
	for range b.N {
		resetBenchmarkImportedTransactions(b, ctx, db)
		inserted, _, err := batchDB.UpsertImportedTransactions(ctx, txs, hashes)
		if err != nil {
			b.Fatalf("batch upsert imported transactions: %v", err)
		}
		for i := range inserted {
			if !inserted[i] {
				b.Fatalf("imported transaction %d was not inserted", i)
			}
		}
	}
}

func BenchmarkListTransactionsSelective(b *testing.B) {
	ctx := context.Background()
	db, err := OpenDemo(ctx)
	if err != nil {
		b.Fatalf("open demo: %v", err)
	}
	defer func() { _ = db.Close() }()
	seedBenchmarkTransactions(b, ctx, db, 5000, 95)
	query := TransactionListQuery{AccountID: "acc_demo_checking", DateTo: "2021-01-01", RemovedMode: RemovedExclude, Limit: 1}

	b.ResetTimer()
	for range b.N {
		txs, err := db.ListTransactions(ctx, &query)
		if err != nil {
			b.Fatalf("list selective transactions: %v", err)
		}
		if len(txs) != 1 {
			b.Fatalf("listed %d transactions, want 1", len(txs))
		}
	}
}

func benchmarkImportedTransactions(count int) (txs []core.Transaction, hashes []string) {
	sourceID := "import_bench_source"
	batchID := "import_bench_batch"
	txs = make([]core.Transaction, count)
	hashes = make([]string, count)
	for i := range txs {
		txs[i] = core.Transaction{
			ID:               fmt.Sprintf("tx_import_bench_%04d", i),
			AccountID:        "acc_demo_import_card",
			Date:             "2026-06-01",
			AmountMinorUnits: int64(-1000 - i),
			Currency:         "USD",
			Name:             fmt.Sprintf("Imported benchmark transaction %04d", i),
			MerchantName:     "Imported benchmark merchant",
			CategorySource:   "none",
			Source: core.Source{
				Kind:           "import",
				ImportSourceID: &sourceID,
				ImportBatchID:  &batchID,
			},
		}
		hashes[i] = fmt.Sprintf("rowhash_%04d", i)
	}
	return txs, hashes
}

func resetBenchmarkImportedTransactions(b *testing.B, ctx context.Context, db *SQLiteStore) {
	b.Helper()
	b.StopTimer()
	if _, err := db.db.ExecContext(ctx, `DELETE FROM transactions WHERE import_batch_id = 'import_bench_batch'`); err != nil {
		b.Fatalf("reset imported benchmark rows: %v", err)
	}
	b.StartTimer()
}

func seedBenchmarkTransactions(b *testing.B, ctx context.Context, db *SQLiteStore, count, removedPercent int) {
	b.Helper()
	tx, err := db.db.BeginTx(ctx, nil)
	if err != nil {
		b.Fatalf("begin seed: %v", err)
	}
	stmt, err := tx.PrepareContext(ctx, `
INSERT INTO transactions (
  id, account_id, source_kind, date, amount_minor_units, currency, name, merchant_name,
  category_source, pending, removed, needs_review, created_at, updated_at
) VALUES (?, 'acc_demo_checking', 'manual', ?, ?, 'USD', ?, ?, 'none', 0, ?, 0, '2026-05-01T00:00:00Z', '2026-05-01T00:00:00Z')`)
	if err != nil {
		_ = tx.Rollback()
		b.Fatalf("prepare seed: %v", err)
	}
	for i := 0; i < count; i++ {
		name := fmt.Sprintf("bench merchant %04d", i)
		removed := 0
		if removedPercent > 0 && i >= count*(100-removedPercent)/100 {
			removed = 1
		}
		date := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, i).Format("2006-01-02")
		if _, err := stmt.ExecContext(ctx, fmt.Sprintf("tx_bench_seed_%05d", i), date, -100-i, name, name, removed); err != nil {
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
}
