package syncer

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/thedavidweng/money/internal/providers"
	"github.com/thedavidweng/money/internal/store"
)

func TestSyncReturnsWarningWhenNoProviderItems(t *testing.T) {
	ctx := context.Background()
	db, err := store.OpenEncrypted(ctx, t.TempDir()+"/money.db", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = db.Close() }()

	result, err := Sync(ctx, db, fakeRegistry{}, Options{})
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if len(result.Items) != 0 || len(result.Warnings) != 1 || result.Warnings[0].Code != "NO_LINKED_PROVIDER_ITEMS" {
		t.Fatalf("result = %#v", result)
	}
}

func TestSyncDispatchesLinkedItemToProviderAndAdvancesCursor(t *testing.T) {
	ctx := context.Background()
	db, err := store.OpenEncrypted(ctx, t.TempDir()+"/money.db", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = db.Close() }()
	if err := db.StoreLinkedProviderItem(ctx, &store.LinkedProviderItem{
		Institution: store.LinkedInstitution{ID: "inst_sync", Name: "Sync Bank", Provider: "plaid", ProviderInstitutionID: "ins_sync"},
		Item: store.LinkedItem{
			ID:                     "pi_sync",
			Provider:               "plaid",
			InstitutionID:          "inst_sync",
			ProviderExternalItemID: "item_sync",
			EncryptedAccessToken:   []byte("token"),
			Status:                 "active",
			Products:               []string{"transactions"},
		},
	}); err != nil {
		t.Fatalf("store linked item: %v", err)
	}
	provider := &fakeSyncProvider{result: providers.SyncResult{
		Provider:              "plaid",
		ProviderItemID:        "pi_sync",
		AccountsSeen:          1,
		TransactionsAdded:     1,
		NextTransactionCursor: "cursor-next",
	}}

	result, err := Sync(ctx, db, fakeRegistry{provider: provider}, Options{Provider: "plaid"})
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if provider.item.ID != "pi_sync" || string(provider.item.EncryptedAccessToken) != "token" {
		t.Fatalf("provider item = %#v", provider.item)
	}
	if len(result.Items) != 1 || result.Items[0].NextTransactionCursor != "cursor-next" {
		t.Fatalf("result = %#v", result)
	}
	item, err := db.GetProviderItem(ctx, "pi_sync")
	if err != nil {
		t.Fatalf("get provider item: %v", err)
	}
	if item.TransactionCursor != "cursor-next" {
		t.Fatalf("cursor = %q", item.TransactionCursor)
	}
}

func TestSyncPartialFailurePreservesPerItemResults(t *testing.T) {
	ctx := context.Background()
	db, err := store.OpenEncrypted(ctx, t.TempDir()+"/money.db", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = db.Close() }()
	for _, item := range []store.LinkedItem{
		{ID: "pi_ok", Provider: "plaid", InstitutionID: "inst_1", ProviderExternalItemID: "item_ok", EncryptedAccessToken: []byte("token"), Status: "active"},
		{ID: "pi_bad", Provider: "plaid", InstitutionID: "inst_1", ProviderExternalItemID: "item_bad", EncryptedAccessToken: []byte("token"), Status: "active"},
	} {
		if err := db.StoreLinkedProviderItem(ctx, &store.LinkedProviderItem{
			Institution: store.LinkedInstitution{ID: item.InstitutionID, Name: "Bank", Provider: "plaid", ProviderInstitutionID: "ins_1"},
			Item:        item,
		}); err != nil {
			t.Fatalf("store linked item: %v", err)
		}
	}
	provider := &fakeSyncProvider{
		result: providers.SyncResult{Provider: "plaid", AccountsSeen: 1},
		failByItem: map[string]error{
			"pi_bad": providers.ProviderAPIError{Provider: "plaid", StatusCode: 500, Code: "PLAID_DOWN", Message: "Plaid unavailable"},
		},
	}

	result, err := Sync(ctx, db, fakeRegistry{provider: provider}, Options{Provider: "plaid"})
	if _, ok := errors.AsType[PartialFailure](err); !ok {
		t.Fatalf("error = %#v, want PartialFailure", err)
	}
	if len(result.Items) != 2 {
		t.Fatalf("items = %#v", result.Items)
	}
	byID := map[string]ItemResult{}
	for _, item := range result.Items {
		byID[item.ProviderItemID] = item
	}
	if byID["pi_ok"].Status != "ok" || byID["pi_bad"].Status != "error" || byID["pi_bad"].ErrorCode != "PLAID_DOWN" {
		t.Fatalf("result = %#v", result)
	}
}

