package store

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/thedavidweng/money/internal/core"
)

func TestSQLiteStoreUpsertImportedTransactionsBatchDedupesInputAndExistingRows(t *testing.T) {
	ctx := context.Background()
	db, err := OpenDemo(ctx)
	if err != nil {
		t.Fatalf("open demo: %v", err)
	}
	defer func() { _ = db.Close() }()

	txs, hashes := batchImportFixture("batch_import_dedupe", 4)
	hashes[2] = hashes[0]
	inserted, duplicates, err := db.UpsertImportedTransactions(ctx, txs, hashes)
	if err != nil {
		t.Fatalf("batch import: %v", err)
	}
	wantInserted := []bool{true, true, false, true}
	if !slices.Equal(inserted, wantInserted) {
		t.Fatalf("inserted = %v, want %v", inserted, wantInserted)
	}
	if len(duplicates) != len(txs) {
		t.Fatalf("duplicates length = %d, want %d", len(duplicates), len(txs))
	}
	var count int
	if err := db.db.QueryRowContext(ctx, `SELECT count(*) FROM transactions WHERE import_batch_id = 'batch_import_dedupe'`).Scan(&count); err != nil {
		t.Fatalf("count imported rows: %v", err)
	}
	if count != 3 {
		t.Fatalf("imported rows = %d, want 3", count)
	}

	inserted, _, err = db.UpsertImportedTransactions(ctx, txs, hashes)
	if err != nil {
		t.Fatalf("repeat batch import: %v", err)
	}
	if slices.Contains(inserted, true) {
		t.Fatalf("repeat inserted = %v, want all false", inserted)
	}
}

func TestSQLiteStoreUpsertImportedTransactionsBatchFindsCrossSourceDuplicates(t *testing.T) {
	ctx := context.Background()
	db, err := OpenDemo(ctx)
	if err != nil {
		t.Fatalf("open demo: %v", err)
	}
	defer func() { _ = db.Close() }()

	original, originalHashes := batchImportFixture("batch_import_original", 1)
	inserted, _, err := db.UpsertImportedTransactions(ctx, original, originalHashes)
	if err != nil || !inserted[0] {
		t.Fatalf("insert original: inserted=%v err=%v", inserted, err)
	}
	candidates, candidateHashes := batchImportFixture("batch_import_candidate", 1)
	candidates[0].AmountMinorUnits = original[0].AmountMinorUnits
	candidates[0].Date = original[0].Date
	inserted, duplicates, err := db.UpsertImportedTransactions(ctx, candidates, candidateHashes)
	if err != nil {
		t.Fatalf("insert candidate: %v", err)
	}
	if !inserted[0] {
		t.Fatal("candidate was not inserted")
	}
	if !slices.Contains(duplicates[0], original[0].ID) {
		t.Fatalf("possible duplicates = %v, want original %s", duplicates[0], original[0].ID)
	}

	sameBatch, sameBatchHashes := batchImportFixture("batch_import_candidate", 1)
	sameBatch[0].ID = "tx_import_same_batch"
	sameBatch[0].AmountMinorUnits = original[0].AmountMinorUnits
	sameBatch[0].Date = original[0].Date
	sameBatchHashes[0] = "rowhash_same_batch"
	inserted, duplicates, err = db.UpsertImportedTransactions(ctx, sameBatch, sameBatchHashes)
	if err != nil {
		t.Fatalf("insert same batch: %v", err)
	}
	if !inserted[0] {
		t.Fatal("same-batch row was not inserted")
	}
	if slices.Contains(duplicates[0], candidates[0].ID) {
		t.Fatalf("same-batch duplicates = %v, want no same-batch ID %s", duplicates[0], candidates[0].ID)
	}
}

func TestSQLiteStoreUpsertImportedTransactionsBatchValidatesHashCount(t *testing.T) {
	ctx := context.Background()
	db, err := OpenDemo(ctx)
	if err != nil {
		t.Fatalf("open demo: %v", err)
	}
	defer func() { _ = db.Close() }()
	txs, _ := batchImportFixture("batch_import_invalid", 1)
	if _, _, err := db.UpsertImportedTransactions(ctx, txs, nil); err == nil {
		t.Fatal("expected hash count error")
	}
}

