package providers

import (
	"context"
	"sync"
)

var batchUpsertMu sync.Mutex

type batchTransactionSink interface {
	UpsertTransactions(context.Context, []Transaction) error
}

// UpsertTransactions writes transactions through a batch-capable sink when available.
func UpsertTransactions(ctx context.Context, sink SyncSink, transactions []Transaction) error {
	if len(transactions) == 0 {
		return nil
	}
	if batchSink, ok := sink.(batchTransactionSink); ok {
		batchUpsertMu.Lock()
		defer batchUpsertMu.Unlock()
		return batchSink.UpsertTransactions(ctx, transactions)
	}
	for i := range transactions {
		if err := sink.UpsertTransaction(ctx, &transactions[i]); err != nil {
			return err
		}
	}
	return nil
}