func TestSyncPartialFailureCoversPlaidAndBridgeItems(t *testing.T) {
	ctx := context.Background()
	db, err := store.OpenEncrypted(ctx, t.TempDir()+"/money.db", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = db.Close() }()
	for _, linked := range []store.LinkedProviderItem{
		{
			Institution: store.LinkedInstitution{ID: "inst_plaid", Name: "Plaid Bank", Provider: "plaid", ProviderInstitutionID: "ins_plaid"},
			Item:        store.LinkedItem{ID: "pi_plaid", Provider: "plaid", InstitutionID: "inst_plaid", ProviderExternalItemID: "item_plaid", EncryptedAccessToken: []byte("token"), Status: "active"},
		},
		{
			Institution: store.LinkedInstitution{ID: "inst_bridge", Name: "Bridge Bank", Provider: "bridge", ProviderInstitutionID: "bank_bridge"},
			Item:        store.LinkedItem{ID: "pi_bridge", Provider: "bridge", InstitutionID: "inst_bridge", ProviderExternalItemID: "item_bridge", EncryptedAccessToken: []byte("bridge-user"), Status: "active"},
		},
	} {
		if err := db.StoreLinkedProviderItem(ctx, &linked); err != nil {
			t.Fatalf("store linked item: %v", err)
		}
	}

	result, err := Sync(ctx, db, fakeRegistry{providers: map[string]providers.Provider{
		"plaid":  &fakeSyncProvider{name: "plaid", result: providers.SyncResult{Provider: "plaid", AccountsSeen: 1}},
		"bridge": &fakeSyncProvider{name: "bridge", failByItem: map[string]error{"pi_bridge": providers.ProviderAPIError{Provider: "bridge", StatusCode: 401, Code: "UNAUTHORIZED", Message: "Bridge authorization failed"}}},
	}}, Options{})
	if _, ok := errors.AsType[PartialFailure](err); !ok {
		t.Fatalf("error = %#v, want PartialFailure", err)
	}
	byID := map[string]ItemResult{}
	for _, item := range result.Items {
		byID[item.ProviderItemID] = item
	}
	if byID["pi_plaid"].Status != "ok" || byID["pi_bridge"].Status != "error" || byID["pi_bridge"].ErrorCode != "UNAUTHORIZED" {
		t.Fatalf("result = %#v", result)
	}
}