func batchImportFixture(batchID string, count int) (txs []core.Transaction, hashes []string) {
	sourceID := "import_batch_test_source"
	txs = make([]core.Transaction, count)
	hashes = make([]string, count)
	for i := range txs {
		txs[i] = core.Transaction{
			ID:               fmt.Sprintf("tx_%s_%d", batchID, i),
			AccountID:        "acc_demo_import_card",
			Date:             "2026-06-01",
			AmountMinorUnits: int64(-1000 - i),
			Currency:         "USD",
			Name:             fmt.Sprintf("Batch import %d", i),
			CategorySource:   "none",
			Source: core.Source{
				Kind:           "import",
				ImportSourceID: &sourceID,
				ImportBatchID:  &batchID,
			},
		}
		hashes[i] = fmt.Sprintf("%s_hash_%d", batchID, i)
	}
	return txs, hashes
}

func TestSQLiteStoreUpsertImportedTransactionsBatchFindsDuplicatesWithinInput(t *testing.T) {
	ctx := context.Background()
	db, err := OpenDemo(ctx)
	if err != nil {
		t.Fatalf("open demo: %v", err)
	}
	defer func() { _ = db.Close() }()

	first, firstHashes := batchImportFixture("batch-a", 1)
	second, secondHashes := batchImportFixture("batch-b", 1)
	second[0].ID = "tx_cross_input_candidate"
	second[0].AccountID = first[0].AccountID
	second[0].Date = first[0].Date
	second[0].AmountMinorUnits = first[0].AmountMinorUnits
	txs := make([]core.Transaction, 0, len(first)+len(second))
	txs = append(txs, first...)
	txs = append(txs, second...)
	hashes := make([]string, 0, len(firstHashes)+len(secondHashes))
	hashes = append(hashes, firstHashes...)
	hashes = append(hashes, secondHashes...)
	inserted, duplicates, err := db.UpsertImportedTransactions(ctx, txs, hashes)
	if err != nil {
		t.Fatalf("batch upsert: %v", err)
	}
	if !inserted[0] || !inserted[1] {
		t.Fatalf("inserted = %v, want both rows inserted", inserted)
	}
	if len(duplicates[1]) != 1 || duplicates[1][0] != first[0].ID {
		t.Fatalf("duplicates[1] = %v, want [%s]", duplicates[1], first[0].ID)
	}
}

func TestSQLiteStoreMigrationsAreVersionedAndIdempotent(t *testing.T) {
	ctx := context.Background()
	db, err := OpenDemo(ctx)
	if err != nil {
		t.Fatalf("open demo: %v", err)
	}
	defer func() { _ = db.Close() }()

	var migrationCount int
	if err := db.db.QueryRowContext(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&migrationCount); err != nil {
		t.Fatalf("count schema migrations: %v", err)
	}
	if migrationCount != len(storeMigrations) {
		t.Fatalf("schema migrations = %d, want %d", migrationCount, len(storeMigrations))
	}
	for _, indexName := range []string{"idx_transactions_active_list", "idx_transactions_active_account_list"} {
		var count int
		if err := db.db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, indexName).Scan(&count); err != nil {
			t.Fatalf("check index %s: %v", indexName, err)
		}
		if count != 1 {
			t.Fatalf("index %s count = %d, want 1", indexName, count)
		}
	}
	if err := db.runMigrations(ctx); err != nil {
		t.Fatalf("rerun migrations: %v", err)
	}
}

func TestMigrationChecksumNormalizesLineEndings(t *testing.T) {
	if migrationChecksum("one\r\ntwo\r\n") != migrationChecksum("one\ntwo\n") {
		t.Fatal("migration checksum differs for CRLF and LF SQL")
	}
}

func TestSQLiteStoreUpsertImportedTransactionsBatchRollsBackEarlierChunksOnError(t *testing.T) {
	ctx := context.Background()
	db, err := OpenDemo(ctx)
	if err != nil {
		t.Fatalf("open demo: %v", err)
	}
	defer func() { _ = db.Close() }()

	txs, hashes := batchImportFixture("batch_import_rollback", importInsertChunkSize+1)
	txs[importInsertChunkSize].ID = txs[0].ID
	if _, _, err := db.UpsertImportedTransactions(ctx, txs, hashes); err == nil {
		t.Fatal("expected duplicate transaction ID error")
	}
	var count int
	if err := db.db.QueryRowContext(ctx, `SELECT count(*) FROM transactions WHERE import_batch_id = 'batch_import_rollback'`).Scan(&count); err != nil {
		t.Fatalf("count imported rows: %v", err)
	}
	if count != 0 {
		t.Fatalf("imported rows = %d, want 0 after rollback", count)
	}
}
