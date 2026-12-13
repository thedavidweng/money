package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/thedavidweng/money/internal/core"
)

func (s *SQLiteStore) ListAccounts(ctx context.Context) ([]core.Account, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT
  a.id, a.name, COALESCE(a.official_name, ''), COALESCE(a.alias, ''), COALESCE(a.mask, ''),
  COALESCE(a.institution_id, ''), a.type, COALESCE(a.subtype, ''),
  a.current_balance_minor_units, a.available_balance_minor_units, a.available_credit_minor_units,
  a.currency, a.source_kind, COALESCE(pi.provider, ''), a.provider_item_id,
  COALESCE(pi.provider_external_item_id, ''), a.provider_account_id,
  a.import_source_id, a.import_batch_id, a.hidden, a.updated_at
FROM accounts a
LEFT JOIN provider_items pi ON pi.id = a.provider_item_id
ORDER BY a.hidden ASC, a.type ASC, a.name ASC, a.id ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	accounts := []core.Account{}
	for rows.Next() {
		var account core.Account
		var availableBalance, availableCredit sql.NullInt64
		var provider, providerItemID, providerExternalItemID, providerAccountID sql.NullString
		var importSourceID, importBatchID sql.NullString
		if err := rows.Scan(
			&account.ID, &account.Name, &account.OfficialName, &account.Alias, &account.Mask,
			&account.InstitutionID, &account.Type, &account.Subtype,
			&account.CurrentBalanceMinorUnits, &availableBalance, &availableCredit,
			&account.Currency, &account.Source.Kind, &provider, &providerItemID,
			&providerExternalItemID, &providerAccountID,
			&importSourceID, &importBatchID, &account.Hidden, &account.UpdatedAt,
		); err != nil {
			return nil, err
		}
		account.DisplayName = displayName(&account)
		account.CurrentBalance = core.FormatMinorUnits(account.CurrentBalanceMinorUnits, account.Currency)
		account.AvailableBalanceMinorUnits, account.AvailableBalance = nullableMoney(availableBalance, account.Currency)
		account.AvailableCreditMinorUnits, account.AvailableCredit = nullableMoney(availableCredit, account.Currency)
		account.Source = source(account.Source.Kind, provider, providerItemID, providerExternalItemID, nullableString(account.InstitutionID), providerAccountID, sql.NullString{}, importSourceID, importBatchID)
		accounts = append(accounts, account)
	}
	return accounts, rows.Err()
}

func (s *SQLiteStore) CreateManualAccount(ctx context.Context, in *core.Account) (core.Account, error) {
	account := *in
	now := time.Now().UTC().Format(time.RFC3339)
	if account.ID == "" {
		id, err := core.NewLocalID("acc_")
		if err != nil {
			return core.Account{}, err
		}
		account.ID = id
	}
	if account.Source.Kind == "" {
		account.Source.Kind = "manual"
	}
	if account.UpdatedAt == "" {
		account.UpdatedAt = now
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO accounts (
  id, source_kind, name, official_name, alias, type, subtype,
  current_balance_minor_units, currency, created_at, updated_at
) VALUES (?, ?, ?, NULLIF(?, ''), NULLIF(?, ''), ?, NULLIF(?, ''), ?, ?, ?, ?)`,
		account.ID, account.Source.Kind, account.Name, account.OfficialName, account.Alias, account.Type, account.Subtype,
		account.CurrentBalanceMinorUnits, account.Currency, now, account.UpdatedAt)
	if err != nil {
		return core.Account{}, err
	}
	account.DisplayName = displayName(&account)
	account.CurrentBalance = core.FormatMinorUnits(account.CurrentBalanceMinorUnits, account.Currency)
	account.Source = source("manual", sql.NullString{}, sql.NullString{}, sql.NullString{}, sql.NullString{}, sql.NullString{}, sql.NullString{}, sql.NullString{}, sql.NullString{})
	return account, nil
}

func (s *SQLiteStore) UpsertImportedAccount(ctx context.Context, in *core.Account) error {
	account := *in
	now := time.Now().UTC().Format(time.RFC3339)
	if account.UpdatedAt == "" {
		account.UpdatedAt = now
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO accounts (
  id, source_kind, import_source_id, import_batch_id, name, official_name, alias,
  type, subtype, current_balance_minor_units, currency, hidden, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, NULLIF(?, ''), NULLIF(?, ''), ?, NULLIF(?, ''), ?, ?, 0, ?, ?)`,
		account.ID, account.Source.Kind,
		nullString(account.Source.ImportSourceID), nullString(account.Source.ImportBatchID),
		account.Name, account.OfficialName, account.Alias,
		account.Type, account.Subtype,
		account.CurrentBalanceMinorUnits, account.Currency,
		now, account.UpdatedAt)
	return err
}
