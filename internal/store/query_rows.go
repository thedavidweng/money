package store

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/ncruces/go-sqlite3"
	sqlitedriver "github.com/ncruces/go-sqlite3/driver"
	"github.com/thedavidweng/money/internal/core"
)

type rowScanner interface {
	Scan(dest ...any) error
}

func scanAccountRow(row rowScanner) (core.Account, error) {
	var account core.Account
	var availableBalance, availableCredit sql.NullInt64
	var provider, providerItemID, providerExternalItemID, providerAccountID sql.NullString
	var importSourceID, importBatchID sql.NullString
	if err := row.Scan(
		&account.ID, &account.Name, &account.OfficialName, &account.Alias, &account.Mask,
		&account.InstitutionID, &account.Type, &account.Subtype,
		&account.CurrentBalanceMinorUnits, &availableBalance, &availableCredit,
		&account.Currency, &account.Source.Kind, &provider, &providerItemID,
		&providerExternalItemID, &providerAccountID,
		&importSourceID, &importBatchID, &account.Hidden, &account.UpdatedAt,
	); err != nil {
		return core.Account{}, err
	}
	account.DisplayName = displayName(&account)
	account.CurrentBalance = core.FormatMinorUnits(account.CurrentBalanceMinorUnits, account.Currency)
	account.AvailableBalanceMinorUnits, account.AvailableBalance = nullableMoney(availableBalance, account.Currency)
	account.AvailableCreditMinorUnits, account.AvailableCredit = nullableMoney(availableCredit, account.Currency)
	account.Source = source(account.Source.Kind, provider, providerItemID, providerExternalItemID, nullableString(account.InstitutionID), providerAccountID, sql.NullString{}, importSourceID, importBatchID)
	return account, nil
}

func (s *SQLiteStore) withRawSQLiteConn(ctx context.Context, fn func(*sqlite3.Conn) error) error {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	rawErr := conn.Raw(func(driverConn any) error {
		rawDriverConn, ok := driverConn.(sqlitedriver.Conn)
		if !ok {
			return errRawSQLiteScanUnsupported
		}
		rawConn := rawDriverConn.Raw()
		oldInterrupt := rawConn.SetInterrupt(ctx)
		defer rawConn.SetInterrupt(oldInterrupt)
		return fn(rawConn)
	})
	connErr := conn.Close()
	if rawErr != nil {
		return rawErr
	}
	return connErr
}

type nativeBinder struct {
	stmt  *sqlite3.Stmt
	param int
	err   error
}

func (binder *nativeBinder) text(value string) {
	if binder.err != nil {
		return
	}
	binder.err = binder.stmt.BindText(binder.param, value)
	binder.param++
}

func (binder *nativeBinder) int64(value int64) {
	if binder.err != nil {
		return
	}
	binder.err = binder.stmt.BindInt64(binder.param, value)
	binder.param++
}

func (binder *nativeBinder) null() {
	if binder.err != nil {
		return
	}
	binder.err = binder.stmt.BindNull(binder.param)
	binder.param++
}

func (binder *nativeBinder) optionalText(value string) {
	if value == "" {
		binder.null()
		return
	}
	binder.text(value)
}

func (binder *nativeBinder) optionalStringPtr(value *string) {
	if value == nil || *value == "" {
		binder.null()
		return
	}
	binder.text(*value)
}

func nativeText(stmt *sqlite3.Stmt, col int, interned map[string]string) string {
	return internRawString(interned, stmt.ColumnRawText(col))
}

func nativeTextPtr(stmt *sqlite3.Stmt, col int, interned map[string]string) *string {
	if stmt.ColumnType(col) == sqlite3.NULL {
		return nil
	}
	value := nativeText(stmt, col, interned)
	if value == "" {
		return nil
	}
	return &value
}

