package importsource

import (
	"context"
	"fmt"
	"io"
	"slices"

	"github.com/thedavidweng/money/internal/core"
)

// ImportSource transforms an external file into canonical local records.
type ImportSource interface {
	Name() string
	Import(ctx context.Context, store ImportStore, batchID string, r io.Reader) (Result, error)
}

// ImportStore is the minimal store surface needed by import sources.
type ImportStore interface {
	UpsertImportedAccount(ctx context.Context, account *core.Account) error
	// UpsertImportedTransaction inserts or skips a transaction. Returns (inserted, possibleDuplicateIDs, error).
	UpsertImportedTransaction(ctx context.Context, tx *core.Transaction, sourceRowHash string) (bool, []string, error)
}

// Result reports what an import source produced.
type Result struct {
	AccountsImported     int      `json:"accounts_imported"`
	TransactionsImported int      `json:"transactions_imported"`
	DuplicatesSkipped    int      `json:"duplicates_skipped"`
	PossibleDuplicates   []string `json:"possible_duplicates,omitempty"`
}

// Registry holds registered import sources by name.
type Registry struct {
	sources map[string]ImportSource
}

func NewRegistry() *Registry {
	return &Registry{sources: map[string]ImportSource{}}
}

func (r *Registry) Register(source ImportSource) {
	r.sources[source.Name()] = source
}

func (r *Registry) Get(name string) (ImportSource, bool) {
	s, ok := r.sources[name]
	return s, ok
}

func (r *Registry) Names() []string {
	names := make([]string, 0, len(r.sources))
	for name := range r.sources {
		names = append(names, name)
	}
	return names
}

// DefaultRegistry returns a registry with built-in import sources.
func DefaultRegistry() *Registry {
	r := NewRegistry()
	r.Register(&MonarchImporter{})
	r.Register(&CSVImporter{})
	return r
}

const (
	initialImportRecordsCapacity  = 1024
	initialImportAccountsCapacity = 16
)

type stringInterner struct {
	values map[string]string
}

func newStringInterner() stringInterner {
	return stringInterner{values: make(map[string]string, 64)}
}

func (interner stringInterner) intern(value string) string {
	if value == "" {
		return value
	}
	if interned, ok := interner.values[value]; ok {
		return interned
	}
	interner.values[value] = value
	return value
}

func growImportRow[T any](rows []T) (grown []T, dst *T) {
	if len(rows) == cap(rows) {
		rows = slices.Grow(rows, cap(rows))
	}
	idx := len(rows)
	rows = rows[:idx+1]
	return rows, &rows[idx]
}

type importRows[T any] struct {
	chunks []*[initialImportRecordsCapacity]T
	length int
}

func (rows *importRows[T]) rowCount() int {
	return rows.length
}

func (rows *importRows[T]) reset() {
	rows.length = 0
}

func (rows *importRows[T]) at(index int) *T {
	return &rows.chunks[index/initialImportRecordsCapacity][index%initialImportRecordsCapacity]
}

func (rows *importRows[T]) grow() *T {
	chunkIndex := rows.length / initialImportRecordsCapacity
	if chunkIndex == len(rows.chunks) {
		rows.chunks = append(rows.chunks, new([initialImportRecordsCapacity]T))
	}
	index := rows.length
	rows.length++
	return &rows.chunks[chunkIndex][index%initialImportRecordsCapacity]
}

func importProvenance(sourceName, batchID string) core.Source {
	return core.Source{Kind: "import", ImportSourceID: &sourceName, ImportBatchID: &batchID}
}

// ImportError is a stable error type for import failures.
type ImportError struct {
	Code    string
	Message string
}

func (e ImportError) Error() string {
	return fmt.Sprintf("import error %s: %s", e.Code, e.Message)
}
