package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/ncruces/go-sqlite3"
	"github.com/thedavidweng/money/internal/core"
)

const (
	transactionQueryRemovedExclude = 1 << iota
	transactionQueryRemovedOnly
	transactionQueryAccount
	transactionQueryCategory
	transactionQueryMerchant
	transactionQueryTag
	transactionQueryNeedsReview
	transactionQueryPending
	transactionQueryRecurring
	transactionQueryNonRecurring
	transactionQueryDateFrom
	transactionQueryDateTo
	transactionQuerySearch
)

type transactionQuery struct {
	mask        int
	accountID   string
	categoryID  string
	merchant    string
	tagID       string
	needsReview int64
	pending     int64
	dateFrom    string
	dateTo      string
	search      string
	limit       int
	offset      int
	capacity    int
}

var (
	emptyTransactionTags   = []core.Tag{}
	emptyTransactionTagIDs = []string{}
)

func (s *SQLiteStore) ListTransactions(ctx context.Context, query *TransactionListQuery) ([]core.Transaction, error) {
	nativeQuery := transactionQuery{mask: transactionQueryRemovedExclude}
	switch query.RemovedMode {
	case "", RemovedExclude:
	case RemovedOnly:
		nativeQuery.mask = transactionQueryRemovedOnly
	case RemovedInclude:
		nativeQuery.mask = 0
	default:
		return nil, fmt.Errorf("unsupported removed mode %q", query.RemovedMode)
	}
	if query.AccountID != "" {
		nativeQuery.mask |= transactionQueryAccount
		nativeQuery.accountID = query.AccountID
	}
	if query.CategoryID != "" {
		nativeQuery.mask |= transactionQueryCategory
		nativeQuery.categoryID = query.CategoryID
	}
	if query.Merchant != "" {
		nativeQuery.mask |= transactionQueryMerchant
		nativeQuery.merchant = "%" + query.Merchant + "%"
	}
	if query.TagID != "" {
		nativeQuery.mask |= transactionQueryTag
		nativeQuery.tagID = query.TagID
	}
	if query.NeedsReview != nil {
		nativeQuery.mask |= transactionQueryNeedsReview
		nativeQuery.needsReview = int64(boolInt(*query.NeedsReview))
	}
	if query.Pending != nil {
		nativeQuery.mask |= transactionQueryPending
		nativeQuery.pending = int64(boolInt(*query.Pending))
	}
	if query.Recurring != nil {
		if *query.Recurring {
			nativeQuery.mask |= transactionQueryRecurring
		} else {
			nativeQuery.mask |= transactionQueryNonRecurring
		}
	}
	if query.DateFrom != "" {
		nativeQuery.mask |= transactionQueryDateFrom
		nativeQuery.dateFrom = query.DateFrom
	}
	if query.DateTo != "" {
		nativeQuery.mask |= transactionQueryDateTo
		nativeQuery.dateTo = query.DateTo
	}
	nativeQuery.limit = query.Limit
	if nativeQuery.limit <= 0 {
		nativeQuery.limit = 50
	}
	nativeQuery.offset = query.Offset
	nativeQuery.capacity = transactionListCapacity(nativeQuery.limit)
	return s.queryTransactions(ctx, &nativeQuery)
}

func (s *SQLiteStore) SearchTransactions(ctx context.Context, query string, limit int) ([]core.Transaction, error) {
	if limit <= 0 {
		limit = 50
	}
	return s.queryTransactions(ctx, &transactionQuery{
		mask:     transactionQueryRemovedExclude | transactionQuerySearch,
		search:   "%" + query + "%",
		limit:    limit,
		capacity: transactionListCapacity(limit),
	})
}

func transactionListCapacity(limit int) int {
	if limit < 0 {
		return 0
	}
	return min(limit, 50)
}

const transactionSelectSQL = `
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
WHERE `

func transactionQuerySQL(mask int) string {
	clauses := make([]string, 0, 14)
	clauses = append(clauses, "1=1")
	if mask&transactionQueryRemovedExclude != 0 {
		clauses = append(clauses, "t.removed = 0")
	}
	if mask&transactionQueryRemovedOnly != 0 {
		clauses = append(clauses, "t.removed = 1")
	}
	if mask&transactionQueryAccount != 0 {
		clauses = append(clauses, "t.account_id = ?")
	}
	if mask&transactionQueryCategory != 0 {
		clauses = append(clauses, "t.category_id = ?")
	}
	if mask&transactionQueryMerchant != 0 {
		clauses = append(clauses, "(t.merchant_name LIKE ? OR t.name LIKE ?)")
	}
	if mask&transactionQueryTag != 0 {
		clauses = append(clauses, `EXISTS (SELECT 1 FROM transaction_tags tt WHERE tt.transaction_id = t.id AND tt.tag_id = ?)`)
	}
	if mask&transactionQueryNeedsReview != 0 {
		clauses = append(clauses, "t.needs_review = ?")
	}
	if mask&transactionQueryPending != 0 {
		clauses = append(clauses, "t.pending = ?")
	}
	if mask&transactionQueryRecurring != 0 {
		clauses = append(clauses, "t.recurring_id IS NOT NULL")
	}
	if mask&transactionQueryNonRecurring != 0 {
		clauses = append(clauses, "t.recurring_id IS NULL")
	}
	if mask&transactionQueryDateFrom != 0 {
		clauses = append(clauses, "t.date >= ?")
	}
	if mask&transactionQueryDateTo != 0 {
		clauses = append(clauses, "t.date <= ?")
	}
	if mask&transactionQuerySearch != 0 {
		clauses = append(clauses, "(t.name LIKE ? OR t.merchant_name LIKE ? OR t.note LIKE ?)")
	}
	return transactionSelectSQL + strings.Join(clauses, " AND ") + `
ORDER BY t.date DESC, t.pending DESC, t.id ASC
LIMIT ? OFFSET ?`
}

