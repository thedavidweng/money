package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/thedavidweng/money/internal/core"
)

func (s *SQLiteStore) ListTransactions(ctx context.Context, query *TransactionListQuery) ([]core.Transaction, error) {
	clauses := []string{"1=1"}
	args := []any{}
	switch query.RemovedMode {
	case "", RemovedExclude:
		clauses = append(clauses, "t.removed = 0")
	case RemovedOnly:
		clauses = append(clauses, "t.removed = 1")
	case RemovedInclude:
	default:
		return nil, fmt.Errorf("unsupported removed mode %q", query.RemovedMode)
	}
	if query.AccountID != "" {
		clauses = append(clauses, "t.account_id = ?")
		args = append(args, query.AccountID)
	}
	if query.CategoryID != "" {
		clauses = append(clauses, "t.category_id = ?")
		args = append(args, query.CategoryID)
	}
	if query.Merchant != "" {
		clauses = append(clauses, "(t.merchant_name LIKE ? OR t.name LIKE ?)")
		needle := "%" + query.Merchant + "%"
		args = append(args, needle, needle)
	}
	if query.TagID != "" {
		clauses = append(clauses, `EXISTS (SELECT 1 FROM transaction_tags tt WHERE tt.transaction_id = t.id AND tt.tag_id = ?)`)
		args = append(args, query.TagID)
	}
	if query.NeedsReview != nil {
		clauses = append(clauses, "t.needs_review = ?")
		args = append(args, boolInt(*query.NeedsReview))
	}
	if query.Pending != nil {
		clauses = append(clauses, "t.pending = ?")
		args = append(args, boolInt(*query.Pending))
	}
	if query.Recurring != nil {
		if *query.Recurring {
			clauses = append(clauses, "t.recurring_id IS NOT NULL")
		} else {
			clauses = append(clauses, "t.recurring_id IS NULL")
		}
	}
	if query.DateFrom != "" {
		clauses = append(clauses, "t.date >= ?")
		args = append(args, query.DateFrom)
	}
	if query.DateTo != "" {
		clauses = append(clauses, "t.date <= ?")
		args = append(args, query.DateTo)
	}
	limit := query.Limit
	if limit <= 0 {
		limit = 50
	}
	args = append(args, limit, query.Offset)
	return s.queryTransactions(ctx, strings.Join(clauses, " AND "), args)
}

func (s *SQLiteStore) SearchTransactions(ctx context.Context, query string, limit int) ([]core.Transaction, error) {
	if limit <= 0 {
		limit = 50
	}
	needle := "%" + query + "%"
	return s.queryTransactions(ctx, "t.removed = 0 AND (t.name LIKE ? OR t.merchant_name LIKE ? OR t.note LIKE ?)", []any{needle, needle, needle, limit, 0})
}

