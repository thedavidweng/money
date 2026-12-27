package store

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/ncruces/go-sqlite3"
	"github.com/thedavidweng/money/internal/core"
)

const importInsertChunkSize = 500

func (s *SQLiteStore) UpsertImportedTransactions(ctx context.Context, txs []core.Transaction, sourceRowHashes []string) (inserted []bool, possibleDuplicates [][]string, err error) {
	if len(txs) != len(sourceRowHashes) {
		return nil, nil, fmt.Errorf("transactions and source row hashes must have the same length")
	}
	inserted = make([]bool, len(txs))
	possibleDuplicates = make([][]string, len(txs))
	for i := range possibleDuplicates {
		possibleDuplicates[i] = []string{}
	}
	if len(txs) == 0 {
		return inserted, possibleDuplicates, nil
	}

	err = s.withRawSQLiteConn(ctx, func(rawConn *sqlite3.Conn) error {
		positions, err := s.filterExistingImportedTransactions(rawConn, txs, sourceRowHashes)
		if err != nil {
			return err
		}
		if len(positions) == 0 {
			return nil
		}
		positionsByKey, duplicateKeys := importDuplicatePositions(txs, positions)

		if err := rawConn.Exec("BEGIN IMMEDIATE"); err != nil {
			return err
		}
		committed := false
		defer func() {
			if !committed {
				rollbackNativeTransaction(rawConn)
			}
		}()
		if err := lookupImportedPossibleDuplicates(rawConn, s, txs, positionsByKey, duplicateKeys, possibleDuplicates); err != nil {
			return err
		}
		appendInputImportDuplicates(txs, positionsByKey, possibleDuplicates)
		now := time.Now().UTC().Format(time.RFC3339)
		for start := 0; start < len(positions); start += importInsertChunkSize {
			end := min(start+importInsertChunkSize, len(positions))
			chunk := positions[start:end]
			err := func() error {
				stmt, err := s.nativeStmt(rawConn, "import-insert", len(chunk), importedTransactionInsertSQL)
				if err != nil {
					return err
				}
				defer func() { _ = stmt.Reset() }()
				if err := stmt.Reset(); err != nil {
					return err
				}
				for rowIndex, position := range chunk {
					binder := nativeBinder{stmt: stmt, param: rowIndex*20 + 1}
					bindImportedTransaction(&binder, &txs[position], sourceRowHashes[position], now)
					if binder.err != nil {
						return binder.err
					}
				}
				return stmt.Exec()
			}()
			if err != nil {
				return err
			}
		}
		for _, position := range positions {
			inserted[position] = true
		}
		if err := rawConn.Exec("COMMIT"); err != nil {
			return err
		}
		committed = true
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return inserted, possibleDuplicates, nil
}

func rollbackNativeTransaction(rawConn *sqlite3.Conn) {
	oldInterrupt := rawConn.SetInterrupt(context.Background())
	defer rawConn.SetInterrupt(oldInterrupt)
	_ = rawConn.Exec("ROLLBACK")
}

func (s *SQLiteStore) filterExistingImportedTransactions(rawConn *sqlite3.Conn, txs []core.Transaction, sourceRowHashes []string) ([]int, error) {
	type hashKey struct {
		source string
		batch  string
		hash   string
	}
	type batchKey struct {
		source string
		batch  string
	}
	seenInput := make(map[hashKey]int, len(txs))
	groups := []batchKey{}
	hashesByGroup := make(map[batchKey][]string)
	positionsByGroup := make(map[batchKey][]int)
	undedupable := []int{}
	for i := range txs {
		source := nullString(txs[i].Source.ImportSourceID)
		batch := nullString(txs[i].Source.ImportBatchID)
		if !source.Valid || !batch.Valid {
			undedupable = append(undedupable, i)
			continue
		}
		key := hashKey{source.String, batch.String, sourceRowHashes[i]}
		if _, exists := seenInput[key]; exists {
			continue
		}
		seenInput[key] = i
		group := batchKey{source.String, batch.String}
		if _, exists := hashesByGroup[group]; !exists {
			groups = append(groups, group)
		}
		hashesByGroup[group] = append(hashesByGroup[group], key.hash)
		positionsByGroup[group] = append(positionsByGroup[group], i)
	}

	existing := make(map[hashKey]bool)
	for _, group := range groups {
		hashes := hashesByGroup[group]
		for start := 0; start < len(hashes); start += 250 {
			end := min(start+250, len(hashes))
			chunk := hashes[start:end]
			err := func() error {
				stmt, err := s.nativeStmt(rawConn, "import-hashes", len(chunk), s.importHashLookupSQL)
				if err != nil {
					return err
				}
				defer func() { _ = stmt.Reset() }()
				if err := stmt.Reset(); err != nil {
					return err
				}
				binder := nativeBinder{stmt: stmt, param: 1}
				binder.text(group.source)
				binder.text(group.batch)
				for _, hash := range chunk {
					binder.text(hash)
				}
				if binder.err != nil {
					return binder.err
				}
				for stmt.Step() {
					hash := string(stmt.ColumnRawText(0))
					existing[hashKey{group.source, group.batch, hash}] = true
				}
				return stmt.Err()
			}()
			if err != nil {
				return nil, err
			}
		}
	}

	positions := make([]int, 0, len(txs))
	positions = append(positions, undedupable...)
	for _, group := range groups {
		for _, position := range positionsByGroup[group] {
			key := hashKey{group.source, group.batch, sourceRowHashes[position]}
			if !existing[key] {
				positions = append(positions, position)
			}
		}
	}
	sort.Ints(positions)
	return positions, nil
}

func (s *SQLiteStore) importHashLookupSQL(count int) string {
	return `SELECT source_row_hash FROM transactions WHERE import_source_id = ? AND import_batch_id = ? AND source_row_hash IN (` + s.stmts.placeholderList(count) + `)`
}

func importedTransactionInsertSQL(rows int) string {
	values := make([]string, rows)
	for i := range values {
		values[i] = `(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULLIF(?, ''), NULLIF(?, ''), ?, NULLIF(?, ''), NULLIF(?, ''), ?, 0, 0, NULLIF(?, ''), ?, ?)`
	}
	return `
INSERT INTO transactions (
  id, account_id, source_kind, import_source_id, import_batch_id, source_row_hash,
  date, amount_minor_units, currency, name, merchant_name,
  category_id, category_name, category_source, provider_category, provider_subcategory,
  pending, removed, needs_review, note, created_at, updated_at
) VALUES ` + strings.Join(values, ", ")
}

func bindImportedTransaction(binder *nativeBinder, tx *core.Transaction, sourceRowHash, now string) {
	lastChanged := tx.LastChangedAt
	if lastChanged == "" {
		lastChanged = now
	}
	binder.text(tx.ID)
	binder.text(tx.AccountID)
	binder.text(tx.Source.Kind)
	binder.optionalStringPtr(tx.Source.ImportSourceID)
	binder.optionalStringPtr(tx.Source.ImportBatchID)
	binder.text(sourceRowHash)
	binder.text(tx.Date)
	binder.int64(tx.AmountMinorUnits)
	binder.text(tx.Currency)
	binder.text(tx.Name)
	binder.optionalText(tx.MerchantName)
	binder.optionalStringPtr(tx.CategoryID)
	binder.optionalStringPtr(tx.CategoryName)
	binder.text(tx.CategorySource)
	binder.optionalStringPtr(tx.ProviderCategory)
	binder.optionalStringPtr(tx.ProviderSubcategory)
	binder.int64(int64(boolInt(tx.Pending)))
	binder.optionalStringPtr(tx.Note)
	binder.text(now)
	binder.text(lastChanged)
}

type importDuplicateKey struct {
	accountID string
	date      string
	amount    int64
}

func importDuplicatePositions(txs []core.Transaction, positions []int) (map[importDuplicateKey][]int, []importDuplicateKey) {
	positionsByKey := make(map[importDuplicateKey][]int, len(positions))
	keys := make([]importDuplicateKey, 0, len(positions))
	for _, position := range positions {
		tx := txs[position]
		key := importDuplicateKey{tx.AccountID, tx.Date, tx.AmountMinorUnits}
		if len(positionsByKey[key]) == 0 {
			keys = append(keys, key)
		}
		positionsByKey[key] = append(positionsByKey[key], position)
	}
	return positionsByKey, keys
}

func importDuplicateLookupSQL(count int) string {
	clauses := make([]string, count)
	for i := range clauses {
		clauses[i] = `(account_id = ? AND date = ? AND amount_minor_units = ?)`
	}
	return `
SELECT account_id, date, amount_minor_units, id, import_source_id, import_batch_id
FROM transactions
WHERE ` + strings.Join(clauses, " OR ")
}

func appendInputImportDuplicates(txs []core.Transaction, positionsByKey map[importDuplicateKey][]int, possibleDuplicates [][]string) {
	for _, keyPositions := range positionsByKey {
		if len(keyPositions) < 2 {
			continue
		}
		for leftIndex, leftPosition := range keyPositions {
			for _, rightPosition := range keyPositions[leftIndex+1:] {
				left := txs[leftPosition]
				right := txs[rightPosition]
				if nullStringDistinct(nullString(left.Source.ImportSourceID), nullString(right.Source.ImportSourceID)) || nullStringDistinct(nullString(left.Source.ImportBatchID), nullString(right.Source.ImportBatchID)) {
					if len(possibleDuplicates[leftPosition]) < 5 {
						possibleDuplicates[leftPosition] = append(possibleDuplicates[leftPosition], right.ID)
					}
					if len(possibleDuplicates[rightPosition]) < 5 {
						possibleDuplicates[rightPosition] = append(possibleDuplicates[rightPosition], left.ID)
					}
				}
			}
		}
	}
}

func lookupImportedPossibleDuplicates(rawConn *sqlite3.Conn, s *SQLiteStore, txs []core.Transaction, positionsByKey map[importDuplicateKey][]int, keys []importDuplicateKey, possibleDuplicates [][]string) error {
	if len(keys) == 0 {
		return nil
	}
	for start := 0; start < len(keys); start += 250 {
		end := min(start+250, len(keys))
		chunk := keys[start:end]
		err := func() error {
			stmt, err := s.nativeStmt(rawConn, "import-duplicates", len(chunk), importDuplicateLookupSQL)
			if err != nil {
				return err
			}
			defer func() { _ = stmt.Reset() }()
			if err := stmt.Reset(); err != nil {
				return err
			}
			binder := nativeBinder{stmt: stmt, param: 1}
			for _, key := range chunk {
				binder.text(key.accountID)
				binder.text(key.date)
				binder.int64(key.amount)
			}
			if binder.err != nil {
				return binder.err
			}
			for stmt.Step() {
				key := importDuplicateKey{
					accountID: string(stmt.ColumnRawText(0)),
					date:      string(stmt.ColumnRawText(1)),
					amount:    stmt.ColumnInt64(2),
				}
				id := string(stmt.ColumnRawText(3))
				var importSourceID, importBatchID sql.NullString
				if stmt.ColumnType(4) != sqlite3.NULL {
					importSourceID = sql.NullString{String: string(stmt.ColumnRawText(4)), Valid: true}
				}
				if stmt.ColumnType(5) != sqlite3.NULL {
					importBatchID = sql.NullString{String: string(stmt.ColumnRawText(5)), Valid: true}
				}
				for _, position := range positionsByKey[key] {
					candidate := txs[position]
					if id == candidate.ID || len(possibleDuplicates[position]) >= 5 {
						continue
					}
					if nullStringDistinct(importSourceID, nullString(candidate.Source.ImportSourceID)) || nullStringDistinct(importBatchID, nullString(candidate.Source.ImportBatchID)) {
						possibleDuplicates[position] = append(possibleDuplicates[position], id)
					}
				}
			}
			return stmt.Err()
		}()
		if err != nil {
			return err
		}
	}
	return nil
}

func nullStringDistinct(a, b sql.NullString) bool {
	return a.Valid != b.Valid || (a.Valid && a.String != b.String)
}
