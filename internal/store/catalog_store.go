package store

import (
	"context"
	"database/sql"

	"github.com/thedavidweng/money/internal/core"
)

func (s *SQLiteStore) ListCategories(ctx context.Context) ([]core.Category, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, group_name, hidden, updated_at FROM categories ORDER BY hidden ASC, group_name ASC, name ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	categories := []core.Category{}
	for rows.Next() {
		var category core.Category
		var groupName sql.NullString
		if err := rows.Scan(&category.ID, &category.Name, &groupName, &category.Hidden, &category.UpdatedAt); err != nil {
			return nil, err
		}
		category.GroupName = stringPtr(groupName)
		categories = append(categories, category)
	}
	return categories, rows.Err()
}

func (s *SQLiteStore) ListTags(ctx context.Context) ([]core.Tag, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, updated_at FROM tags ORDER BY name ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	tags := []core.Tag{}
	for rows.Next() {
		var tag core.Tag
		if err := rows.Scan(&tag.ID, &tag.Name, &tag.UpdatedAt); err != nil {
			return nil, err
		}
		tags = append(tags, tag)
	}
	return tags, rows.Err()
}

func (s *SQLiteStore) CashflowSummary(ctx context.Context, from, to, period, currency string) ([]core.CashflowPeriod, error) {
	groupFormat := "%Y-%m"
	if period == "yearly" {
		groupFormat = "%Y"
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT
  strftime(?, date) AS period,
  COALESCE(SUM(CASE WHEN amount_minor_units > 0 THEN amount_minor_units ELSE 0 END), 0) AS income,
  COALESCE(SUM(CASE WHEN amount_minor_units < 0 THEN amount_minor_units ELSE 0 END), 0) AS expenses
FROM transactions
WHERE date >= ? AND date <= ? AND removed = 0 AND pending = 0 AND currency = ?
GROUP BY period
ORDER BY period ASC`, groupFormat, from, to, currency)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var periods []core.CashflowPeriod
	for rows.Next() {
		var p core.CashflowPeriod
		if err := rows.Scan(&p.Period, &p.IncomeMinor, &p.ExpensesMinor); err != nil {
			return nil, err
		}
		p.Currency = currency
		p.Income = core.FormatMinorUnits(p.IncomeMinor, currency)
		p.Expenses = core.FormatMinorUnits(p.ExpensesMinor, currency)
		p.NetMinor = p.IncomeMinor + p.ExpensesMinor
		p.Net = core.FormatMinorUnits(p.NetMinor, currency)
		periods = append(periods, p)
	}
	return periods, rows.Err()
}

func (s *SQLiteStore) NetWorth(ctx context.Context) (core.NetWorth, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT
  currency,
  SUM(current_balance_minor_units) AS total,
  COUNT(*) AS count
FROM accounts
WHERE hidden = 0
GROUP BY currency`)
	if err != nil {
		return core.NetWorth{}, err
	}
	defer func() { _ = rows.Close() }()
	var nw core.NetWorth
	for rows.Next() {
		var currency string
		var total int64
		var count int
		if err := rows.Scan(&currency, &total, &count); err != nil {
			return core.NetWorth{}, err
		}
		if nw.Currency == "" || currency == "USD" {
			nw.Currency = currency
			nw.TotalMinor = total
			nw.Total = core.FormatMinorUnits(total, currency)
			nw.AssetCount = count
		}
	}
	return nw, rows.Err()
}

