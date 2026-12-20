package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/thedavidweng/money/internal/core"
)

func (s *SQLiteStore) UpsertAccount(ctx context.Context, account *core.FinancialAccount) error {
	now := time.Now().UTC().Format(time.RFC3339)
	id, err := core.NewLocalID("acc_")
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
INSERT INTO accounts (
  id, provider_item_id, provider_account_id, source_kind, name, official_name, mask,
  type, subtype, current_balance_minor_units, available_balance_minor_units,
  available_credit_minor_units, currency, created_at, updated_at
) VALUES (?, ?, ?, 'provider', ?, NULLIF(?, ''), NULLIF(?, ''), ?, NULLIF(?, ''), ?, ?, ?, ?, ?, ?)
ON CONFLICT(provider_item_id, provider_account_id) DO UPDATE SET
  name = excluded.name,
  official_name = excluded.official_name,
  mask = excluded.mask,
  type = excluded.type,
  subtype = excluded.subtype,
  current_balance_minor_units = excluded.current_balance_minor_units,
  available_balance_minor_units = excluded.available_balance_minor_units,
  available_credit_minor_units = excluded.available_credit_minor_units,
  currency = excluded.currency,
  updated_at = excluded.updated_at`,
		id, account.ProviderItemID, account.ProviderAccountID, account.Name, account.OfficialName, account.Mask,
		account.Type, account.Subtype, account.CurrentBalanceMinorUnits, account.AvailableBalanceMinorUnits,
		account.AvailableCreditMinorUnits, account.Currency, now, now)
	return err
}

// sqlExecer is the common interface satisfied by both *sql.DB and *sql.Tx.
type sqlExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

const transactionUpsertColumnsSQL = `
INSERT INTO transactions (
  id, account_id, provider_item_id, provider_transaction_id, provider_account_id,
  source_kind, date, authorized_date, amount_minor_units, currency, name, merchant_name,
  category_name, category_source, provider_category, provider_subcategory,
  pending, removed, needs_review, created_at, updated_at
) VALUES `

const transactionUpsertValuesSQL = `(?, ?, ?, ?, ?, 'provider', ?, ?, ?, ?, ?, NULLIF(?, ''), ?, ?, ?, ?, ?, 0, 0, ?, ?)`

const transactionUpsertConflictSQL = `
ON CONFLICT(provider_item_id, provider_transaction_id) DO UPDATE SET
  account_id = excluded.account_id,
  provider_account_id = excluded.provider_account_id,
  date = excluded.date,
  authorized_date = excluded.authorized_date,
  amount_minor_units = excluded.amount_minor_units,
  currency = excluded.currency,
  name = excluded.name,
  merchant_name = excluded.merchant_name,
  category_name = excluded.category_name,
  category_source = excluded.category_source,
  provider_category = excluded.provider_category,
  provider_subcategory = excluded.provider_subcategory,
  pending = excluded.pending,
  removed = 0,
  updated_at = excluded.updated_at
WHERE transactions.account_id IS NOT excluded.account_id
   OR transactions.provider_account_id IS NOT excluded.provider_account_id
   OR transactions.date IS NOT excluded.date
   OR transactions.authorized_date IS NOT excluded.authorized_date
   OR transactions.amount_minor_units IS NOT excluded.amount_minor_units
   OR transactions.currency IS NOT excluded.currency
   OR transactions.name IS NOT excluded.name
   OR transactions.merchant_name IS NOT excluded.merchant_name
   OR transactions.category_name IS NOT excluded.category_name
   OR transactions.category_source IS NOT excluded.category_source
   OR transactions.provider_category IS NOT excluded.provider_category
   OR transactions.provider_subcategory IS NOT excluded.provider_subcategory
   OR transactions.pending IS NOT excluded.pending
   OR transactions.removed != 0`

const transactionUpsertSQL = transactionUpsertColumnsSQL + transactionUpsertValuesSQL + transactionUpsertConflictSQL

func (s *SQLiteStore) UpsertTransaction(ctx context.Context, transaction *core.ProviderTransaction) error {
	accountID, err := existingAccountIDForProviderAccount(ctx, s.db, transaction.ProviderItemID, transaction.ProviderAccountID)
	if err != nil {
		return err
	}
	id, err := core.NewLocalID("tx_")
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = s.db.ExecContext(ctx, transactionUpsertSQL, transactionUpsertArgs(transaction, id, accountID, now)...)
	return err
}

// UpsertTransactions inserts or updates multiple transactions in a single SQL transaction.
func (s *SQLiteStore) UpsertTransactions(ctx context.Context, transactions []core.ProviderTransaction) error {
	if len(transactions) == 0 {
		return nil
	}
	deduped := dedupeProviderTransactions(transactions)
	upsertSizes := map[int]bool{}
	for remaining := len(deduped); remaining > 0; remaining -= 250 {
		upsertSizes[min(250, remaining)] = true
	}
	for rows := range upsertSizes {
		if _, err := s.cachedTransactionBatchUpsertStmt(ctx, rows); err != nil {
			return err
		}
	}
	for _, rows := range batchChunkSizes(len(deduped), 250) {
		if _, err := s.cachedLookupStmt(ctx, "provider-transactions", rows, providerTransactionLookupSQL(rows)); err != nil {
			return err
		}
	}
	accountKeys := make([]providerAccountKey, 0, len(deduped))
	seenAccounts := make(map[providerAccountKey]struct{}, len(deduped))
	for i := range deduped {
		key := providerAccountKey{deduped[i].ProviderItemID, deduped[i].ProviderAccountID}
		if _, ok := seenAccounts[key]; ok {
			continue
		}
		seenAccounts[key] = struct{}{}
		accountKeys = append(accountKeys, key)
	}
	for _, rows := range batchChunkSizes(len(accountKeys), 150) {
		if _, err := s.cachedLookupStmt(ctx, "accounts", rows, accountLookupSQL(rows)); err != nil {
			return err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	accountIDs, err := s.existingAccountIDsForProviderAccounts(ctx, tx, accountKeys)
	if err != nil {
		return err
	}
	existingRows, err := s.existingProviderTransactionRows(ctx, tx, deduped)
	if err != nil {
		return err
	}
	pending := deduped[:0]
	for i := range deduped {
		transaction := &deduped[i]
		accountID := accountIDs[providerAccountKey{transaction.ProviderItemID, transaction.ProviderAccountID}]
		key := providerTransactionKey{transaction.ProviderItemID, transaction.ProviderTransactionID}
		if row, ok := existingRows[key]; ok && row.unchanged(transaction, accountID) {
			continue
		}
		pending = append(pending, *transaction)
	}
	if len(pending) == 0 {
		return tx.Commit()
	}
	now := time.Now().UTC().Format(time.RFC3339)
	const chunkSize = 250
	for start := 0; start < len(pending); start += chunkSize {
		end := min(start+chunkSize, len(pending))
		chunk := pending[start:end]
		args := make([]any, 0, len(chunk)*18)
		for i := range chunk {
			transaction := &chunk[i]
			accountID := accountIDs[providerAccountKey{transaction.ProviderItemID, transaction.ProviderAccountID}]
			id, err := core.NewLocalID("tx_")
			if err != nil {
				return err
			}
			args = append(args, transactionUpsertArgs(transaction, id, accountID, now)...)
		}
		stmt, err := s.transactionBatchUpsertStmt(ctx, tx, len(chunk))
		if err != nil {
			return err
		}
		if _, err := stmt.ExecContext(ctx, args...); err != nil {
			_ = stmt.Close()
			return err
		}
		if err := stmt.Close(); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *SQLiteStore) cachedTransactionBatchUpsertStmt(ctx context.Context, rows int) (*sql.Stmt, error) {
	s.transactionBatchUpsertMu.Lock()
	defer s.transactionBatchUpsertMu.Unlock()
	if s.transactionBatchUpsertStmts == nil {
		s.transactionBatchUpsertStmts = make(map[int]*sql.Stmt)
	}
	stmt := s.transactionBatchUpsertStmts[rows]
	if stmt == nil {
		var err error
		stmt, err = s.db.PrepareContext(ctx, transactionBatchUpsertSQL(rows))
		if err != nil {
			return nil, err
		}
		s.transactionBatchUpsertStmts[rows] = stmt
	}
	return stmt, nil
}

func batchChunkSizes(count, chunkSize int) []int {
	sizes := []int{}
	for remaining := count; remaining > 0; remaining -= chunkSize {
		sizes = append(sizes, min(chunkSize, remaining))
	}
	return sizes
}

func accountLookupSQL(count int) string {
	clauses := make([]string, count)
	for i := range clauses {
		clauses[i] = `(provider_item_id = ? AND provider_account_id = ?)`
	}
	return `
SELECT provider_item_id, provider_account_id, id
FROM accounts
WHERE ` + strings.Join(clauses, " OR ")
}

func providerTransactionLookupSQL(count int) string {
	clauses := make([]string, count)
	for i := range clauses {
		clauses[i] = `(provider_item_id = ? AND provider_transaction_id = ?)`
	}
	return `
SELECT provider_item_id, provider_transaction_id, account_id, provider_account_id, date, authorized_date,
       amount_minor_units, currency, name, merchant_name, category_name, category_source,
       provider_category, provider_subcategory, pending, removed
FROM transactions
WHERE ` + strings.Join(clauses, " OR ")
}

func (s *SQLiteStore) cachedLookupStmt(ctx context.Context, kind string, rows int, sqlText string) (*sql.Stmt, error) {
	key := kind + "/" + fmt.Sprint(rows)
	s.lookupStmtMu.Lock()
	defer s.lookupStmtMu.Unlock()
	if s.lookupStmts == nil {
		s.lookupStmts = make(map[string]*sql.Stmt)
	}
	stmt := s.lookupStmts[key]
	if stmt == nil {
		var err error
		stmt, err = s.db.PrepareContext(ctx, sqlText)
		if err != nil {
			return nil, err
		}
		s.lookupStmts[key] = stmt
	}
	return stmt, nil
}

func (s *SQLiteStore) lookupStmt(ctx context.Context, tx *sql.Tx, kind string, rows int, sqlText string) (*sql.Stmt, error) {
	key := kind + "/" + fmt.Sprint(rows)
	s.lookupStmtMu.Lock()
	stmt := s.lookupStmts[key]
	s.lookupStmtMu.Unlock()
	if stmt != nil {
		return tx.StmtContext(ctx, stmt), nil
	}
	return tx.PrepareContext(ctx, sqlText)
}

func (s *SQLiteStore) transactionBatchUpsertStmt(ctx context.Context, tx *sql.Tx, rows int) (*sql.Stmt, error) {
	s.transactionBatchUpsertMu.Lock()
	stmt := s.transactionBatchUpsertStmts[rows]
	s.transactionBatchUpsertMu.Unlock()
	if stmt != nil {
		return tx.StmtContext(ctx, stmt), nil
	}
	return tx.PrepareContext(ctx, transactionBatchUpsertSQL(rows))
}

func transactionBatchUpsertSQL(rows int) string {
	values := make([]string, rows)
	for i := range values {
		values[i] = transactionUpsertValuesSQL
	}
	return transactionUpsertColumnsSQL + strings.Join(values, ", ") + transactionUpsertConflictSQL
}

type providerTransactionKey struct {
	providerItemID        string
	providerTransactionID string
}

func dedupeProviderTransactions(transactions []core.ProviderTransaction) []core.ProviderTransaction {
	positions := make(map[providerTransactionKey]int, len(transactions))
	deduped := make([]core.ProviderTransaction, 0, len(transactions))
	for i := range transactions {
		transaction := &transactions[i]
		key := providerTransactionKey{transaction.ProviderItemID, transaction.ProviderTransactionID}
		if position, ok := positions[key]; ok {
			deduped[position] = *transaction
			continue
		}
		positions[key] = len(deduped)
		deduped = append(deduped, *transaction)
	}
	return deduped
}

func (s *SQLiteStore) existingAccountIDsForProviderAccounts(ctx context.Context, exec *sql.Tx, keys []providerAccountKey) (map[providerAccountKey]string, error) {
	accountIDs := make(map[providerAccountKey]string, len(keys))
	const chunkSize = 150
	for start := 0; start < len(keys); start += chunkSize {
		end := min(start+chunkSize, len(keys))
		chunk := keys[start:end]
		args := make([]any, 0, len(chunk)*2)
		for _, key := range chunk {
			args = append(args, key.providerItemID, key.providerAccountID)
		}
		stmt, err := s.lookupStmt(ctx, exec, "accounts", len(chunk), accountLookupSQL(len(chunk)))
		if err != nil {
			return nil, err
		}
		rows, err := stmt.QueryContext(ctx, args...)
		if err != nil {
			_ = stmt.Close()
			return nil, err
		}
		for rows.Next() {
			var key providerAccountKey
			var id string
			if err := rows.Scan(&key.providerItemID, &key.providerAccountID, &id); err != nil {
				_ = rows.Close()
				return nil, err
			}
			accountIDs[key] = id
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if err := rows.Close(); err != nil {
			_ = stmt.Close()
			return nil, err
		}
		if err := stmt.Close(); err != nil {
			return nil, err
		}
	}
	for _, key := range keys {
		if _, ok := accountIDs[key]; !ok {
			return nil, fmt.Errorf("provider account %q for provider item %q must be synced before dependent records", key.providerAccountID, key.providerItemID)
		}
	}
	return accountIDs, nil
}

type existingProviderTransactionRow struct {
	accountID           string
	providerAccountID   sql.NullString
	date                string
	authorizedDate      sql.NullString
	amountMinorUnits    int64
	currency            string
	name                string
	merchantName        sql.NullString
	categoryName        sql.NullString
	categorySource      string
	providerCategory    sql.NullString
	providerSubcategory sql.NullString
	pending             int
	removed             int
}

func (row *existingProviderTransactionRow) unchanged(transaction *core.ProviderTransaction, accountID string) bool {
	categorySource := "none"
	var categoryName sql.NullString
	if transaction.ProviderCategory != nil && *transaction.ProviderCategory != "" {
		categorySource = "provider"
		categoryName = sql.NullString{String: *transaction.ProviderCategory, Valid: true}
	}
	return row.accountID == accountID &&
		nullStringEquals(row.providerAccountID, sql.NullString{String: transaction.ProviderAccountID, Valid: true}) &&
		row.date == transaction.Date &&
		nullStringEquals(row.authorizedDate, ptrNullableString(transaction.AuthorizedDate)) &&
		row.amountMinorUnits == transaction.AmountMinorUnits &&
		row.currency == transaction.Currency &&
		row.name == transaction.Name &&
		nullStringEquals(row.merchantName, nullString(&transaction.MerchantName)) &&
		nullStringEquals(row.categoryName, categoryName) &&
		row.categorySource == categorySource &&
		nullStringEquals(row.providerCategory, ptrNullableString(transaction.ProviderCategory)) &&
		nullStringEquals(row.providerSubcategory, ptrNullableString(transaction.ProviderSubcategory)) &&
		row.pending == boolInt(transaction.Pending) &&
		row.removed == 0
}

func nullStringEquals(a, b sql.NullString) bool {
	return a.Valid == b.Valid && (!a.Valid || a.String == b.String)
}

func (s *SQLiteStore) existingProviderTransactionRows(ctx context.Context, exec *sql.Tx, transactions []core.ProviderTransaction) (map[providerTransactionKey]existingProviderTransactionRow, error) {
	keys := make([]providerTransactionKey, 0, len(transactions))
	seen := make(map[providerTransactionKey]struct{}, len(transactions))
	for i := range transactions {
		key := providerTransactionKey{transactions[i].ProviderItemID, transactions[i].ProviderTransactionID}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		keys = append(keys, key)
	}
	existing := make(map[providerTransactionKey]existingProviderTransactionRow, len(keys))
	const chunkSize = 250
	for start := 0; start < len(keys); start += chunkSize {
		end := min(start+chunkSize, len(keys))
		chunk := keys[start:end]
		args := make([]any, 0, len(chunk)*2)
		for _, key := range chunk {
			args = append(args, key.providerItemID, key.providerTransactionID)
		}
		stmt, err := s.lookupStmt(ctx, exec, "provider-transactions", len(chunk), providerTransactionLookupSQL(len(chunk)))
		if err != nil {
			return nil, err
		}
		rows, err := stmt.QueryContext(ctx, args...)
		if err != nil {
			_ = stmt.Close()
			return nil, err
		}
		for rows.Next() {
			var key providerTransactionKey
			var row existingProviderTransactionRow
			if err := rows.Scan(&key.providerItemID, &key.providerTransactionID, &row.accountID, &row.providerAccountID, &row.date, &row.authorizedDate,
				&row.amountMinorUnits, &row.currency, &row.name, &row.merchantName, &row.categoryName, &row.categorySource,
				&row.providerCategory, &row.providerSubcategory, &row.pending, &row.removed); err != nil {
				_ = rows.Close()
				return nil, err
			}
			existing[key] = row
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if err := rows.Close(); err != nil {
			_ = stmt.Close()
			return nil, err
		}
		if err := stmt.Close(); err != nil {
			return nil, err
		}
	}
	return existing, nil
}

type providerAccountKey struct {
	providerItemID    string
	providerAccountID string
}

func transactionUpsertArgs(transaction *core.ProviderTransaction, id, accountID, now string) []any {
	categorySource := "none"
	var categoryName sql.NullString
	if transaction.ProviderCategory != nil && *transaction.ProviderCategory != "" {
		categorySource = "provider"
		categoryName = sql.NullString{String: *transaction.ProviderCategory, Valid: true}
	}
	return []any{
		id, accountID, transaction.ProviderItemID, transaction.ProviderTransactionID, transaction.ProviderAccountID,
		transaction.Date, ptrNullableString(transaction.AuthorizedDate), transaction.AmountMinorUnits, transaction.Currency,
		transaction.Name, transaction.MerchantName, categoryName, categorySource, ptrNullableString(transaction.ProviderCategory),
		ptrNullableString(transaction.ProviderSubcategory), boolInt(transaction.Pending), now, now,
	}
}

func (s *SQLiteStore) UpsertRecurring(ctx context.Context, recurring *core.ProviderRecurring) error {
	now := time.Now().UTC().Format(time.RFC3339)
	id, err := core.NewLocalID("rec_")
	if err != nil {
		return err
	}
	accountID, err := s.existingAccountIDForProviderAccount(ctx, recurring.ProviderItemID, recurring.ProviderAccountID)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
INSERT INTO recurring (
  id, provider_item_id, provider_recurring_id, account_id, provider_account_id,
  source_kind, merchant_name, average_amount_minor_units, currency, frequency,
  next_date, status, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, 'provider', ?, ?, ?, ?, ?, 'active', ?, ?)
ON CONFLICT(provider_item_id, provider_recurring_id) DO UPDATE SET
  account_id = excluded.account_id,
  provider_account_id = excluded.provider_account_id,
  merchant_name = excluded.merchant_name,
  average_amount_minor_units = excluded.average_amount_minor_units,
  currency = excluded.currency,
  frequency = excluded.frequency,
  next_date = excluded.next_date,
  status = excluded.status,
  updated_at = excluded.updated_at`,
		id, recurring.ProviderItemID, recurring.ProviderRecurringID, accountID, recurring.ProviderAccountID,
		recurring.MerchantName, recurring.AverageAmountMinorUnits, recurring.Currency, recurring.Frequency,
		ptrNullableString(recurring.NextDate), now, now)
	return err
}

