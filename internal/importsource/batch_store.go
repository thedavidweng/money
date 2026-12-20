package importsource

import (
	"context"
	"fmt"

	"github.com/thedavidweng/money/internal/core"
)

const importStoreBatchSize = 500

// BatchImportStore is an optional fast path for stores that can upsert a
// deterministic transaction chunk in one call.
type BatchImportStore interface {
	UpsertImportedTransactions(ctx context.Context, txs []core.Transaction, sourceRowHashes []string) ([]bool, [][]string, error)
}

func upsertImportedTransactionBatch(ctx context.Context, batchStore BatchImportStore, txs []core.Transaction, sourceRowHashes []string) (inserted []bool, duplicateIDs [][]string, err error) {
	if len(txs) != len(sourceRowHashes) {
		return nil, nil, fmt.Errorf("transaction count %d does not match hash count %d", len(txs), len(sourceRowHashes))
	}
	inserted, duplicateIDs, err = batchStore.UpsertImportedTransactions(ctx, txs, sourceRowHashes)
	if err != nil {
		return nil, nil, err
	}
	if len(inserted) != len(txs) || len(duplicateIDs) != len(txs) {
		return nil, nil, fmt.Errorf("batch upsert returned %d inserted and %d duplicate results for %d transactions", len(inserted), len(duplicateIDs), len(txs))
	}
	return inserted, duplicateIDs, nil
}
