package providers

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/thedavidweng/money/internal/config"
)

func TestSignSnapTradeRequestMatchesCanonicalJSONSpec(t *testing.T) {
	sig, err := signSnapTradeRequest("my-secret", map[string]any{"b": 2, "a": 1}, "/symbols", "clientId=CID&timestamp=1715123456")
	if err != nil {
		t.Fatalf("sign request: %v", err)
	}
	wantPayload := `{"content":{"a":1,"b":2},"path":"/symbols","query":"clientId=CID&timestamp=1715123456"}`
	mac := hmac.New(sha256.New, []byte("my-secret"))
	_, _ = mac.Write([]byte(wantPayload))
	want := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	if sig != want {
		t.Fatalf("sig = %q, want %q", sig, want)
	}

	nilSig, err := signSnapTradeRequest("my-secret", nil, "/accounts/all", "clientId=CID&timestamp=1715123456")
	if err != nil {
		t.Fatalf("sign nil content: %v", err)
	}
	wantNilPayload := `{"content":null,"path":"/accounts/all","query":"clientId=CID&timestamp=1715123456"}`
	macNil := hmac.New(sha256.New, []byte("my-secret"))
	_, _ = macNil.Write([]byte(wantNilPayload))
	wantNil := base64.StdEncoding.EncodeToString(macNil.Sum(nil))
	if nilSig != wantNil {
		t.Fatalf("nil sig = %q, want %q", nilSig, wantNil)
	}
}

func TestSnapTradeClientPaginatesTransactionsAndVerifiesSignature(t *testing.T) {
	fixedTime := time.Unix(1715123456, 0).UTC()
	var seenPaths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPaths = append(seenPaths, r.URL.Path+"?"+r.URL.RawQuery)
		wantSig, err := signSnapTradeRequest("secret-key", nil, r.URL.Path, r.URL.RawQuery)
		if err != nil {
			t.Fatalf("sign: %v", err)
		}
		if got := r.Header.Get("Signature"); got != wantSig {
			t.Fatalf("Signature header = %q, want %q", got, wantSig)
		}
		switch r.URL.Path {
		case "/accounts/acc_1/transactions":
			offset := r.URL.Query().Get("offset")
			w.Header().Set("Content-Type", "application/json")
			if offset == "0" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"data": []map[string]any{
						{
							"transaction_id": "tx_1",
							"type":           "CREDIT_TRANSACTION",
							"date":           "2026-12-17T00:00:00Z",
							"description":    "COFFEE SHOP",
							"amount":         "-5.50",
							"priced_in":      map[string]any{"code": "USD"},
						},
					},
					"pagination": map[string]any{"offset": 0, "limit": 100, "total": 2},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{
						"transaction_id": "tx_2",
						"type":           "CREDIT_TRANSACTION",
						"date":           "2026-12-16T00:00:00Z",
						"description":    "GROCERY STORE",
						"amount":         "-42.10",
						"priced_in":      map[string]any{"code": "USD"},
					},
				},
				"pagination": map[string]any{"offset": 1, "limit": 100, "total": 2},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client, err := NewSnapTradeClient(&SnapTradeClientConfig{
		ClientID:    "PERS-TEST",
		ConsumerKey: "secret-key",
		BaseURL:     server.URL,
		HTTPClient:  server.Client(),
		Now:         func() time.Time { return fixedTime },
	})
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	txs, err := client.ListTransactions(context.Background(), "acc_1", "2026-12-01")
	if err != nil {
		t.Fatalf("list transactions: %v", err)
	}
	if len(txs) != 2 || txs[0].ID != "tx_1" || txs[0].Amount != -5.50 || txs[1].ID != "tx_2" || txs[1].Amount != -42.10 {
		t.Fatalf("txs = %#v", txs)
	}
	if len(seenPaths) != 2 {
		t.Fatalf("expected 2 paginated requests, got %d", len(seenPaths))
	}
}

