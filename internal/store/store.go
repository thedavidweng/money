// Package store defines the persistence interface and provides an encrypted
// SQLite implementation for accounts, transactions, budgets, rules, and
// provider-linked data.
package store

type Store interface {
	AccountStore
	TransactionReadStore
	ImportStore
	CatalogStore
	RecurringReadStore
	InvestmentReadStore
	SummaryStore
	ProviderItemStore
	BudgetStore
	RuleStore
	SyncWriteStore
}

type TransactionListQuery struct {
	AccountID   string
	CategoryID  string
	Merchant    string
	TagID       string
	DateFrom    string
	DateTo      string
	NeedsReview *bool
	Pending     *bool
	Recurring   *bool
	RemovedMode RemovedMode
	Limit       int
	Offset      int
}

type RemovedMode string

const (
	RemovedExclude RemovedMode = "exclude"
	RemovedInclude RemovedMode = "include"
	RemovedOnly    RemovedMode = "only"
)
