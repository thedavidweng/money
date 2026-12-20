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

	positions, err := s.filterExistingImportedTransactions(ctx, txs, sourceRowHashes)
	if err != nil {
		return nil, nil, err
	}
	if len(positions) == 0 {
		return inserted, possibleDuplicates, nil
	}
	for _, rows := range batchChunkSizes(len(positions), 250) {
		if _, err := s.cachedLookupStmt(ctx, "import-insert", rows, importedTransactionInsertSQL(rows)); err != nil {
			return nil, nil, err
		}
	}
	duplicateKeyCount := len(distinctImportDuplicateKeys(txs, positions))
	for _, rows := range batchChunkSizes(duplicateKeyCount, 250) {
		if _, err := s.cachedLookupStmt(ctx, "import-duplicates", rows, importDuplicateLookupSQL(rows)); err != nil {
			return nil, nil, err
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = tx.Rollback() }()
	now := time.Now().UTC().Format(time.RFC3339)
	for start := 0; start < len(positions); start += 250 {
		end := min(start+250, len(positions))
		chunk := positions[start:end]
		args := make([]any, 0, len(chunk)*20)
		for _, position := range chunk {
			args = append(args, importedTransactionArgs(&txs[position], sourceRowHashes[position], now)...)
		}
		stmt, err := s.lookupStmt(ctx, tx, "import-insert", len(chunk), importedTransactionInsertSQL(len(chunk)))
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
	if err := lookupImportedPossibleDuplicates(ctx, s, tx, txs, positions, possibleDuplicates); err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return inserted, possibleDuplicates, nil
}

func (s *SQLiteStore) filterExistingImportedTransactions(ctx context.Context, txs []core.Transaction, sourceRowHashes []string) ([]int, error) {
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
			placeholders := make([]string, len(chunk))
			args := []any{group.source, group.batch}
			for i, hash := range chunk {
				placeholders[i] = "?"
				args = append(args, hash)
			}
			sqlText := `SELECT source_row_hash FROM transactions WHERE import_source_id = ? AND import_batch_id = ? AND source_row_hash IN (` + strings.Join(placeholders, ",") + `)`
			stmt, err := s.cachedLookupStmt(ctx, "import-hashes", len(chunk), sqlText)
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

func importedTransactionArgs(tx *core.Transaction, sourceRowHash, now string) []any {
	lastChanged := tx.LastChangedAt
	if lastChanged == "" {
		lastChanged = now
	}
	return []any{
		tx.ID, tx.AccountID, tx.Source.Kind,
		nullString(tx.Source.ImportSourceID), nullString(tx.Source.ImportBatchID), sourceRowHash,
		tx.Date, tx.AmountMinorUnits, tx.Currency, tx.Name, nullString(&tx.MerchantName),
		nullString(tx.CategoryID), nullString(tx.CategoryName), tx.CategorySource,
		nullString(tx.ProviderCategory), nullString(tx.ProviderSubcategory),
		boolInt(tx.Pending), nullString(tx.Note), now, lastChanged,
	}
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

func lookupImportedPossibleDuplicates(ctx context.Context, s *SQLiteStore, tx *sql.Tx, txs []core.Transaction, positions []int, possibleDuplicates [][]string) error {
	keys := distinctImportDuplicateKeys(txs, positions)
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
			args = append(args, key.accountID, key.date, key.amount)
		}
		sqlText := importDuplicateLookupSQL(len(chunk))
		stmt, err := s.lookupStmt(ctx, tx, "import-duplicates", len(chunk), sqlText)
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