func TestSyncHoldingsUpsertsResponseAccountsBeforeHoldings(t *testing.T) {
	ctx := context.Background()
	db, err := store.OpenEncrypted(ctx, t.TempDir()+"/money.db", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = db.Close() }()
	if err := db.StoreLinkedProviderItem(ctx, &store.LinkedProviderItem{
		Institution: store.LinkedInstitution{ID: "inst_inv", Name: "Brokerage", Provider: "plaid", ProviderInstitutionID: "ins_inv"},
		Item: store.LinkedItem{
			ID:                     "pi_inv",
			Provider:               "plaid",
			InstitutionID:          "inst_inv",
			ProviderExternalItemID: "item_inv",
			EncryptedAccessToken:   []byte("token"),
			Status:                 "active",
			Products:               []string{"investments"},
		},
	}); err != nil {
		t.Fatalf("store linked item: %v", err)
	}
	provider := &fakeSyncProvider{
		result: providers.SyncResult{Provider: "plaid"},
		holdings: providers.InvestmentHoldings{
			Accounts: []providers.FinancialAccount{{
				ProviderItemID: "pi_inv", ProviderAccountID: "acc_inv", Name: "Brokerage", Type: "investment", Currency: "USD",
			}},
			Securities: []providers.InvestmentSecurity{{SecurityID: "sec_vti", Name: "VTI", Currency: "USD"}},
			Holdings:   []providers.InvestmentHolding{{AccountID: "acc_inv", SecurityID: "sec_vti", Quantity: 1, InstitutionPrice: 100, InstitutionValue: 100, Currency: "USD"}},
		},
	}

	result, err := Sync(ctx, db, fakeRegistry{provider: provider}, Options{Provider: "plaid"})
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if len(result.Items) != 1 || result.Items[0].Status != "ok" {
		t.Fatalf("result = %#v", result)
	}
	holdings, err := db.ListHoldings(ctx)
	if err != nil {
		t.Fatalf("list holdings: %v", err)
	}
	if len(holdings) != 1 || holdings[0].SecurityID != "sec_vti" {
		t.Fatalf("holdings = %#v", holdings)
	}
	accounts, err := db.ListAccounts(ctx)
	if err != nil {
		t.Fatalf("list accounts: %v", err)
	}
	if len(accounts) != 1 {
		t.Fatalf("accounts = %#v", accounts)
	}
}

func TestSyncBackfillUsesBatchUpsertWhenAvailable(t *testing.T) {
	ctx := context.Background()
	db, err := store.OpenEncrypted(ctx, t.TempDir()+"/money.db", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = db.Close() }()
	seedBackfillItemAndAccount(t, ctx, db)

	provider := &fakeSyncProvider{
		result: providers.SyncResult{Provider: "plaid"},
		backfill: []providers.Transaction{
			{ProviderItemID: "pi_backfill", ProviderTransactionID: "tx_backfill_1", ProviderAccountID: "acc_backfill", Date: "2026-06-01", AmountMinorUnits: -100, Name: "Backfill one", Currency: "USD"},
			{ProviderItemID: "pi_backfill", ProviderTransactionID: "tx_backfill_2", ProviderAccountID: "acc_backfill", Date: "2026-06-02", AmountMinorUnits: -200, Name: "Backfill two", Currency: "USD"},
		},
	}
	target := &batchTrackingStore{SQLiteStore: db}
	result, err := Sync(ctx, target, fakeRegistry{provider: provider}, Options{Provider: "plaid", StartDate: "2026-06-01", EndDate: "2026-06-30"})
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if target.batchCalls != 1 || target.singleCalls != 0 {
		t.Fatalf("batch calls = %d, single calls = %d; want 1 batch and 0 single", target.batchCalls, target.singleCalls)
	}
	if len(result.Items) != 1 || result.Items[0].TransactionsAdded != 2 {
		t.Fatalf("result = %#v", result)
	}
}

func TestSyncBackfillFallsBackToSingleUpserts(t *testing.T) {
	ctx := context.Background()
	db, err := store.OpenEncrypted(ctx, t.TempDir()+"/money.db", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = db.Close() }()
	seedBackfillItemAndAccount(t, ctx, db)

	provider := &fakeSyncProvider{
		result: providers.SyncResult{Provider: "plaid"},
		backfill: []providers.Transaction{
			{ProviderItemID: "pi_backfill", ProviderTransactionID: "tx_backfill_1", ProviderAccountID: "acc_backfill", Date: "2026-06-01", AmountMinorUnits: -100, Name: "Backfill one", Currency: "USD"},
			{ProviderItemID: "pi_backfill", ProviderTransactionID: "tx_backfill_2", ProviderAccountID: "acc_backfill", Date: "2026-06-02", AmountMinorUnits: -200, Name: "Backfill two", Currency: "USD"},
		},
	}
	target := &singleTrackingStore{Store: db}
	result, err := Sync(ctx, target, fakeRegistry{provider: provider}, Options{Provider: "plaid", StartDate: "2026-06-01", EndDate: "2026-06-30"})
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if target.singleCalls != 2 {
		t.Fatalf("single calls = %d, want 2", target.singleCalls)
	}
	if len(result.Items) != 1 || result.Items[0].TransactionsAdded != 2 {
		t.Fatalf("result = %#v", result)
	}
}

