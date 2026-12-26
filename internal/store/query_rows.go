package store

import (
	"database/sql"
	"encoding/json"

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

func scanTransactionRow(row rowScanner) (core.Transaction, error) {
	var tx core.Transaction
	var authorizedDate, datetimeValue, authorizedDatetime sql.NullString
	var categoryID, categoryName, providerCategory, providerSubcategory sql.NullString
	var note, recurringID sql.NullString
	var provider, providerItemID, providerExternalItemID, institutionID, providerAccountID, providerTransactionID sql.NullString
	var importSourceID, importBatchID sql.NullString
	if err := row.Scan(
		&tx.ID, &tx.AccountID, &tx.Date, &authorizedDate, &datetimeValue, &authorizedDatetime,
		&tx.AmountMinorUnits, &tx.Currency, &tx.Name, &tx.MerchantName,
		&categoryID, &categoryName, &tx.CategorySource, &providerCategory, &providerSubcategory,
		&tx.Pending, &tx.Removed, &tx.NeedsReview, &note, &recurringID, &tx.LastChangedAt,
		&tx.Source.Kind, &provider, &providerItemID, &providerExternalItemID,
		&institutionID, &providerAccountID, &providerTransactionID,
		&importSourceID, &importBatchID, &tx.AccountName,
	); err != nil {
		return core.Transaction{}, err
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
	return tx, nil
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

func (interner *argInterner) nullStringValue(value string) any {
	if value == "" {
		return nil
	}
	return interner.stringArg(value)
}

func (interner *argInterner) nullStringPtrValue(value *string) any {
	if value == nil || *value == "" {
		return nil
	}
	return interner.stringArg(*value)
}

func (interner *argInterner) stringPtrValue(value *string) any {
	if value == nil {
		return nil
	}
	return interner.stringArg(*value)
}