func (s *SQLiteStore) ListRecurring(ctx context.Context) ([]core.Recurring, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT r.id, r.account_id, r.merchant_name, r.average_amount_minor_units, r.currency, r.frequency, r.next_date,
       r.source_kind, COALESCE(pi.provider, ''), r.provider_item_id, COALESCE(pi.provider_external_item_id, ''),
       COALESCE(pi.institution_id, ''), r.provider_account_id, r.updated_at
FROM recurring r
LEFT JOIN provider_items pi ON pi.id = r.provider_item_id
ORDER BY r.next_date ASC, r.merchant_name ASC, r.id ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	recurringItems := []core.Recurring{}
	for rows.Next() {
		var item core.Recurring
		var nextDate sql.NullString
		var provider, providerItemID, providerExternalItemID, institutionID, providerAccountID sql.NullString
		var kind string
		if err := rows.Scan(&item.ID, &item.AccountID, &item.MerchantName, &item.AverageAmountMinorUnits, &item.Currency, &item.Frequency, &nextDate, &kind, &provider, &providerItemID, &providerExternalItemID, &institutionID, &providerAccountID, &item.UpdatedAt); err != nil {
			return nil, err
		}
		item.AverageAmount = core.FormatMinorUnits(item.AverageAmountMinorUnits, item.Currency)
		item.NextDate = stringPtr(nextDate)
		item.Source = source(kind, provider, providerItemID, providerExternalItemID, institutionID, providerAccountID, sql.NullString{}, sql.NullString{}, sql.NullString{})
		recurringItems = append(recurringItems, item)
	}
	return recurringItems, rows.Err()
}

func (s *SQLiteStore) ListHoldings(ctx context.Context) ([]core.InvestmentHolding, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT h.id, h.account_id, h.security_id, h.quantity, h.institution_price, h.institution_value, h.cost_basis, h.currency, h.updated_at
FROM holdings h
ORDER BY h.institution_value DESC, h.id ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	items := []core.InvestmentHolding{}
	for rows.Next() {
		var h core.InvestmentHolding
		var costBasis sql.NullFloat64
		if err := rows.Scan(&h.ID, &h.AccountID, &h.SecurityID, &h.Quantity, &h.InstitutionPrice, &h.InstitutionValue, &costBasis, &h.Currency, &h.UpdatedAt); err != nil {
			return nil, err
		}
		if costBasis.Valid {
			h.CostBasis = &costBasis.Float64
		}
		items = append(items, h)
	}
	return items, rows.Err()
}

func (s *SQLiteStore) ListSecurities(ctx context.Context) ([]core.InvestmentSecurity, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, security_id, isin, cusip, sedol, name, ticker_symbol, type, close_price, close_price_as_of, currency, updated_at
FROM securities
ORDER BY name ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	items := []core.InvestmentSecurity{}
	for rows.Next() {
		var sec core.InvestmentSecurity
		var isin, cusip, sedol, ticker, typ, closePriceAsOf sql.NullString
		if err := rows.Scan(&sec.ID, &sec.SecurityID, &isin, &cusip, &sedol, &sec.Name, &ticker, &typ, &sec.ClosePrice, &closePriceAsOf, &sec.Currency, &sec.UpdatedAt); err != nil {
			return nil, err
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
		items = append(items, sec)
	}
	return items, rows.Err()
}

func (s *SQLiteStore) ListLiabilities(ctx context.Context) ([]core.Liability, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, account_id, type, current_balance, original_balance, currency, name,
       last_payment_date, last_payment_amount, next_payment_due_date, apr, updated_at
FROM liabilities
ORDER BY current_balance DESC, name ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	items := []core.Liability{}
	for rows.Next() {
		var l core.Liability
		var originalBalance, lastPaymentAmount, apr sql.NullFloat64
		var lastPaymentDate, nextPaymentDueDate sql.NullString
		if err := rows.Scan(&l.ID, &l.AccountID, &l.Type, &l.CurrentBalance, &originalBalance, &l.Currency, &l.Name,
			&lastPaymentDate, &lastPaymentAmount, &nextPaymentDueDate, &apr, &l.UpdatedAt); err != nil {
			return nil, err
		}
		if originalBalance.Valid {
			l.OriginalBalance = &originalBalance.Float64
		}
		if lastPaymentAmount.Valid {
			l.LastPaymentAmount = &lastPaymentAmount.Float64
		}
		if apr.Valid {
			l.APR = &apr.Float64
		}
		l.LastPaymentDate = stringPtr(lastPaymentDate)
		l.NextPaymentDueDate = stringPtr(nextPaymentDueDate)
		items = append(items, l)
	}
	return items, rows.Err()
}