func bindTransactionQuery(stmt *sqlite3.Stmt, query *transactionQuery) error {
	binder := nativeBinder{stmt: stmt, param: 1}
	if query.mask&transactionQueryAccount != 0 {
		binder.text(query.accountID)
	}
	if query.mask&transactionQueryCategory != 0 {
		binder.text(query.categoryID)
	}
	if query.mask&transactionQueryMerchant != 0 {
		binder.text(query.merchant)
		binder.text(query.merchant)
	}
	if query.mask&transactionQueryTag != 0 {
		binder.text(query.tagID)
	}
	if query.mask&transactionQueryNeedsReview != 0 {
		binder.int64(query.needsReview)
	}
	if query.mask&transactionQueryPending != 0 {
		binder.int64(query.pending)
	}
	if query.mask&transactionQueryDateFrom != 0 {
		binder.text(query.dateFrom)
	}
	if query.mask&transactionQueryDateTo != 0 {
		binder.text(query.dateTo)
	}
	if query.mask&transactionQuerySearch != 0 {
		binder.text(query.search)
		binder.text(query.search)
		binder.text(query.search)
	}
	binder.int64(int64(query.limit))
	binder.int64(int64(query.offset))
	return binder.err
}

func (s *SQLiteStore) queryTransactions(ctx context.Context, query *transactionQuery) ([]core.Transaction, error) {
	transactions := make([]core.Transaction, 0, query.capacity)
	interned := make(map[string]string)
	err := s.withRawSQLiteConn(ctx, func(rawConn *sqlite3.Conn) error {
		stmt, err := s.nativeStmt(rawConn, "tx-list", query.mask, transactionQuerySQL)
		if err != nil {
			return err
		}
		defer func() { _ = stmt.Reset() }()
		if err := stmt.Reset(); err != nil {
			return err
		}
		if err := bindTransactionQuery(stmt, query); err != nil {
			return err
		}
		for stmt.Step() {
			transactions = append(transactions, scanNativeTransactionRow(stmt, interned))
		}
		if err := stmt.Err(); err != nil {
			return err
		}
		if err := stmt.Reset(); err != nil {
			return err
		}
		return s.hydrateTransactionTagsNative(rawConn, transactions, interned)
	})
	if err != nil {
		return nil, err
	}
	return transactions, nil
}

func (s *SQLiteStore) transactionTagsLookupSQL(count int) string {
	return `
SELECT tt.transaction_id, t.id, t.name, t.updated_at
FROM tags t
JOIN transaction_tags tt ON tt.tag_id = t.id
WHERE tt.transaction_id IN (` + s.stmts.placeholderList(count) + `)
ORDER BY t.name ASC, t.id ASC`
}

func (s *SQLiteStore) hydrateTransactionTagsNative(rawConn *sqlite3.Conn, transactions []core.Transaction, interned map[string]string) error {
	if len(transactions) == 0 {
		return nil
	}
	for i := range transactions {
		transactions[i].Tags = emptyTransactionTags
		transactions[i].TagIDs = emptyTransactionTagIDs
	}

	var tagsByTxID map[string][]core.Tag
	const chunkSize = 250
	for start := 0; start < len(transactions); start += chunkSize {
		end := min(start+chunkSize, len(transactions))
		chunk := transactions[start:end]
		err := func() error {
			stmt, err := s.nativeStmt(rawConn, "tx-tags", len(chunk), s.transactionTagsLookupSQL)
			if err != nil {
				return err
			}
			defer func() { _ = stmt.Reset() }()
			if err := stmt.Reset(); err != nil {
				return err
			}
			binder := nativeBinder{stmt: stmt, param: 1}
			for i := range chunk {
				binder.text(chunk[i].ID)
			}
			if binder.err != nil {
				return binder.err
			}
			for stmt.Step() {
				txID := nativeText(stmt, 0, interned)
				tag := core.Tag{
					ID:        nativeText(stmt, 1, interned),
					Name:      nativeText(stmt, 2, interned),
					UpdatedAt: nativeText(stmt, 3, interned),
				}
				if tagsByTxID == nil {
					tagsByTxID = make(map[string][]core.Tag, len(chunk))
				}
				tagsByTxID[txID] = append(tagsByTxID[txID], tag)
			}
			return stmt.Err()
		}()
		if err != nil {
			return err
		}
	}
	if tagsByTxID == nil {
		return nil
	}

	for i := range transactions {
		tags := tagsByTxID[transactions[i].ID]
		if len(tags) == 0 {
			continue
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
	insertedRows, duplicates, err := s.UpsertImportedTransactions(ctx, []core.Transaction{*tx}, []string{sourceRowHash})
	if err != nil {
		return false, nil, err
	}
	return insertedRows[0], duplicates[0], nil
}