func seedBackfillItemAndAccount(t *testing.T, ctx context.Context, db *store.SQLiteStore) {
	t.Helper()
	if err := db.StoreLinkedProviderItem(ctx, &store.LinkedProviderItem{
		Institution: store.LinkedInstitution{ID: "inst_backfill", Name: "Backfill Bank", Provider: "plaid", ProviderInstitutionID: "ins_backfill"},
		Item: store.LinkedItem{
			ID:                     "pi_backfill",
			Provider:               "plaid",
			InstitutionID:          "inst_backfill",
			ProviderExternalItemID: "item_backfill",
			EncryptedAccessToken:   []byte("token"),
			Status:                 "active",
			Products:               []string{"transactions"},
		},
	}); err != nil {
		t.Fatalf("store linked item: %v", err)
	}
	if err := db.UpsertAccount(ctx, &providers.FinancialAccount{
		ProviderItemID:    "pi_backfill",
		ProviderAccountID: "acc_backfill",
		Name:              "Backfill Checking",
		Type:              "depository",
		Subtype:           "checking",
		Currency:          "USD",
	}); err != nil {
		t.Fatalf("upsert account: %v", err)
	}
}

type batchTrackingStore struct {
	*store.SQLiteStore
	batchCalls  int
	singleCalls int
}

func (s *batchTrackingStore) UpsertTransactions(ctx context.Context, transactions []providers.Transaction) error {
	s.batchCalls++
	return s.SQLiteStore.UpsertTransactions(ctx, transactions)
}

func (s *batchTrackingStore) UpsertTransaction(ctx context.Context, transaction *providers.Transaction) error {
	s.singleCalls++
	return s.SQLiteStore.UpsertTransaction(ctx, transaction)
}

type singleTrackingStore struct {
	store.Store
	singleCalls int
}

func (s *singleTrackingStore) UpsertTransaction(ctx context.Context, transaction *providers.Transaction) error {
	s.singleCalls++
	return s.Store.UpsertTransaction(ctx, transaction)
}

type fakeRegistry struct {
	provider  providers.Provider
	providers map[string]providers.Provider
}

func (r fakeRegistry) Get(name string) (providers.Provider, bool) {
	if r.providers != nil {
		provider, ok := r.providers[name]
		return provider, ok
	}
	if r.provider == nil || r.provider.Name() != name {
		return nil, false
	}
	return r.provider, true
}

type fakeSyncProvider struct {
	mu         sync.Mutex
	name       string
	item       providers.ProviderItem
	result     providers.SyncResult
	failByItem map[string]error
	backfill   []providers.Transaction
	holdings   providers.InvestmentHoldings
}

func (p *fakeSyncProvider) Name() string {
	if p.name == "" {
		return "plaid"
	}
	return p.name
}

func (p *fakeSyncProvider) ValidateConfig(ctx context.Context) []providers.ConfigDiagnostic {
	return nil
}

func (p *fakeSyncProvider) SearchInstitutions(ctx context.Context, query string) ([]providers.Institution, error) {
	return nil, nil
}

func (p *fakeSyncProvider) CreateLinkSession(ctx context.Context, request *providers.LinkRequest) (providers.LinkSession, error) {
	return providers.LinkSession{}, nil
}

