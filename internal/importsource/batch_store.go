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

func upsertImportedTransactions(ctx context.Context, store ImportStore, txs []core.Transaction, sourceRowHashes []string) (inserted []bool, duplicateIDs [][]string, err error) {
	if len(txs) != len(sourceRowHashes) {
		return nil, nil, fmt.Errorf("transaction count %d does not match hash count %d", len(txs), len(sourceRowHashes))
	}
	if batchStore, ok := store.(BatchImportStore); ok {
		inserted, possibleDuplicates, err := batchStore.UpsertImportedTransactions(ctx, txs, sourceRowHashes)
		if err != nil {
			return nil, nil, err
		}
		if len(inserted) != len(txs) || len(possibleDuplicates) != len(txs) {
			return nil, nil, fmt.Errorf("batch upsert returned %d inserted and %d duplicate results for %d transactions", len(inserted), len(possibleDuplicates), len(txs))
		}
		return inserted, possibleDuplicates, nil
	}

	inserted = make([]bool, len(txs))
	duplicateIDs = make([][]string, len(txs))
	for i := range txs {
		var upsertErr error
		inserted[i], duplicateIDs[i], upsertErr = store.UpsertImportedTransaction(ctx, &txs[i], sourceRowHashes[i])
		if upsertErr != nil {
			return nil, nil, upsertErr
		}
	}
	return inserted, duplicateIDs, nil
}