func (s *SQLiteStore) queryTransactions(ctx context.Context, where string, args []any) ([]core.Transaction, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT
  t.id, t.account_id, t.date, t.authorized_date, t.datetime, t.authorized_datetime,
  t.amount_minor_units, t.currency, t.name, COALESCE(t.merchant_name, ''),
  t.category_id, t.category_name, t.category_source, t.provider_category, t.provider_subcategory,
  t.pending, t.removed, t.needs_review, t.note, t.recurring_id, t.updated_at,
  t.source_kind, COALESCE(pi.provider, ''), t.provider_item_id, COALESCE(pi.provider_external_item_id, ''),
  COALESCE(pi.institution_id, ''), t.provider_account_id, t.provider_transaction_id,
  t.import_source_id, t.import_batch_id,
  COALESCE(NULLIF(a.alias, ''), NULLIF(a.name, ''), NULLIF(a.official_name, ''), '') AS account_name
FROM transactions t
LEFT JOIN provider_items pi ON pi.id = t.provider_item_id
LEFT JOIN accounts a ON a.id = t.account_id
WHERE `+where+`
ORDER BY t.date DESC, t.pending DESC, t.id ASC
LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	transactions := []core.Transaction{}
	for rows.Next() {
		var tx core.Transaction
		var authorizedDate, datetimeValue, authorizedDatetime sql.NullString
		var categoryID, categoryName, providerCategory, providerSubcategory sql.NullString
		var note, recurringID sql.NullString
		var provider, providerItemID, providerExternalItemID, institutionID, providerAccountID, providerTransactionID sql.NullString
		var importSourceID, importBatchID sql.NullString
		if err := rows.Scan(
			&tx.ID, &tx.AccountID, &tx.Date, &authorizedDate, &datetimeValue, &authorizedDatetime,
			&tx.AmountMinorUnits, &tx.Currency, &tx.Name, &tx.MerchantName,
			&categoryID, &categoryName, &tx.CategorySource, &providerCategory, &providerSubcategory,
			&tx.Pending, &tx.Removed, &tx.NeedsReview, &note, &recurringID, &tx.LastChangedAt,
			&tx.Source.Kind, &provider, &providerItemID, &providerExternalItemID,
			&institutionID, &providerAccountID, &providerTransactionID,
			&importSourceID, &importBatchID, &tx.AccountName,
		); err != nil {
			return nil, err
		}
		tx.AuthorizedDate = stringPtr(authorizedDate)
		tx.Datetime = stringPtr(datetimeValue)
		tx.AuthorizedDatetime = stringPtr(authorizedDatetime)
		tx.Amount = core.FormatMinorUnits(tx.AmountMinorUnits, tx.Currency)
		tx.CategoryID = stringPtr(categoryID)
		tx.CategoryName = stringPtr(categoryName)
		tx.ProviderCategory = stringPtr(providerCategory)
		tx.ProviderSubcategory = stringPtr(providerSubcategory)
		tx.Note = stringPtr(note)
		tx.RecurringTransactionID = stringPtr(recurringID)
		tx.Source = source(tx.Source.Kind, provider, providerItemID, providerExternalItemID, institutionID, providerAccountID, providerTransactionID, importSourceID, importBatchID)
		transactions = append(transactions, tx)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.hydrateTransactionTags(ctx, transactions); err != nil {
		return nil, err
	}
	return transactions, nil
}

func (s *SQLiteStore) hydrateTransactionTags(ctx context.Context, transactions []core.Transaction) error {
	if len(transactions) == 0 {
		return nil
	}

	ids := make([]any, len(transactions))
	placeholders := make([]string, len(transactions))
	for i := range transactions {
		ids[i] = transactions[i].ID
		placeholders[i] = "?"
	}

	query := fmt.Sprintf(`
SELECT tt.transaction_id, t.id, t.name, t.updated_at
FROM tags t
JOIN transaction_tags tt ON tt.tag_id = t.id
WHERE tt.transaction_id IN (%s)
ORDER BY t.name ASC, t.id ASC`, strings.Join(placeholders, ","))

	rows, err := s.db.QueryContext(ctx, query, ids...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()

	tagsByTxID := make(map[string][]core.Tag)
	for rows.Next() {
		var txID string
		var tag core.Tag
		if err := rows.Scan(&txID, &tag.ID, &tag.Name, &tag.UpdatedAt); err != nil {
			return err
		}
		tagsByTxID[txID] = append(tagsByTxID[txID], tag)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for i := range transactions {
		tags := tagsByTxID[transactions[i].ID]
		if tags == nil {
			tags = []core.Tag{}
		}
		transactions[i].Tags = tags
		transactions[i].TagIDs = make([]string, len(tags))
		for j, tag := range tags {
			transactions[i].TagIDs[j] = tag.ID
		}
	}
	return nil
}

func (s *SQLiteStore) UpsertImportedTransaction(ctx context.Context, tx *core.Transaction, sourceRowHash string) (inserted bool, possibleDuplicateIDs []string, err error) {
	now := time.Now().UTC().Format(time.RFC3339)
	lastChanged := tx.LastChangedAt
	if lastChanged == "" {
		lastChanged = now
	}
	_, err = s.db.ExecContext(ctx, `
INSERT INTO transactions (
  id, account_id, source_kind, import_source_id, import_batch_id, source_row_hash,
  date, amount_minor_units, currency, name, merchant_name,
  category_id, category_name, category_source, provider_category, provider_subcategory,
  pending, removed, needs_review, note, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULLIF(?, ''), NULLIF(?, ''), ?, NULLIF(?, ''), NULLIF(?, ''), ?, 0, 0, NULLIF(?, ''), ?, ?)`,
		tx.ID, tx.AccountID, tx.Source.Kind,
		nullString(tx.Source.ImportSourceID), nullString(tx.Source.ImportBatchID), sourceRowHash,
		tx.Date, tx.AmountMinorUnits, tx.Currency, tx.Name, nullString(&tx.MerchantName),
		nullString(tx.CategoryID), nullString(tx.CategoryName), tx.CategorySource,
		nullString(tx.ProviderCategory), nullString(tx.ProviderSubcategory),
		boolInt(tx.Pending), nullString(tx.Note), now, lastChanged)
	if err != nil {
		if isUniqueConstraintError(err) {
			return false, nil, nil // same-batch duplicate, skipped
		}
		return false, nil, err
	}

	possibleDups, err := s.findPossibleDuplicates(ctx, tx)
	return true, possibleDups, err
}

func (s *SQLiteStore) findPossibleDuplicates(ctx context.Context, tx *core.Transaction) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id FROM transactions
WHERE account_id = ? AND date = ? AND amount_minor_units = ? AND id != ?
  AND (import_source_id IS DISTINCT FROM ? OR import_batch_id IS DISTINCT FROM ?)
LIMIT 5`,
		tx.AccountID, tx.Date, tx.AmountMinorUnits, tx.ID,
		nullString(tx.Source.ImportSourceID), nullString(tx.Source.ImportBatchID))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func isUniqueConstraintError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint failed") || strings.Contains(msg, "constraint violation")
}