func scanNativeTransactionRow(stmt *sqlite3.Stmt, interned map[string]string) core.Transaction {
	var tx core.Transaction
	tx.ID = nativeText(stmt, 0, interned)
	tx.AccountID = nativeText(stmt, 1, interned)
	tx.Date = nativeText(stmt, 2, interned)
	tx.AuthorizedDate = nativeTextPtr(stmt, 3, interned)
	tx.Datetime = nativeTextPtr(stmt, 4, interned)
	tx.AuthorizedDatetime = nativeTextPtr(stmt, 5, interned)
	tx.AmountMinorUnits = stmt.ColumnInt64(6)
	tx.Currency = nativeText(stmt, 7, interned)
	tx.Name = nativeText(stmt, 8, interned)
	tx.MerchantName = nativeText(stmt, 9, interned)
	tx.CategoryID = nativeTextPtr(stmt, 10, interned)
	tx.CategoryName = nativeTextPtr(stmt, 11, interned)
	tx.CategorySource = nativeText(stmt, 12, interned)
	tx.ProviderCategory = nativeTextPtr(stmt, 13, interned)
	tx.ProviderSubcategory = nativeTextPtr(stmt, 14, interned)
	tx.Pending = stmt.ColumnInt64(15) != 0
	tx.Removed = stmt.ColumnInt64(16) != 0
	tx.NeedsReview = stmt.ColumnInt64(17) != 0
	tx.Note = nativeTextPtr(stmt, 18, interned)
	tx.RecurringTransactionID = nativeTextPtr(stmt, 19, interned)
	tx.LastChangedAt = nativeText(stmt, 20, interned)
	tx.Amount = core.FormatMinorUnits(tx.AmountMinorUnits, tx.Currency)
	tx.Source = core.Source{
		Kind:                   nativeText(stmt, 21, interned),
		Provider:               nativeTextPtr(stmt, 22, interned),
		ProviderItemID:         nativeTextPtr(stmt, 23, interned),
		ProviderExternalItemID: nativeTextPtr(stmt, 24, interned),
		InstitutionID:          nativeTextPtr(stmt, 25, interned),
		ProviderAccountID:      nativeTextPtr(stmt, 26, interned),
		ProviderTransactionID:  nativeTextPtr(stmt, 27, interned),
		ImportSourceID:         nativeTextPtr(stmt, 28, interned),
		ImportBatchID:          nativeTextPtr(stmt, 29, interned),
	}
	tx.AccountName = nativeText(stmt, 30, interned)
	return tx
}

func scanLinkedItemRow(row rowScanner) (LinkedItem, error) {
	var item LinkedItem
	var externalUserID, cursor sql.NullString
	var productsJSON string
	if err := row.Scan(
		&item.ID, &item.Provider, &item.InstitutionID, &item.ProviderExternalItemID, &item.Alias,
		&item.EncryptedAccessToken, &externalUserID, &item.Status, &productsJSON, &cursor,
	); err != nil {
		return LinkedItem{}, err
	}
	item.ExternalUserID = externalUserID.String
	item.TransactionCursor = cursor.String
	if err := json.Unmarshal([]byte(productsJSON), &item.Products); err != nil {
		return LinkedItem{}, err
	}
	return item, nil
}

func scanBudgetCategoryRow(row rowScanner) (core.BudgetCategory, error) {
	var bc core.BudgetCategory
	var categoryID sql.NullString
	if err := row.Scan(&bc.ID, &bc.BudgetID, &categoryID, &bc.Name, &bc.LimitMinorUnits, &bc.Currency, &bc.CreatedAt, &bc.UpdatedAt); err != nil {
		return core.BudgetCategory{}, err
	}
	bc.CategoryID = stringPtr(categoryID)
	bc.Limit = core.FormatMinorUnits(bc.LimitMinorUnits, bc.Currency)
	return bc, nil
}

func scanRecurringRow(row rowScanner) (core.Recurring, error) {
	var item core.Recurring
	var nextDate sql.NullString
	var provider, providerItemID, providerExternalItemID, institutionID, providerAccountID sql.NullString
	var kind string
	if err := row.Scan(&item.ID, &item.AccountID, &item.MerchantName, &item.AverageAmountMinorUnits, &item.Currency, &item.Frequency, &nextDate, &kind, &provider, &providerItemID, &providerExternalItemID, &institutionID, &providerAccountID, &item.UpdatedAt); err != nil {
		return core.Recurring{}, err
	}
	item.AverageAmount = core.FormatMinorUnits(item.AverageAmountMinorUnits, item.Currency)
	item.NextDate = stringPtr(nextDate)
	item.Source = source(kind, provider, providerItemID, providerExternalItemID, institutionID, providerAccountID, sql.NullString{}, sql.NullString{}, sql.NullString{})
	return item, nil
}

