package providers

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func BenchmarkSnapTradeEightAccountSync(b *testing.B) {
	ctx := context.Background()
	accounts := make([]SnapTradeAccount, 0, 8)
	for i := 0; i < 8; i++ {
		accounts = append(accounts, SnapTradeAccount{
			ID:          fmt.Sprintf("acct_%d", i),
			Kind:        "investment",
			DisplayName: fmt.Sprintf("Account %d", i),
			Currency:    "USD",
		})
	}
	client := &latencySnapTradeAPI{latency: 30 * time.Millisecond, accounts: accounts}
	provider := snapTradeProvider{client: client}
	item := &ProviderItem{ID: "snaptrade:conn_bench", Provider: "snaptrade"}
	sink := &noopSyncSink{}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := provider.Sync(ctx, item, sink); err != nil {
			b.Fatalf("sync: %v", err)
		}
	}
}

type latencySnapTradeAPI struct {
	latency  time.Duration
	accounts []SnapTradeAccount
}

func (c *latencySnapTradeAPI) sleep(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(c.latency):
		return nil
	}
}

func (c *latencySnapTradeAPI) ListAuthorizations(ctx context.Context) ([]SnapTradeAuthorization, error) {
	return nil, c.sleep(ctx)
}

func (c *latencySnapTradeAPI) CreateLoginURL(ctx context.Context, req SnapTradeLoginRequest) (string, error) {
	return "", c.sleep(ctx)
}

func (c *latencySnapTradeAPI) ListAccounts(ctx context.Context) ([]SnapTradeAccount, error) {
	return c.accounts, nil
}

func (c *latencySnapTradeAPI) ListTransactions(ctx context.Context, accountID, startDate, endDate string) ([]SnapTradeTransaction, error) {
	if err := c.sleep(ctx); err != nil {
		return nil, err
	}
	return []SnapTradeTransaction{{ID: accountID + "_tx", Type: "BUY", Date: "2026-06-01", Amount: -100, Currency: "USD"}}, nil
}

func (c *latencySnapTradeAPI) ListPositions(ctx context.Context, accountID string) ([]SnapTradePosition, error) {
	if err := c.sleep(ctx); err != nil {
		return nil, err
	}
	return []SnapTradePosition{{SecurityID: "sec_vti", Symbol: "VTI", Name: "VTI", Units: 1, Price: 100, Currency: "USD"}}, nil
}

type noopSyncSink struct{}

func (s *noopSyncSink) UpsertInstitution(ctx context.Context, institution Institution) error {
	return nil
}

func (s *noopSyncSink) UpsertProviderItem(ctx context.Context, item *ProviderItem) error { return nil }

func (s *noopSyncSink) UpsertAccount(ctx context.Context, account *FinancialAccount) error {
	return nil
}

func (s *noopSyncSink) UpsertTransaction(ctx context.Context, transaction *Transaction) error {
	return nil
}

func (s *noopSyncSink) UpsertTransactions(ctx context.Context, transactions []Transaction) error {
	return nil
}

func (s *noopSyncSink) UpsertRecurring(ctx context.Context, recurring *Recurring) error { return nil }

func (s *noopSyncSink) MarkTransactionRemoved(ctx context.Context, providerItemID, providerTransactionID string) error {
	return nil
}

func (s *noopSyncSink) RecordSyncRun(ctx context.Context, run *SyncRun) error { return nil }

func (s *noopSyncSink) UpsertSecurity(ctx context.Context, security *InvestmentSecurity) error {
	return nil
}

func (s *noopSyncSink) UpsertHolding(ctx context.Context, providerItemID string, holding *InvestmentHolding) error {
	return nil
}

func (s *noopSyncSink) ClearHoldings(ctx context.Context, providerItemID string) error { return nil }

func (s *noopSyncSink) UpsertLiability(ctx context.Context, providerItemID string, liability *Liability) error {
	return nil
}

func (s *noopSyncSink) ClearLiabilities(ctx context.Context, providerItemID string) error { return nil }