func (s *SQLiteStore) MarkTransactionRemoved(ctx context.Context, providerItemID, providerTransactionID string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.ExecContext(ctx, `
UPDATE transactions
SET removed = 1, removed_at = ?, updated_at = ?
WHERE provider_item_id = ? AND provider_transaction_id = ?`,
		now, now, providerItemID, providerTransactionID)
	return err
}

func (s *SQLiteStore) RecordSyncRun(ctx context.Context, run *core.SyncRun) error {
	id, err := core.NewLocalID("sync_")
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
INSERT INTO sync_runs (
  id, provider, provider_item_id, started_at, finished_at, status,
  accounts_seen, transactions_added, transactions_modified, transactions_removed, recurring_seen,
  error_code, error_message
)
VALUES (?, NULLIF(?, ''), ?, ?, NULLIF(?, ''), ?, ?, ?, ?, ?, ?, NULLIF(?, ''), NULLIF(?, ''))`,
		id, run.Provider, run.ProviderItemID, run.StartedAt, run.FinishedAt, run.Status,
		run.AccountsSeen, run.TransactionsAdded, run.TransactionsModified, run.TransactionsRemoved, run.RecurringStreamsSeen,
		run.ErrorCode, run.ErrorMessage)
	return err
}

// SyncRunSummary holds the latest sync run per provider item for doctor diagnostics.
type SyncRunSummary struct {
	ProviderItemID string
	Provider       string
	StartedAt      string
	FinishedAt     string
	Status         string
	ErrorCode      string
	ErrorMessage   string
}

// MarkStuckSyncRunsInterrupted marks sync runs with no finished_at as "interrupted".
// Returns the number of runs updated.
func (s *SQLiteStore) MarkStuckSyncRunsInterrupted(ctx context.Context) (int, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	result, err := s.db.ExecContext(ctx, `
UPDATE sync_runs
SET status = 'interrupted', finished_at = ?
WHERE finished_at IS NULL`, now)
	if err != nil {
		return 0, err
	}
	n, _ := result.RowsAffected()
	return int(n), nil
}

// LatestSyncRuns returns the most recent sync run for each provider item.
func (s *SQLiteStore) LatestSyncRuns(ctx context.Context) ([]SyncRunSummary, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT sr.provider_item_id, COALESCE(sr.provider, ''), sr.started_at, COALESCE(sr.finished_at, ''),
       sr.status, COALESCE(sr.error_code, ''), COALESCE(sr.error_message, '')
FROM sync_runs sr
INNER JOIN (
  SELECT provider_item_id, MAX(started_at) AS max_started
  FROM sync_runs
  GROUP BY provider_item_id
) latest ON sr.provider_item_id = latest.provider_item_id AND sr.started_at = latest.max_started
ORDER BY sr.provider_item_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var runs []SyncRunSummary
	for rows.Next() {
		var r SyncRunSummary
		if err := rows.Scan(&r.ProviderItemID, &r.Provider, &r.StartedAt, &r.FinishedAt, &r.Status, &r.ErrorCode, &r.ErrorMessage); err != nil {
			return nil, err
		}
		runs = append(runs, r)
	}
	return runs, rows.Err()
}

func (s *SQLiteStore) existingAccountIDForProviderAccount(ctx context.Context, providerItemID, providerAccountID string) (string, error) {
	return existingAccountIDForProviderAccount(ctx, s.db, providerItemID, providerAccountID)
}

func existingAccountIDForProviderAccount(ctx context.Context, exec sqlExecer, providerItemID, providerAccountID string) (string, error) {
	id, err := queryAccountIDForProviderAccount(ctx, exec, providerItemID, providerAccountID)
	if err == sql.ErrNoRows {
		return "", fmt.Errorf("provider account %q for provider item %q must be synced before dependent records", providerAccountID, providerItemID)
	}
	return id, err
}

func queryAccountIDForProviderAccount(ctx context.Context, exec sqlExecer, providerItemID, providerAccountID string) (string, error) {
	var id string
	err := exec.QueryRowContext(ctx, `
SELECT id
FROM accounts
WHERE provider_item_id = ? AND provider_account_id = ?`, providerItemID, providerAccountID).Scan(&id)
	return id, err
}

func (s *SQLiteStore) UpsertSecurity(ctx context.Context, security *core.InvestmentSecurity) error {
	now := time.Now().UTC().Format(time.RFC3339)
	id, err := core.NewLocalID("sec_")
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
INSERT INTO securities (
  id, security_id, isin, cusip, sedol, name, ticker_symbol, type,
  close_price, close_price_as_of, currency, created_at, updated_at
) VALUES (?, ?, NULLIF(?, ''), NULLIF(?, ''), NULLIF(?, ''), ?, NULLIF(?, ''), NULLIF(?, ''), ?, NULLIF(?, ''), ?, ?, ?)
ON CONFLICT(security_id) DO UPDATE SET
  isin = excluded.isin,
  cusip = excluded.cusip,
  sedol = excluded.sedol,
  name = excluded.name,
  ticker_symbol = excluded.ticker_symbol,
  type = excluded.type,
  close_price = excluded.close_price,
  close_price_as_of = excluded.close_price_as_of,
  currency = excluded.currency,
  updated_at = excluded.updated_at`,
		id, security.SecurityID, ptrNullableString(security.ISIN), ptrNullableString(security.CUSIP), ptrNullableString(security.SEDOL),
		security.Name, ptrNullableString(security.TickerSymbol), ptrNullableString(&security.Type), security.ClosePrice,
		ptrNullableString(security.ClosePriceAsOf), security.Currency, now, now)
	return err
}