func scanSecurityRow(row rowScanner) (core.InvestmentSecurity, error) {
	var sec core.InvestmentSecurity
	var isin, cusip, sedol, ticker, typ, closePriceAsOf sql.NullString
	if err := row.Scan(&sec.ID, &sec.SecurityID, &isin, &cusip, &sedol, &sec.Name, &ticker, &typ, &sec.ClosePrice, &closePriceAsOf, &sec.Currency, &sec.UpdatedAt); err != nil {
		return core.InvestmentSecurity{}, err
	}
	sec.ISIN = stringPtr(isin)
	sec.CUSIP = stringPtr(cusip)
	sec.SEDOL = stringPtr(sedol)
	if ticker.Valid && ticker.String != "" {
		sec.TickerSymbol = &ticker.String
	}
	if typ.Valid && typ.String != "" {
		sec.Type = typ.String
	}
	sec.ClosePriceAsOf = stringPtr(closePriceAsOf)
	return sec, nil
}

func scanLiabilityRow(row rowScanner) (core.Liability, error) {
	var liability core.Liability
	var originalBalance, lastPaymentAmount, apr sql.NullFloat64
	var lastPaymentDate, nextPaymentDueDate sql.NullString
	if err := row.Scan(&liability.ID, &liability.AccountID, &liability.Type, &liability.CurrentBalance, &originalBalance, &liability.Currency, &liability.Name,
		&lastPaymentDate, &lastPaymentAmount, &nextPaymentDueDate, &apr, &liability.UpdatedAt); err != nil {
		return core.Liability{}, err
	}
	if originalBalance.Valid {
		liability.OriginalBalance = &originalBalance.Float64
	}
	if lastPaymentAmount.Valid {
		liability.LastPaymentAmount = &lastPaymentAmount.Float64
	}
	if apr.Valid {
		liability.APR = &apr.Float64
	}
	liability.LastPaymentDate = stringPtr(lastPaymentDate)
	liability.NextPaymentDueDate = stringPtr(nextPaymentDueDate)
	return liability, nil
}

func nullableMoney(value sql.NullInt64, currency string) (amount *int64, formatted *string) {
	if !value.Valid {
		return nil, nil
	}
	formattedValue := core.FormatMinorUnits(value.Int64, currency)
	return &value.Int64, &formattedValue
}

func source(kind string, provider, providerItemID, providerExternalItemID, institutionID, providerAccountID, providerTransactionID, importSourceID, importBatchID sql.NullString) core.Source {
	return core.Source{
		Kind:                   kind,
		Provider:               stringPtr(provider),
		ProviderItemID:         stringPtr(providerItemID),
		ProviderExternalItemID: stringPtr(providerExternalItemID),
		InstitutionID:          stringPtr(institutionID),
		ProviderAccountID:      stringPtr(providerAccountID),
		ProviderTransactionID:  stringPtr(providerTransactionID),
		ImportSourceID:         stringPtr(importSourceID),
		ImportBatchID:          stringPtr(importBatchID),
	}
}

func nullableString(value string) sql.NullString {
	return sql.NullString{String: value, Valid: value != ""}
}

func stringPtr(value sql.NullString) *string {
	if !value.Valid || value.String == "" {
		return nil
	}
	return &value.String
}

func nullString(s *string) sql.NullString {
	if s == nil || *s == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: *s, Valid: true}
}

func ptrNullableString(value *string) sql.NullString {
	if value == nil {
		return sql.NullString{}
	}
	return sql.NullString{String: *value, Valid: true}
}

func nullStringValue(value sql.NullString) any {
	if !value.Valid {
		return nil
	}
	return value.String
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

type argInterner struct {
	strings map[string]any
	ints    map[int64]any
}

func newArgInterner(size int) *argInterner {
	return &argInterner{
		strings: make(map[string]any, size),
		ints:    make(map[int64]any, size),
	}
}

func (interner *argInterner) stringArg(value string) any {
	if interner == nil {
		return value
	}
	if arg, ok := interner.strings[value]; ok {
		return arg
	}
	arg := any(value)
	interner.strings[value] = arg
	return arg
}

func (interner *argInterner) int64Arg(value int64) any {
	if interner == nil {
		return value
	}
	if arg, ok := interner.ints[value]; ok {
		return arg
	}
	arg := any(value)
	interner.ints[value] = arg
	return arg
}

func (interner *argInterner) intArg(value int) any {
	return interner.int64Arg(int64(value))
}

func (interner *argInterner) stringPtrValue(value *string) any {
	if value == nil {
		return nil
	}
	return interner.stringArg(*value)
}