func (p *fakeSyncProvider) ExchangeLinkToken(ctx context.Context, session *providers.LinkSession, callback *providers.LinkCallback) (providers.LinkedItem, error) {
	return providers.LinkedItem{}, nil
}

func (p *fakeSyncProvider) Sync(ctx context.Context, item *providers.ProviderItem, sink providers.SyncSink) (providers.SyncResult, error) {
	p.mu.Lock()
	p.item = *item
	p.mu.Unlock()
	if err := p.failByItem[item.ID]; err != nil {
		return providers.SyncResult{}, err
	}
	return p.result, nil
}

func (p *fakeSyncProvider) QueryTransactions(ctx context.Context, item *providers.ProviderItem, startDate, endDate string) ([]providers.Transaction, error) {
	return p.backfill, nil
}

func (p *fakeSyncProvider) QueryHoldings(ctx context.Context, item *providers.ProviderItem) (providers.InvestmentHoldings, error) {
	return p.holdings, nil
}

func TestSyncParallelPreservesInputOrder(t *testing.T) {
	ctx := context.Background()
	db, err := store.OpenEncrypted(ctx, t.TempDir()+"/money.db", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = db.Close() }()
	wantOrder := []string{}
	for i := 0; i < 8; i++ {
		id := "pi_order_" + string(rune('a'+i))
		wantOrder = append(wantOrder, id)
		if err := db.StoreLinkedProviderItem(ctx, &store.LinkedProviderItem{
			Institution: store.LinkedInstitution{ID: "inst_order", Name: "Bank", Provider: "plaid", ProviderInstitutionID: "ins_order"},
			Item:        store.LinkedItem{ID: id, Provider: "plaid", InstitutionID: "inst_order", ProviderExternalItemID: "ext_" + id, EncryptedAccessToken: []byte("token"), Status: "active"},
		}); err != nil {
			t.Fatalf("store linked item: %v", err)
		}
	}
	provider := &reverseLatencyProvider{result: providers.SyncResult{Provider: "plaid", AccountsSeen: 1}}

	result, err := Sync(ctx, db, fakeRegistry{provider: provider}, Options{Provider: "plaid"})
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if len(result.Items) != len(wantOrder) {
		t.Fatalf("items = %#v", result.Items)
	}
	for i, id := range wantOrder {
		if result.Items[i].ProviderItemID != id || result.Items[i].Status != "ok" {
			t.Fatalf("item %d = %#v, want %q", i, result.Items[i], id)
		}
	}
}

type reverseLatencyProvider struct {
	fakeSyncProvider
	result providers.SyncResult
}

func (p *reverseLatencyProvider) Name() string { return "plaid" }

func (p *reverseLatencyProvider) Sync(ctx context.Context, item *providers.ProviderItem, sink providers.SyncSink) (providers.SyncResult, error) {
	last := item.ID[len(item.ID)-1] - 'a'
	time.Sleep(time.Duration(7-last) * 5 * time.Millisecond)
	return p.result, nil
}

func TestSyncParallelBoundsWorkersBeyondEightItems(t *testing.T) {
	ctx := context.Background()
	db, err := store.OpenEncrypted(ctx, t.TempDir()+"/money.db", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = db.Close() }()
	for i := 0; i < 12; i++ {
		id := fmt.Sprintf("pi_parallel_%02d", i)
		if err := db.StoreLinkedProviderItem(ctx, &store.LinkedProviderItem{
			Institution: store.LinkedInstitution{ID: "inst_parallel", Name: "Bank", Provider: "plaid", ProviderInstitutionID: "ins_parallel"},
			Item:        store.LinkedItem{ID: id, Provider: "plaid", InstitutionID: "inst_parallel", ProviderExternalItemID: "ext_" + id, EncryptedAccessToken: []byte("token"), Status: "active"},
		}); err != nil {
			t.Fatalf("store linked item: %v", err)
		}
	}
	provider := &concurrencyTrackingSyncProvider{}

	result, err := Sync(ctx, db, fakeRegistry{provider: provider}, Options{Provider: "plaid"})
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if len(result.Items) != 12 {
		t.Fatalf("items = %#v", result.Items)
	}
	for i := range result.Items {
		want := fmt.Sprintf("pi_parallel_%02d", i)
		if result.Items[i].ProviderItemID != want {
			t.Fatalf("item %d = %q, want %q", i, result.Items[i].ProviderItemID, want)
		}
	}
	if provider.maxActive == 0 || provider.maxActive > maxParallelItems {
		t.Fatalf("max active = %d, want 1..%d", provider.maxActive, maxParallelItems)
	}
}

