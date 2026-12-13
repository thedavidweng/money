package store

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"

	_ "github.com/ncruces/go-sqlite3/driver"
	_ "github.com/ncruces/go-sqlite3/vfs/adiantum"

	"github.com/thedavidweng/money/internal/core"
)

//go:embed migrations/0001_initial.sql
var initialMigration string

//go:embed migrations/0002_investments_liabilities.sql
var investmentsLiabilitiesMigration string

//go:embed migrations/0003_budgets.sql
var budgetsMigration string

//go:embed migrations/0004_rules.sql
var rulesMigration string

//go:embed migrations/0005_performance_indexes.sql
var performanceIndexesMigration string

type SQLiteStore struct {
	db *sql.DB
}

func OpenEncrypted(ctx context.Context, path string, key []byte) (*SQLiteStore, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("database encryption key must be 32 bytes")
	}
	if path == "" {
		return nil, fmt.Errorf("database path is required")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	dsn := "file:" + filepath.ToSlash(path) + "?vfs=adiantum&hexkey=" + hex.EncodeToString(key) + "&_pragma=temp_store(memory)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=busy_timeout(5000)&_pragma=cache_size(-16000)"
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	store := &SQLiteStore{db: db}
	if err := store.runMigrations(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

func OpenDemo(ctx context.Context) (*SQLiteStore, error) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)

	store := &SQLiteStore{db: db}
	if err := store.runMigrations(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := store.SeedDemo(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

func (s *SQLiteStore) Close() error {
	return s.db.Close()
}

func (s *SQLiteStore) runMigrations(ctx context.Context) error {
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'institutions'`).Scan(&count); err != nil {
		return fmt.Errorf("check migration state: %w", err)
	}
	if count == 0 {
		if _, err := s.db.ExecContext(ctx, initialMigration); err != nil {
			return fmt.Errorf("run initial migration: %w", err)
		}
	}
	if err := s.migrateProviderItemAlias(ctx); err != nil {
		return err
	}
	for _, migration := range []struct {
		table string
		sql   string
	}{
		{"securities", investmentsLiabilitiesMigration},
		{"budgets", budgetsMigration},
		{"rules", rulesMigration},
		{"", performanceIndexesMigration},
	} {
		if err := s.ensureTableMigration(ctx, migration.table, migration.sql); err != nil {
			return err
		}
	}
	return nil
}

func (s *SQLiteStore) ensureTableMigration(ctx context.Context, table, migrationSQL string) error {
	if table != "" {
		var count int
		if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&count); err != nil {
			return fmt.Errorf("check %s migration state: %w", table, err)
		}
		if count != 0 {
			return nil
		}
	}
	if _, err := s.db.ExecContext(ctx, migrationSQL); err != nil {
		return fmt.Errorf("run migration for %s: %w", table, err)
	}
	return nil
}

func (s *SQLiteStore) migrateProviderItemAlias(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `PRAGMA table_info(provider_items)`)
	if err != nil {
		return fmt.Errorf("check provider_items columns: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull, pk int
		var dfltValue sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dfltValue, &pk); err != nil {
			return err
		}
		if name == "alias" {
			return nil
		}
	}
	if _, err := s.db.ExecContext(ctx, `ALTER TABLE provider_items ADD COLUMN alias TEXT`); err != nil {
		return fmt.Errorf("add provider_items alias column: %w", err)
	}
	return nil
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

func displayName(account *core.Account) string {
	if account.Alias != "" {
		return account.Alias
	}
	if account.Name != "" {
		return account.Name
	}
	return account.OfficialName
}

func nullString(s *string) sql.NullString {
	if s == nil || *s == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: *s, Valid: true}
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
