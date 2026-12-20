package providers

import "context"

type batchTransactionSink interface {
	UpsertTransactions(context.Context, []Transaction) error
}

func upsertTransactions(ctx context.Context, sink SyncSink, transactions []Transaction) error {
	if len(transactions) == 0 {
		return nil
	}
	if batchSink, ok := sink.(batchTransactionSink); ok {
		return batchSink.UpsertTransactions(ctx, transactions)
	}
	for i := range transactions {
		if err := sink.UpsertTransaction(ctx, &transactions[i]); err != nil {
			return err
		}
	}
	return nil
}
