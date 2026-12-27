package importsource

import (
	"context"
	"fmt"

	"github.com/thedavidweng/money/internal/core"
)

type txBatchWriterMode uint8

const (
	csvTxBatchWriter txBatchWriterMode = iota
	monarchTxBatchWriter
)

type txBatchWriter struct {
	ctx           context.Context
	store         ImportStore
	batchStore    BatchImportStore
	result        *Result
	mode          txBatchWriterMode
	txs           []core.Transaction
	rowHashes     []string
	chunkFirstRow int
}

func newTxBatchWriter(ctx context.Context, store ImportStore, result *Result, mode txBatchWriterMode) txBatchWriter {
	batchStore, useBatchStore := store.(BatchImportStore)
	writer := txBatchWriter{
		ctx:        ctx,
		store:      store,
		batchStore: batchStore,
		result:     result,
		mode:       mode,
	}
	if useBatchStore {
		writer.txs = make([]core.Transaction, 0, importStoreBatchSize)
		writer.rowHashes = make([]string, 0, importStoreBatchSize)
	}
	return writer
}

func (w *txBatchWriter) useBatchStore() bool {
	return w.batchStore != nil
}

func (w *txBatchWriter) add(tx *core.Transaction, sourceRowHash string, rowNumber int) error {
	if w.useBatchStore() {
		return w.addBatch(tx, sourceRowHash, rowNumber)
	}
	return w.addSingular(*tx, sourceRowHash, rowNumber)
}

//nolint:gocritic // Copying keeps the escaping singular-store transaction out of the batch path.
func (w *txBatchWriter) addSingular(tx core.Transaction, sourceRowHash string, rowNumber int) error {
	inserted, possibleDuplicates, err := w.store.UpsertImportedTransaction(w.ctx, &tx, sourceRowHash)
	if err != nil {
		return w.writeError(rowNumber, err)
	}
	w.recordOutcome(tx.ID, inserted, possibleDuplicates)
	return nil
}

func (w *txBatchWriter) addBatch(tx *core.Transaction, sourceRowHash string, rowNumber int) error {
	if len(w.txs) == 0 {
		w.chunkFirstRow = rowNumber
	}
	idx := len(w.txs)
	w.txs = w.txs[:idx+1]
	w.txs[idx] = *tx
	w.rowHashes = append(w.rowHashes, sourceRowHash)
	if len(w.txs) < importStoreBatchSize {
		return nil
	}
	return w.flush()
}

func (w *txBatchWriter) flush() error {
	if len(w.txs) == 0 {
		return nil
	}
	inserted, possibleDuplicates, err := upsertImportedTransactionBatch(w.ctx, w.batchStore, w.txs, w.rowHashes)
	if err != nil {
		return w.writeError(w.chunkFirstRow, err)
	}
	for i, wasInserted := range inserted {
		w.recordOutcome(w.txs[i].ID, wasInserted, possibleDuplicates[i])
	}
	w.txs = w.txs[:0]
	w.rowHashes = w.rowHashes[:0]
	return nil
}

func (w *txBatchWriter) recordOutcome(txID string, inserted bool, possibleDuplicates []string) {
	if w.mode == csvTxBatchWriter {
		if !inserted {
			w.result.DuplicatesSkipped++
			return
		}
		w.result.TransactionsImported++
		if len(possibleDuplicates) > 0 {
			w.result.PossibleDuplicates = append(w.result.PossibleDuplicates, txID)
		}
		return
	}
	if inserted {
		w.result.TransactionsImported++
	} else {
		w.result.DuplicatesSkipped++
	}
	w.result.PossibleDuplicates = append(w.result.PossibleDuplicates, possibleDuplicates...)
}

func (w *txBatchWriter) writeError(rowNumber int, err error) error {
	if w.mode == csvTxBatchWriter {
		return fmt.Errorf("upsert transaction row %d: %w", rowNumber, err)
	}
	return ImportError{Code: "TRANSACTION_WRITE_FAILED", Message: err.Error()}
}