func TestSnapTradeProviderSyncAndQueryHoldings(t *testing.T) {
	costBasis := 10.50
	client := &fakeSnapTradeClient{
		accounts: []SnapTradeAccount{
			{
				ID:                  "acc_visa",
				ConnectionID:        "auth_1",
				Kind:                "line_of_credit",
				DisplayName:         "Fidelity Rewards Visa",
				MaskedAccountNumber: "****6624",
				RawType:             "Fidelity Credit Card",
				NetValue:            -125.40,
				Currency:            "USD",
			},
			{
				ID:                  "acc_hsa",
				ConnectionID:        "auth_1",
				Kind:                "investment",
				DisplayName:         "Health Savings Account",
				MaskedAccountNumber: "****5005",
				RawType:             "HSA",
				NetValue:            1000.00,
				Currency:            "USD",
			},
			{
				ID:           "acc_other_conn",
				ConnectionID: "auth_other",
				Kind:         "investment",
				DisplayName:  "Other Connection",
				NetValue:     500.00,
				Currency:     "USD",
			},
		},
		txByAccount: map[string][]SnapTradeTransaction{
			"acc_visa": {
				{
					ID:          "tx_visa_1",
					Type:        "CREDIT_TRANSACTION",
					Date:        "2026-12-17T00:00:00Z",
					Description: "SUTTER HEALTH",
					Amount:      -15.00,
					Currency:    "USD",
				},
			},
			"acc_hsa": {
				{
					ID:          "tx_hsa_1",
					Type:        "BUY",
					Date:        "2026-12-15T05:00:00Z",
					Description: "BUY FZROX",
					Amount:      -250.00,
					Currency:    "USD",
					Symbol:      "FZROX",
				},
			},
		},
		posByAccount: map[string][]SnapTradePosition{
			"acc_hsa": {
				{
					SecurityID: "sec_fzrox",
					Symbol:     "FZROX",
					Name:       "Fidelity ZERO Total Market Index Fund",
					Type:       "mutualfund",
					Units:      40.0,
					Price:      25.00,
					CostBasis:  &costBasis,
					Currency:   "USD",
				},
			},
		},
	}

	provider := snapTradeProvider{
		cfg: config.ProviderConfig{Fields: map[string]string{
			"client_id":    "PERS-TEST",
			"consumer_key": "secret",
		}},
		client: client,
		now:    func() time.Time { return time.Date(2026, 12, 20, 6, 0, 0, 0, time.UTC) },
	}

	sink := &recordingSyncSink{}
	result, err := provider.Sync(context.Background(), &ProviderItem{
		ID:                     "snaptrade:auth_1",
		Provider:               "snaptrade",
		ProviderExternalItemID: "auth_1",
		TransactionCursor:      "2026-12-10",
	}, sink)
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if result.AccountsSeen != 2 || result.TransactionsAdded != 2 || result.NextTransactionCursor != "2026-12-20" {
		t.Fatalf("result = %#v", result)
	}
	if client.lastStartDate != "2026-12-03" {
		t.Fatalf("start date = %q, want 2026-12-03 (7-day overlap)", client.lastStartDate)
	}
	if len(sink.accounts) != 2 || sink.accounts[0].Type != "credit" || sink.accounts[0].Mask != "6624" || sink.accounts[0].CurrentBalanceMinorUnits != -12540 {
		t.Fatalf("accounts = %#v", sink.accounts)
	}
	if len(sink.transactions) != 2 || sink.transactions[0].Date != "2026-12-17" || sink.transactions[0].AmountMinorUnits != -1500 {
		t.Fatalf("transactions = %#v", sink.transactions)
	}

	holdings, err := provider.QueryHoldings(context.Background(), &ProviderItem{
		ID:                     "snaptrade:auth_1",
		Provider:               "snaptrade",
		ProviderExternalItemID: "auth_1",
	})
	if err != nil {
		t.Fatalf("query holdings: %v", err)
	}
	if len(holdings.Securities) != 1 || holdings.Securities[0].SecurityID != "sec_fzrox" || *holdings.Securities[0].TickerSymbol != "FZROX" {
		t.Fatalf("securities = %#v", holdings.Securities)
	}
	if len(holdings.Holdings) != 1 || holdings.Holdings[0].AccountID != "acc_hsa" || holdings.Holdings[0].InstitutionValue != 1000.00 || *holdings.Holdings[0].CostBasis != 420.00 {
		t.Fatalf("holdings = %#v", holdings.Holdings)
	}
}

func TestSnapTradeProviderValidateConfig(t *testing.T) {
	missing := snapTradeProvider{}.ValidateConfig(context.Background())
	if len(missing) != 1 || missing[0].Code != "PROVIDER_CREDENTIALS_MISSING" {
		t.Fatalf("missing diagnostics = %#v", missing)
	}
	valid := snapTradeProvider{cfg: config.ProviderConfig{Fields: map[string]string{
		"client_id":    "cid",
		"consumer_key": "ckey",
	}}}.ValidateConfig(context.Background())
	if len(valid) != 0 {
		t.Fatalf("valid diagnostics = %#v", valid)
	}
}

func TestSnapTradeClientRetriesOnRateLimit(t *testing.T) {
	attempts := 0
	var slept []time.Duration
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if attempts == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"detail":"Request was throttled. Expected available in 12 seconds."}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	defer server.Close()

	client, err := NewSnapTradeClient(&SnapTradeClientConfig{
		ClientID:    "PERS-TEST",
		ConsumerKey: "secret",
		BaseURL:     server.URL,
		HTTPClient:  server.Client(),
		Sleep: func(_ context.Context, d time.Duration) error {
			slept = append(slept, d)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	accounts, err := client.ListAccounts(context.Background())
	if err != nil {
		t.Fatalf("list accounts after retry: %v", err)
	}
	if len(accounts) != 0 || attempts != 2 || len(slept) != 1 || slept[0] != 13*time.Second {
		t.Fatalf("attempts=%d slept=%v accounts=%v", attempts, slept, accounts)
	}
}

type fakeSnapTradeClient struct {
	auths         []SnapTradeAuthorization
	loginURL      string
	accounts      []SnapTradeAccount
	txByAccount   map[string][]SnapTradeTransaction
	posByAccount  map[string][]SnapTradePosition
	lastStartDate string
}

func (f *fakeSnapTradeClient) ListAuthorizations(ctx context.Context) ([]SnapTradeAuthorization, error) {
	return f.auths, nil
}

func (f *fakeSnapTradeClient) CreateLoginURL(ctx context.Context, req SnapTradeLoginRequest) (string, error) {
	return f.loginURL, nil
}

func (f *fakeSnapTradeClient) ListAccounts(ctx context.Context) ([]SnapTradeAccount, error) {
	return f.accounts, nil
}

func (f *fakeSnapTradeClient) ListTransactions(ctx context.Context, accountID, startDate string) ([]SnapTradeTransaction, error) {
	f.lastStartDate = startDate
	return f.txByAccount[accountID], nil
}

func (f *fakeSnapTradeClient) ListPositions(ctx context.Context, accountID string) ([]SnapTradePosition, error) {
	return f.posByAccount[accountID], nil
}