func (s *SQLiteStore) UpsertHolding(ctx context.Context, providerItemID string, holding *core.InvestmentHolding) error {
	now := time.Now().UTC().Format(time.RFC3339)
	id, err := core.NewLocalID("hld_")
	if err != nil {
		return err
	}
	accountID, err := s.existingAccountIDForProviderAccount(ctx, providerItemID, holding.AccountID)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
INSERT INTO holdings (
  id, provider_item_id, account_id, provider_account_id, security_id,
  quantity, institution_price, institution_value, cost_basis, currency, created_at, updated_at
) VALUES (?, ?, ?, ?, NULLIF(?, ''), ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(provider_item_id, provider_account_id, security_id) DO UPDATE SET
  account_id = excluded.account_id,
  security_id = excluded.security_id,
  quantity = excluded.quantity,
  institution_price = excluded.institution_price,
  institution_value = excluded.institution_value,
  cost_basis = excluded.cost_basis,
  currency = excluded.currency,
  updated_at = excluded.updated_at`,
		id, providerItemID, accountID, holding.AccountID, holding.SecurityID,
		holding.Quantity, holding.InstitutionPrice, holding.InstitutionValue, holding.CostBasis, holding.Currency, now, now)
	return err
}

func (s *SQLiteStore) ClearHoldings(ctx context.Context, providerItemID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM holdings WHERE provider_item_id = ?`, providerItemID)
	return err
}

