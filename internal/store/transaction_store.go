package store

import (
	"context"
	"fmt"
	"strings"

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
	return s.queryTransactions(ctx, strings.Join(clauses, " AND "), args, transactionListCapacity(limit))
}

func (s *SQLiteStore) SearchTransactions(ctx context.Context, query string, limit int) ([]core.Transaction, error) {
	if limit <= 0 {
		limit = 50
	}
	needle := "%" + query + "%"
	return s.queryTransactions(ctx, "t.removed = 0 AND (t.name LIKE ? OR t.merchant_name LIKE ? OR t.note LIKE ?)", []any{needle, needle, needle, limit, 0}, transactionListCapacity(limit))
}

func transactionListCapacity(limit int) int {
	if limit < 0 {
		return 0
	}
	return min(limit, 50)
}

func (s *SQLiteStore) queryTransactions(ctx context.Context, where string, args []any, capacity int) ([]core.Transaction, error) {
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

	transactions := make([]core.Transaction, 0, capacity)
	for rows.Next() {
		tx, err := scanTransactionRow(rows)
		if err != nil {
			return nil, err
		}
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
	for i := range transactions {
		ids[i] = transactions[i].ID
	}

	query := `
SELECT tt.transaction_id, t.id, t.name, t.updated_at
FROM tags t
JOIN transaction_tags tt ON tt.tag_id = t.id
WHERE tt.transaction_id IN (` + s.stmts.placeholderList(len(transactions)) + `)
ORDER BY t.name ASC, t.id ASC`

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
		if len(tags) == 0 {
			transactions[i].TagIDs = []string{}
			continue
		}
		transactions[i].TagIDs = make([]string, len(tags))
		for j, tag := range tags {
			transactions[i].TagIDs[j] = tag.ID
		}
	}
	return nil
}

func (s *SQLiteStore) UpsertImportedTransaction(ctx context.Context, tx *core.Transaction, sourceRowHash string) (inserted bool, possibleDuplicateIDs []string, err error) {
	insertedRows, duplicates, err := s.UpsertImportedTransactions(ctx, []core.Transaction{*tx}, []string{sourceRowHash})
	if err != nil {
		return false, nil, err
	}
	return insertedRows[0], duplicates[0], nil
}