type concurrencyTrackingSyncProvider struct {
	fakeSyncProvider
	mu        sync.Mutex
	active    int
	maxActive int
}

func (p *concurrencyTrackingSyncProvider) Name() string { return "plaid" }

func (p *concurrencyTrackingSyncProvider) Sync(ctx context.Context, item *providers.ProviderItem, sink providers.SyncSink) (providers.SyncResult, error) {
	p.mu.Lock()
	p.active++
	if p.active > p.maxActive {
		p.maxActive = p.active
	}
	p.mu.Unlock()
	time.Sleep(2 * time.Millisecond)
	p.mu.Lock()
	p.active--
	p.mu.Unlock()
	return providers.SyncResult{Provider: "plaid", ProviderItemID: item.ID}, nil
}

func TestSyncParallelWritesSecuritiesInInputOrder(t *testing.T) {
	ctx := context.Background()
	db, err := store.OpenEncrypted(ctx, t.TempDir()+"/money.db", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = db.Close() }()
	for i := 0; i < 3; i++ {
		id := "pi_sec_" + string(rune('a'+i))
		if err := db.StoreLinkedProviderItem(ctx, &store.LinkedProviderItem{
			Institution: store.LinkedInstitution{ID: "inst_sec", Name: "Brokerage", Provider: "plaid", ProviderInstitutionID: "ins_sec"},
			Item:        store.LinkedItem{ID: id, Provider: "plaid", InstitutionID: "inst_sec", ProviderExternalItemID: "ext_" + id, EncryptedAccessToken: []byte("token"), Status: "active", Products: []string{"investments"}},
		}); err != nil {
			t.Fatalf("store linked item: %v", err)
		}
	}
	provider := &securityOrderProvider{}

	if _, err := Sync(ctx, db, fakeRegistry{provider: provider}, Options{Provider: "plaid"}); err != nil {
		t.Fatalf("sync: %v", err)
	}
	securities, err := db.ListSecurities(ctx)
	if err != nil {
		t.Fatalf("list securities: %v", err)
	}
	if len(securities) != 1 || securities[0].ClosePrice != 3 {
		t.Fatalf("securities = %#v, want final close price from last input item", securities)
	}
}

type securityOrderProvider struct {
	fakeSyncProvider
}

func (p *securityOrderProvider) Name() string { return "plaid" }

func (p *securityOrderProvider) Sync(ctx context.Context, item *providers.ProviderItem, sink providers.SyncSink) (providers.SyncResult, error) {
	index := int(item.ID[len(item.ID)-1] - 'a')
	time.Sleep(time.Duration(3-index) * 3 * time.Millisecond)
	return providers.SyncResult{Provider: "plaid", ProviderItemID: item.ID}, nil
}

func (p *securityOrderProvider) QueryHoldings(ctx context.Context, item *providers.ProviderItem) (providers.InvestmentHoldings, error) {
	index := int(item.ID[len(item.ID)-1] - 'a')
	return providers.InvestmentHoldings{Securities: []providers.InvestmentSecurity{{
		SecurityID: "sec_shared",
		Name:       "Shared Security",
		ClosePrice: float64(index + 1),
		Currency:   "USD",
	}}}, nil
}