func (s *SQLiteStore) UpsertLiability(ctx context.Context, providerItemID string, liability *core.Liability) error {
	now := time.Now().UTC().Format(time.RFC3339)
	id, err := core.NewLocalID("lia_")
	if err != nil {
		return err
	}
	accountID, err := s.existingAccountIDForProviderAccount(ctx, providerItemID, liability.AccountID)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
INSERT INTO liabilities (
  id, provider_item_id, account_id, provider_account_id, type,
  current_balance, original_balance, currency, name,
  last_payment_date, last_payment_amount, next_payment_due_date, apr, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, NULLIF(?, ''), ?, NULLIF(?, ''), ?, ?, ?)
ON CONFLICT(provider_item_id, provider_account_id, type, name) DO UPDATE SET
  account_id = excluded.account_id,
  current_balance = excluded.current_balance,
  original_balance = excluded.original_balance,
  currency = excluded.currency,
  name = excluded.name,
  last_payment_date = excluded.last_payment_date,
  last_payment_amount = excluded.last_payment_amount,
  next_payment_due_date = excluded.next_payment_due_date,
  apr = excluded.apr,
  updated_at = excluded.updated_at`,
		id, providerItemID, accountID, liability.AccountID, liability.Type,
		liability.CurrentBalance, liability.OriginalBalance, liability.Currency, liability.Name,
		ptrNullableString(liability.LastPaymentDate), liability.LastPaymentAmount,
		ptrNullableString(liability.NextPaymentDueDate), liability.APR, now, now)
	return err
}

func (s *SQLiteStore) ClearLiabilities(ctx context.Context, providerItemID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM liabilities WHERE provider_item_id = ?`, providerItemID)
	return err
}
