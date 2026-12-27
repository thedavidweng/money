package store

import (
	"context"
	"database/sql"
	"errors"
	"sync"

	"github.com/ncruces/go-sqlite3"
)

type stmtCacheKey struct {
	kind string
	rows int
}

type stmtChunkKey struct {
	count int
	size  int
}

type stmtCache struct {
	mu           sync.RWMutex
	stmts        map[stmtCacheKey]*sql.Stmt
	sqlTexts     map[stmtCacheKey]string
	placeholders map[int]string
	chunkSizes   map[stmtChunkKey][]int
	nativeStmts  map[stmtCacheKey]*sqlite3.Stmt
}

func newStmtCache() *stmtCache {
	return &stmtCache{
		stmts:        make(map[stmtCacheKey]*sql.Stmt),
		sqlTexts:     make(map[stmtCacheKey]string),
		placeholders: make(map[int]string),
		chunkSizes:   make(map[stmtChunkKey][]int),
		nativeStmts:  make(map[stmtCacheKey]*sqlite3.Stmt),
	}
}

func (c *stmtCache) close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	errs := make([]error, 0, len(c.stmts)+len(c.nativeStmts))
	for key, stmt := range c.stmts {
		if err := stmt.Close(); err != nil {
			errs = append(errs, err)
		}
		delete(c.stmts, key)
	}
	for key, stmt := range c.nativeStmts {
		if err := stmt.Close(); err != nil {
			errs = append(errs, err)
		}
		delete(c.nativeStmts, key)
	}
	clear(c.sqlTexts)
	return errors.Join(errs...)
}

func (c *stmtCache) prepareNative(conn *sqlite3.Conn, kind string, rows int, build func(int) string) (*sqlite3.Stmt, error) {
	key := stmtCacheKey{kind: kind, rows: rows}
	c.mu.RLock()
	stmt := c.nativeStmts[key]
	c.mu.RUnlock()
	if stmt != nil {
		return stmt, nil
	}
	text := c.sqlText(kind, rows, build)
	prepared, _, err := conn.Prepare(text)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	if stmt = c.nativeStmts[key]; stmt != nil {
		c.mu.Unlock()
		_ = prepared.Close()
		return stmt, nil
	}
	c.nativeStmts[key] = prepared
	c.mu.Unlock()
	return prepared, nil
}

func (c *stmtCache) sqlText(kind string, rows int, build func(int) string) string {
	key := stmtCacheKey{kind: kind, rows: rows}
	c.mu.RLock()
	text := c.sqlTexts[key]
	c.mu.RUnlock()
	if text != "" {
		return text
	}
	text = build(rows)
	c.mu.Lock()
	if cached := c.sqlTexts[key]; cached != "" {
		c.mu.Unlock()
		return cached
	}
	c.sqlTexts[key] = text
	c.mu.Unlock()
	return text
}

func (c *stmtCache) prepare(ctx context.Context, db *sql.DB, kind string, rows int, build func(int) string) (*sql.Stmt, error) {
	key := stmtCacheKey{kind: kind, rows: rows}
	c.mu.RLock()
	stmt := c.stmts[key]
	text := c.sqlTexts[key]
	c.mu.RUnlock()
	if stmt != nil {
		return stmt, nil
	}
	if text == "" {
		text = build(rows)
	}
	prepared, err := db.PrepareContext(ctx, text)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	if stmt = c.stmts[key]; stmt != nil {
		c.mu.Unlock()
		_ = prepared.Close()
		return stmt, nil
	}
	c.sqlTexts[key] = text
	c.stmts[key] = prepared
	c.mu.Unlock()
	return prepared, nil
}

func (c *stmtCache) prepareTx(ctx context.Context, tx *sql.Tx, kind string, rows int, build func(int) string) (*sql.Stmt, error) {
	key := stmtCacheKey{kind: kind, rows: rows}
	c.mu.RLock()
	cached := c.stmts[key]
	text := c.sqlTexts[key]
	c.mu.RUnlock()
	if text == "" {
		text = build(rows)
		c.mu.Lock()
		if cachedText := c.sqlTexts[key]; cachedText != "" {
			text = cachedText
		} else {
			c.sqlTexts[key] = text
		}
		c.mu.Unlock()
	}
	if cached != nil {
		return tx.StmtContext(ctx, cached), nil
	}
	return tx.PrepareContext(ctx, text)
}

func placeholderCSV(count int) string {
	if count <= 0 {
		return ""
	}
	buf := make([]byte, 0, count*2-1)
	for i := 0; i < count; i++ {
		if i != 0 {
			buf = append(buf, ',')
		}
		buf = append(buf, '?')
	}
	return string(buf)
}

func (c *stmtCache) placeholderList(count int) string {
	if count <= 0 {
		return ""
	}
	c.mu.RLock()
	if text, ok := c.placeholders[count]; ok {
		c.mu.RUnlock()
		return text
	}
	c.mu.RUnlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	if text, ok := c.placeholders[count]; ok {
		return text
	}
	text := placeholderCSV(count)
	c.placeholders[count] = text
	return text
}

func (c *stmtCache) chunkSizeList(count, chunkSize int) []int {
	key := stmtChunkKey{count: count, size: chunkSize}
	c.mu.RLock()
	if sizes, ok := c.chunkSizes[key]; ok {
		c.mu.RUnlock()
		return sizes
	}
	c.mu.RUnlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	if sizes, ok := c.chunkSizes[key]; ok {
		return sizes
	}
	sizes := make([]int, 0, (count+chunkSize-1)/chunkSize)
	for remaining := count; remaining > 0; remaining -= chunkSize {
		sizes = append(sizes, min(chunkSize, remaining))
	}
	c.chunkSizes[key] = sizes
	return sizes
}

func (s *SQLiteStore) cachedStmt(ctx context.Context, kind string, rows int, build func(int) string) (*sql.Stmt, error) {
	return s.stmts.prepare(ctx, s.db, kind, rows, build)
}

func (s *SQLiteStore) nativeStmt(conn *sqlite3.Conn, kind string, rows int, build func(int) string) (*sqlite3.Stmt, error) {
	return s.stmts.prepareNative(conn, kind, rows, build)
}

func (s *SQLiteStore) txStmt(ctx context.Context, tx *sql.Tx, kind string, rows int, build func(int) string) (*sql.Stmt, error) {
	return s.stmts.prepareTx(ctx, tx, kind, rows, build)
}
