package store

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"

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

	interner := newArgInterner(len(txs) * 2)
	positions, err := s.filterExistingImportedTransactions(ctx, txs, sourceRowHashes, interner)
	if err != nil {
		return nil, nil, err
	}
	if len(positions) == 0 {
		return inserted, possibleDuplicates, nil
	}
	for _, rows := range s.stmts.chunkSizeList(len(positions), importInsertChunkSize) {
		if _, err := s.cachedStmt(ctx, "import-insert", rows, importedTransactionInsertSQL); err != nil {
			return nil, nil, err
		}
	}
	duplicateKeys := distinctImportDuplicateKeys(txs, positions)
	for _, rows := range s.stmts.chunkSizeList(len(duplicateKeys), 250) {
		if _, err := s.cachedStmt(ctx, "import-duplicates", rows, importDuplicateLookupSQL); err != nil {
			return nil, nil, err
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := lookupImportedPossibleDuplicates(ctx, s, tx, txs, positions, duplicateKeys, possibleDuplicates, interner); err != nil {
		return nil, nil, err
	}
	appendInputImportDuplicates(txs, positions, possibleDuplicates)
	now := time.Now().UTC().Format(time.RFC3339)
	args := make([]any, 0, min(len(positions), importInsertChunkSize)*20)
	for start := 0; start < len(positions); start += importInsertChunkSize {
		end := min(start+importInsertChunkSize, len(positions))
		chunk := positions[start:end]
		args = args[:0]
		for _, position := range chunk {
			args = importedTransactionArgs(args, &txs[position], sourceRowHashes[position], now, interner)
		}
		stmt, err := s.txStmt(ctx, tx, "import-insert", len(chunk), importedTransactionInsertSQL)
		if err != nil {
			return nil, nil, err
		}
		if _, err := stmt.ExecContext(ctx, args...); err != nil {
			_ = stmt.Close()
			return nil, nil, err
		}
		if err := stmt.Close(); err != nil {
			return nil, nil, err
		}
	}
	for _, position := range positions {
		inserted[position] = true
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return inserted, possibleDuplicates, nil
}

func (s *SQLiteStore) filterExistingImportedTransactions(ctx context.Context, txs []core.Transaction, sourceRowHashes []string, interner *argInterner) ([]int, error) {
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
			args := make([]any, 0, len(chunk)+2)
			args = append(args, interner.stringArg(group.source), interner.stringArg(group.batch))
			for _, hash := range chunk {
				args = append(args, interner.stringArg(hash))
			}
			stmt, err := s.cachedStmt(ctx, "import-hashes", len(chunk), importHashLookupSQL)
			if err != nil {
				return nil, err
			}
			rows, err := stmt.QueryContext(ctx, args...)
			if err != nil {
				return nil, err
			}
			for rows.Next() {
				var hash string
				if err := rows.Scan(&hash); err != nil {
					_ = rows.Close()
					return nil, err
				}
				existing[hashKey{group.source, group.batch, hash}] = true
			}
			if err := rows.Err(); err != nil {
				_ = rows.Close()
				return nil, err
			}
			if err := rows.Close(); err != nil {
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

func importHashLookupSQL(count int) string {
	placeholders := make([]string, count)
	for i := range placeholders {
		placeholders[i] = "?"
	}
	return `SELECT source_row_hash FROM transactions WHERE import_source_id = ? AND import_batch_id = ? AND source_row_hash IN (` + strings.Join(placeholders, ",") + `)`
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

func importedTransactionArgs(args []any, tx *core.Transaction, sourceRowHash, now string, interner *argInterner) []any {
	lastChanged := tx.LastChangedAt
	if lastChanged == "" {
		lastChanged = now
	}
	return append(args,
		interner.stringArg(tx.ID), interner.stringArg(tx.AccountID), interner.stringArg(tx.Source.Kind),
		interner.nullStringPtrValue(tx.Source.ImportSourceID), interner.nullStringPtrValue(tx.Source.ImportBatchID), interner.stringArg(sourceRowHash),
		interner.stringArg(tx.Date), interner.int64Arg(tx.AmountMinorUnits), interner.stringArg(tx.Currency), interner.stringArg(tx.Name), interner.nullStringValue(tx.MerchantName),
		interner.nullStringPtrValue(tx.CategoryID), interner.nullStringPtrValue(tx.CategoryName), interner.stringArg(tx.CategorySource),
		interner.nullStringPtrValue(tx.ProviderCategory), interner.nullStringPtrValue(tx.ProviderSubcategory),
		interner.intArg(boolInt(tx.Pending)), interner.nullStringPtrValue(tx.Note), interner.stringArg(now), interner.stringArg(lastChanged),
	)
}

type importDuplicateKey struct {
	accountID string
	date      string
	amount    int64
}

func distinctImportDuplicateKeys(txs []core.Transaction, positions []int) []importDuplicateKey {
	keys := make([]importDuplicateKey, 0, len(positions))
	seen := make(map[importDuplicateKey]struct{}, len(positions))
	for _, position := range positions {
		tx := txs[position]
		key := importDuplicateKey{tx.AccountID, tx.Date, tx.AmountMinorUnits}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		keys = append(keys, key)
	}
	return keys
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

func appendInputImportDuplicates(txs []core.Transaction, positions []int, possibleDuplicates [][]string) {
	positionsByKey := make(map[importDuplicateKey][]int, len(positions))
	for _, position := range positions {
		tx := txs[position]
		key := importDuplicateKey{tx.AccountID, tx.Date, tx.AmountMinorUnits}
		positionsByKey[key] = append(positionsByKey[key], position)
	}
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

func lookupImportedPossibleDuplicates(ctx context.Context, s *SQLiteStore, tx *sql.Tx, txs []core.Transaction, positions []int, keys []importDuplicateKey, possibleDuplicates [][]string, interner *argInterner) error {
	if len(keys) == 0 {
		return nil
	}
	positionsByKey := make(map[importDuplicateKey][]int, len(keys))
	for _, position := range positions {
		tx := txs[position]
		key := importDuplicateKey{tx.AccountID, tx.Date, tx.AmountMinorUnits}
		positionsByKey[key] = append(positionsByKey[key], position)
	}
	for start := 0; start < len(keys); start += 250 {
		end := min(start+250, len(keys))
		chunk := keys[start:end]
		args := make([]any, 0, len(chunk)*3)
		for _, key := range chunk {
			args = append(args, interner.stringArg(key.accountID), interner.stringArg(key.date), interner.int64Arg(key.amount))
		}
		stmt, err := s.txStmt(ctx, tx, "import-duplicates", len(chunk), importDuplicateLookupSQL)
		if err != nil {
			return err
		}
		rows, err := stmt.QueryContext(ctx, args...)
		if err != nil {
			_ = stmt.Close()
			return err
		}
		for rows.Next() {
			var key importDuplicateKey
			var id string
			var importSourceID, importBatchID sql.NullString
			if err := rows.Scan(&key.accountID, &key.date, &key.amount, &id, &importSourceID, &importBatchID); err != nil {
				_ = rows.Close()
				_ = stmt.Close()
				return err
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
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			_ = stmt.Close()
			return err
		}
		if err := rows.Close(); err != nil {
			_ = stmt.Close()
			return err
		}
		if err := stmt.Close(); err != nil {
			return err
		}
	}
	return nil
}

func nullStringDistinct(a, b sql.NullString) bool {
	return a.Valid != b.Valid || (a.Valid && a.String != b.String)
}
