package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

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

//go:embed migrations/0006_round2_indexes.sql
var round2IndexesMigration string

type SQLiteStore struct {
	db                          *sql.DB
	transactionBatchUpsertMu    sync.Mutex
	transactionBatchUpsertStmts map[int]*sql.Stmt
	lookupStmtMu                sync.Mutex
	lookupStmts                 map[string]*sql.Stmt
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
	s.transactionBatchUpsertMu.Lock()
	for rows, stmt := range s.transactionBatchUpsertStmts {
		_ = stmt.Close()
		delete(s.transactionBatchUpsertStmts, rows)
	}
	s.transactionBatchUpsertMu.Unlock()
	s.lookupStmtMu.Lock()
	for key, stmt := range s.lookupStmts {
		_ = stmt.Close()
		delete(s.lookupStmts, key)
	}
	s.lookupStmtMu.Unlock()
	return s.db.Close()
}

type schemaMigration struct {
	version          int
	name             string
	sql              string
	legacyObjectTyp  string
	legacyObjectName string
}

var storeMigrations = []schemaMigration{
	{1, "initial", initialMigration, "table", "institutions"},
	{2, "investments_liabilities", investmentsLiabilitiesMigration, "table", "securities"},
	{3, "budgets", budgetsMigration, "table", "budgets"},
	{4, "rules", rulesMigration, "table", "rules"},
	{5, "performance_indexes", performanceIndexesMigration, "index", "idx_transactions_cashflow"},
	{6, "round2_indexes", round2IndexesMigration, "", ""},
}

func (s *SQLiteStore) runMigrations(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS schema_migrations (
  version INTEGER PRIMARY KEY,
  name TEXT NOT NULL,
  checksum TEXT NOT NULL,
  applied_at TEXT NOT NULL
)`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}
	for _, migration := range storeMigrations {
		if err := s.applyMigration(ctx, migration); err != nil {
			return err
		}
	}
	if err := s.migrateProviderItemAlias(ctx); err != nil {
		return err
	}
	return nil
}

func (s *SQLiteStore) applyMigration(ctx context.Context, migration schemaMigration) error {
	checksum := migrationChecksum(migration.sql)
	var recordedChecksum string
	err := s.db.QueryRowContext(ctx, `SELECT checksum FROM schema_migrations WHERE version = ?`, migration.version).Scan(&recordedChecksum)
	if err != nil && err != sql.ErrNoRows {
		return fmt.Errorf("check migration %04d: %w", migration.version, err)
	}
	if err == nil {
		if recordedChecksum != checksum {
			return fmt.Errorf("migration %04d_%s checksum mismatch", migration.version, migration.name)
		}
		return nil
	}
	legacyApplied, err := s.legacyMigrationApplied(ctx, migration)
	if err != nil {
		return err
	}
	if legacyApplied {
		return s.recordMigration(ctx, s.db, migration, checksum)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, migration.sql); err != nil {
		return fmt.Errorf("run migration %04d_%s: %w", migration.version, migration.name, err)
	}
	if err := s.recordMigration(ctx, tx, migration, checksum); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *SQLiteStore) legacyMigrationApplied(ctx context.Context, migration schemaMigration) (bool, error) {
	if migration.legacyObjectName == "" {
		return false, nil
	}
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type = ? AND name = ?`, migration.legacyObjectTyp, migration.legacyObjectName).Scan(&count); err != nil {
		return false, fmt.Errorf("check legacy migration %04d state: %w", migration.version, err)
	}
	return count != 0, nil
}

func (s *SQLiteStore) recordMigration(ctx context.Context, exec sqlExecer, migration schemaMigration, checksum string) error {
	_, err := exec.ExecContext(ctx, `INSERT INTO schema_migrations (version, name, checksum, applied_at) VALUES (?, ?, ?, ?)`,
		migration.version, migration.name, checksum, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return fmt.Errorf("record migration %04d_%s: %w", migration.version, migration.name, err)
	}
	return nil
}

func migrationChecksum(sqlText string) string {
	sum := sha256.Sum256([]byte(strings.ReplaceAll(sqlText, "\r\n", "\n")))
	return hex.EncodeToString(sum[:])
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

func displayName(account *core.Account) string {
	if account.Alias != "" {
		return account.Alias
	}
	if account.Name != "" {
		return account.Name
	}
	return account.OfficialName
}
