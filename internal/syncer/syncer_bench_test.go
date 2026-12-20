package syncer

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/thedavidweng/money/internal/providers"
	"github.com/thedavidweng/money/internal/store"
)

func BenchmarkSyncEightLinkedItems(b *testing.B) {
	ctx := context.Background()
	db, err := store.OpenEncrypted(ctx, b.TempDir()+"/money.db", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		b.Fatalf("open store: %v", err)
	}
	defer func() { _ = db.Close() }()
	for i := 0; i < 8; i++ {
		id := fmt.Sprintf("pi_bench_%d", i)
		if err := db.StoreLinkedProviderItem(ctx, &store.LinkedProviderItem{
			Institution: store.LinkedInstitution{ID: "inst_bench", Name: "Bench Bank", Provider: "plaid", ProviderInstitutionID: "ins_bench"},
			Item: store.LinkedItem{
				ID:                     id,
				Provider:               "plaid",
				InstitutionID:          "inst_bench",
				ProviderExternalItemID: "item_bench_" + id,
				EncryptedAccessToken:   []byte("token"),
				Status:                 "active",
				Products:               []string{"transactions"},
			},
		}); err != nil {
			b.Fatalf("store linked item: %v", err)
		}
	}
	provider := &latencySyncProvider{latency: 30 * time.Millisecond}
	registry := fakeRegistry{provider: provider}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Sync(ctx, db, registry, Options{Provider: "plaid"}); err != nil {
			b.Fatalf("sync: %v", err)
		}
	}
}

type latencySyncProvider struct {
	latency time.Duration
}

func (p *latencySyncProvider) Name() string { return "plaid" }

func (p *latencySyncProvider) ValidateConfig(ctx context.Context) []providers.ConfigDiagnostic {
	return nil
}

func (p *latencySyncProvider) SearchInstitutions(ctx context.Context, query string) ([]providers.Institution, error) {
	return nil, nil
}

func (p *latencySyncProvider) CreateLinkSession(ctx context.Context, request *providers.LinkRequest) (providers.LinkSession, error) {
	return providers.LinkSession{}, nil
}

func (p *latencySyncProvider) ExchangeLinkToken(ctx context.Context, session *providers.LinkSession, callback *providers.LinkCallback) (providers.LinkedItem, error) {
	return providers.LinkedItem{}, nil
}

func (p *latencySyncProvider) Sync(ctx context.Context, item *providers.ProviderItem, sink providers.SyncSink) (providers.SyncResult, error) {
	select {
	case <-ctx.Done():
		return providers.SyncResult{}, ctx.Err()
	case <-time.After(p.latency):
	}
	return providers.SyncResult{Provider: "plaid", ProviderItemID: item.ID, AccountsSeen: 1}, nil
}
