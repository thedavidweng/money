package providers

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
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

func TestHMACSHA256SumMatchesStdlib(t *testing.T) {
	for _, keyLen := range []int{1, 32, sha256.BlockSize, sha256.BlockSize + 1, 100} {
		key := bytes.Repeat([]byte{0x5a}, keyLen)
		message := []byte(`{"content":{"a":1},"path":"/symbols","query":"clientId=CID"}`)
		got := hmacSHA256Sum(key, message)
		mac := hmac.New(sha256.New, key)
		_, _ = mac.Write(message)
		want := mac.Sum(nil)
		if !bytes.Equal(got[:], want) {
			t.Fatalf("key len %d: got %x, want %x", keyLen, got, want)
		}
	}
}

func TestMarshalCanonicalJSONMatchesEncodingJSON(t *testing.T) {
	invalidUTF8 := string([]byte{'x', 0xff, 'y'})
	values := []any{
		nil,
		map[string]any{
			"z":       "last",
			"a":       1,
			"escaped": "\"\\\b\f\n\r\t\x00<>&\u2028\u2029" + invalidUTF8,
			"nested":  map[string]any{"b": true, "a": []any{nil, -2, 1.5, "x"}},
		},
		SnapTradeLoginRequest{Broker: "fidelity", ConnectionType: "read", CustomRedirect: "https://money.example/<callback>?a=1&b=2"},
		snapTradeSignaturePayload{Content: map[string]any{"b": 2, "a": 1}, Path: "/symbols/<x>", Query: "clientId=CID&redirect=<>&"},
		map[string]any{"small": float64(1e-7), "large": float64(1e21), "negative": -0.25},
	}
	for i, value := range values {
		got, err := marshalCanonicalJSON(value)
		if err != nil {
			t.Fatalf("case %d marshal: %v", i, err)
		}
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(value); err != nil {
			t.Fatalf("case %d reference marshal: %v", i, err)
		}
		want := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
		if !bytes.Equal(got, want) {
			t.Fatalf("case %d got %q, want %q", i, got, want)
		}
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

	txs, err := client.ListTransactions(context.Background(), "acc_1", "2026-12-01", "2026-12-19")
	if err != nil {
		t.Fatalf("list transactions: %v", err)
	}
	if len(txs) != 2 || txs[0].ID != "tx_1" || txs[0].Amount != -5.50 || txs[1].ID != "tx_2" || txs[1].Amount != -42.10 {
		t.Fatalf("txs = %#v", txs)
	}
	if len(seenPaths) != 2 {
		t.Fatalf("expected 2 paginated requests, got %d", len(seenPaths))
	}
	if !strings.Contains(seenPaths[0], "startDate=2026-12-01") || !strings.Contains(seenPaths[0], "endDate=2026-12-19") {
		t.Fatalf("transaction date filters missing from %q", seenPaths[0])
	}
}

func TestSnapTradeProviderSyncAndQueryHoldings(t *testing.T) {
	costBasis := 10.50
	syncCompleted := true
	client := &fakeSnapTradeClient{
		accounts: []SnapTradeAccount{
			{
				ID:                               "acc_visa",
				ConnectionID:                     "auth_1",
				Kind:                             "line_of_credit",
				DisplayName:                      "Fidelity Rewards Visa",
				MaskedAccountNumber:              "****6624",
				RawType:                          "Fidelity Credit Card",
				NetValue:                         -125.40,
				Currency:                         "USD",
				TransactionsInitialSyncCompleted: &syncCompleted,
				TransactionsLastSuccessfulSync:   "2026-12-18",
			},
			{
				ID:                               "acc_hsa",
				ConnectionID:                     "auth_1",
				Kind:                             "investment",
				DisplayName:                      "Health Savings Account",
				MaskedAccountNumber:              "****5005",
				RawType:                          "HSA",
				NetValue:                         1000.00,
				Currency:                         "USD",
				TransactionsInitialSyncCompleted: &syncCompleted,
				TransactionsLastSuccessfulSync:   "2026-12-19",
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
	if result.AccountsSeen != 2 || result.TransactionsAdded != 2 || result.NextTransactionCursor != "2026-12-18" {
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

func TestSnapTradeProviderQueryTransactionsUsesDateRange(t *testing.T) {
	client := &fakeSnapTradeClient{
		accounts: []SnapTradeAccount{{ID: "acc_1", ConnectionID: "auth_1", Currency: "USD"}},
		txByAccount: map[string][]SnapTradeTransaction{
			"acc_1": {{ID: "tx_1", Date: "2026-12-10T00:00:00Z", Amount: -12.34, Description: "SHOP"}},
		},
	}
	provider := snapTradeProvider{client: client}
	txs, err := provider.QueryTransactions(context.Background(), &ProviderItem{
		ID:                     "snaptrade:auth_1",
		ProviderExternalItemID: "auth_1",
	}, "2026-12-01", "2026-12-19")
	if err != nil {
		t.Fatalf("query transactions: %v", err)
	}
	if len(txs) != 1 || txs[0].ProviderTransactionID != "tx_1" || client.lastStartDate != "2026-12-01" || client.lastEndDate != "2026-12-19" {
		t.Fatalf("txs=%#v start=%q end=%q", txs, client.lastStartDate, client.lastEndDate)
	}
}

func TestParallelMapSnapTradeFanoutBoundsWorkersAndPreservesOrder(t *testing.T) {
	accounts := make([]SnapTradeAccount, 0, 10)
	for i := 0; i < 10; i++ {
		accounts = append(accounts, SnapTradeAccount{ID: fmt.Sprintf("acct_%d", i), Currency: "USD"})
	}
	client := &trackingSnapTradeClient{}
	results, err := parallelMap(context.Background(), providerFanoutWorkers(len(accounts)), accounts, func(ctx context.Context, acct *SnapTradeAccount) ([]SnapTradeTransaction, error) {
		return client.ListTransactions(ctx, acct.ID, "2026-12-01", "2026-12-19")
	})
	if err != nil {
		t.Fatalf("fetch transactions: %v", err)
	}
	if len(results) != len(accounts) {
		t.Fatalf("results len = %d, want %d", len(results), len(accounts))
	}
	for i := range accounts {
		if len(results[i]) != 1 || results[i][0].ID != accounts[i].ID+"_tx" {
			t.Fatalf("results[%d] = %#v", i, results[i])
		}
	}
	if client.maxActive == 0 || client.maxActive > providerFanoutWorkers(len(accounts)) {
		t.Fatalf("max active = %d, want 1..%d", client.maxActive, providerFanoutWorkers(len(accounts)))
	}
}

func TestParallelMapSnapTradeFanoutReturnsLowestIndexError(t *testing.T) {
	errFirst := errors.New("first account failed")
	errSecond := errors.New("second account failed")
	accounts := []SnapTradeAccount{
		{ID: "acct_0"}, {ID: "acct_1"}, {ID: "acct_2"}, {ID: "acct_3"},
	}
	client := &fakeSnapTradeClient{errByAccount: map[string]error{
		"acct_1": errFirst,
		"acct_2": errSecond,
	}}
	_, err := parallelMap(context.Background(), providerFanoutWorkers(len(accounts)), accounts, func(ctx context.Context, acct *SnapTradeAccount) ([]SnapTradeTransaction, error) {
		return client.ListTransactions(ctx, acct.ID, "", "")
	})
	if !errors.Is(err, errFirst) {
		t.Fatalf("error = %v, want lowest-index error %v", err, errFirst)
	}
}

func TestSnapTradeProviderSyncWritesTransactionsInSingleBatch(t *testing.T) {
	client := &fakeSnapTradeClient{
		accounts: []SnapTradeAccount{{ID: "acc_1", Currency: "USD"}, {ID: "acc_2", Currency: "USD"}},
		txByAccount: map[string][]SnapTradeTransaction{
			"acc_1": {{ID: "tx_1", Date: "2026-12-10", Currency: "USD"}},
			"acc_2": {{ID: "tx_2", Date: "2026-12-10", Currency: "USD"}},
		},
	}
	provider := snapTradeProvider{client: client}
	sink := &batchRecordingSyncSink{}

	result, err := provider.Sync(context.Background(), &ProviderItem{ID: "pi_1", EncryptedAccessToken: []byte("token")}, sink)
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if result.TransactionsAdded != 2 {
		t.Fatalf("result = %#v", result)
	}
	if len(sink.batches) != 1 || len(sink.batches[0]) != 2 {
		t.Fatalf("batches = %#v", sink.batches)
	}
	if sink.batches[0][0].ProviderTransactionID != "tx_1" || sink.batches[0][1].ProviderTransactionID != "tx_2" {
		t.Fatalf("batch = %#v", sink.batches[0])
	}
}

func TestSnapTradeTransactionsWithoutIDsRemainDistinct(t *testing.T) {
	txs := []SnapTradeTransaction{
		{Date: "2026-12-10T00:00:00Z", Type: "FEE", Description: "FEE", Amount: -1.25, Currency: "USD"},
		{Date: "2026-12-10T00:00:00Z", Type: "FEE", Description: "FEE", Amount: -1.25, Currency: "USD"},
		{Date: "2026-12-10T00:00:00Z", Type: "FEE", Description: "FEE", Amount: -1.25, Units: 2, Currency: "USD"},
	}
	mapped := mapSnapTradeTransactions("snaptrade:auth", "acc", "USD", txs)
	if len(mapped) != 3 {
		t.Fatalf("mapped = %#v", mapped)
	}
	seen := map[string]bool{}
	for i := range mapped {
		if seen[mapped[i].ProviderTransactionID] {
			t.Fatalf("duplicate fallback transaction ID %q in %#v", mapped[i].ProviderTransactionID, mapped)
		}
		seen[mapped[i].ProviderTransactionID] = true
	}
}

func TestSnapTradeProviderAggregatesOptionHoldingsAndFallsBackCurrency(t *testing.T) {
	costBasis := 5.0
	client := &fakeSnapTradeClient{
		accounts: []SnapTradeAccount{{ID: "acc_1", ConnectionID: "auth_1", Kind: "investment", Currency: "CAD"}},
		posByAccount: map[string][]SnapTradePosition{
			"acc_1": {
				{SecurityID: "opt_1", Symbol: "AAPL  261218C00240000", Name: "AAPL call", Type: "option", Units: 1, Price: 10, CostBasis: &costBasis, Multiplier: 100},
				{SecurityID: "opt_1", Symbol: "AAPL  261218C00240000", Name: "AAPL call", Type: "option", Units: 1, Price: 10, CostBasis: &costBasis, Multiplier: 100},
			},
		},
	}
	provider := snapTradeProvider{client: client}
	holdings, err := provider.QueryHoldings(context.Background(), &ProviderItem{ID: "snaptrade:auth_1", ProviderExternalItemID: "auth_1"})
	if err != nil {
		t.Fatalf("query holdings: %v", err)
	}
	if len(holdings.Holdings) != 1 {
		t.Fatalf("holdings = %#v", holdings.Holdings)
	}
	holding := holdings.Holdings[0]
	if holding.Quantity != 2 || holding.InstitutionValue != 2000 || holding.InstitutionPrice != 10 || holding.Currency != "CAD" || holding.CostBasis == nil || *holding.CostBasis != 1000 {
		t.Fatalf("holding = %#v", holding)
	}
	if len(holdings.Securities) != 1 || holdings.Securities[0].Currency != "CAD" {
		t.Fatalf("securities = %#v", holdings.Securities)
	}
}

func TestSnapTradeClientParsesCashAndOptionPositions(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"results": [
				{"instrument":{"kind":"cash","code":"EUR"},"units":"100.25","price":"1","cost_basis":null,"currency":null,"cash_equivalent":true},
				{"instrument":{"kind":"option","id":"opt-1","symbol":"AAPL  261218C00240000","multiplier":"100","description":"AAPL call"},"units":"2","price":"3.5","cost_basis":"2","currency":null,"cash_equivalent":false}
			],
			"data_freshness":{"as_of":"2026-12-19 00:00:00+00:00"}
		}`))
	}))
	defer server.Close()
	client, err := NewSnapTradeClient(&SnapTradeClientConfig{ClientID: "cid", ConsumerKey: "key", BaseURL: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	positions, err := client.ListPositions(context.Background(), "acc_1")
	if err != nil {
		t.Fatalf("list positions: %v", err)
	}
	if len(positions) != 2 || positions[0].SecurityID != "snaptrade:cash:EUR" || positions[0].Currency != "EUR" || positions[1].Multiplier != 100 || positions[1].CostBasis == nil || *positions[1].CostBasis != 2 {
		t.Fatalf("positions = %#v", positions)
	}
}

func TestSnapTradeClientEscapesStaticQueryParameters(t *testing.T) {
	fixedTime := time.Unix(1715123456, 0).UTC()
	var rawQuery string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[]`))
	}))
	defer server.Close()
	client, err := NewSnapTradeClient(&SnapTradeClientConfig{
		ClientID: "cid+test", ConsumerKey: "key", UserID: "user@example.com", UserSecret: "secret=&<",
		BaseURL: server.URL, HTTPClient: server.Client(), Now: func() time.Time { return fixedTime },
	})
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	if _, err := client.ListAuthorizations(context.Background()); err != nil {
		t.Fatalf("list authorizations: %v", err)
	}
	want := "clientId=cid%2Btest&timestamp=1715123456&userId=user%40example.com&userSecret=secret%3D%26%3C"
	if rawQuery != want {
		t.Fatalf("raw query = %q, want %q", rawQuery, want)
	}
}

func TestSnapTradeClientRejectsTrailingJSON(t *testing.T) {
	for _, tc := range []struct {
		name    string
		body    string
		wantErr bool
	}{
		{"whitespace", "{\"results\":[]} \n\t", false},
		{"whitespace only", " \n\t", true},
		{"trailing value", "{\"results\":[]} {}", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			client, err := NewSnapTradeClient(&SnapTradeClientConfig{ClientID: "cid", ConsumerKey: "key", BaseURL: server.URL, HTTPClient: server.Client()})
			if err != nil {
				t.Fatalf("new client: %v", err)
			}
			_, err = client.ListAccounts(context.Background())
			if (err != nil) != tc.wantErr {
				t.Fatalf("error = %v, want error %t", err, tc.wantErr)
			}
		})
	}
}

func TestValidateSnapTradeJSONTrailingAcceptsSplitUTF8Whitespace(t *testing.T) {
	trailing := []byte(" \u0085\u3000\u2028\n")
	for _, chunkSize := range []int{1, 2, 3, 4, 64} {
		reader := &fixedChunkReader{data: trailing, chunkSize: chunkSize}
		if err := validateSnapTradeJSONTrailing(reader); err != nil {
			t.Fatalf("chunk size %d: %v", chunkSize, err)
		}
	}
	if err := validateSnapTradeJSONTrailing(&fixedChunkReader{data: []byte{0xE3, 0x81}, chunkSize: 1}); err == nil {
		t.Fatal("expected error for incomplete UTF-8 sequence")
	}
}

type fixedChunkReader struct {
	data      []byte
	chunkSize int
}

func (r *fixedChunkReader) Read(dst []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := r.chunkSize
	if len(dst) < n {
		n = len(dst)
	}
	if len(r.data) < n {
		n = len(r.data)
	}
	copy(dst, r.data[:n])
	r.data = r.data[n:]
	return n, nil
}

func TestSnapTradeErrorsRedactUserSecret(t *testing.T) {
	secret := "secret/with+space"
	var requestSignature string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestSignature = r.Header.Get("Signature")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"detail":"bad userSecret=` + url.QueryEscape(secret) + ` signature=` + requestSignature + `"}`))
	}))
	client, err := NewSnapTradeClient(&SnapTradeClientConfig{
		ClientID: "cid", ConsumerKey: "consumer-secret", UserID: "user", UserSecret: secret,
		BaseURL: server.URL, HTTPClient: server.Client(),
	})
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	_, err = client.ListAccounts(context.Background())
	if err == nil || strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), url.QueryEscape(secret)) || strings.Contains(err.Error(), "consumer-secret") || strings.Contains(err.Error(), requestSignature) {
		t.Fatalf("API error was not redacted: %v", err)
	}
	server.Close()

	_, err = client.ListAccounts(context.Background())
	if err == nil || strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), url.QueryEscape(secret)) || strings.Contains(err.Error(), "consumer-secret") {
		t.Fatalf("network error was not redacted: %v", err)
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

func TestSnapTradeClientParsesTransactionSyncStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"kind":"investment","id":"acc_1","connection_id":"auth_1","masked_account_number":"****1","sync_status":{"transactions":{"initial_sync_completed":true,"last_successful_sync":"2026-12-18"}},"net_value":{"amount":1,"currency":"USD"}}]}`))
	}))
	defer server.Close()
	client, err := NewSnapTradeClient(&SnapTradeClientConfig{ClientID: "cid", ConsumerKey: "key", BaseURL: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	accounts, err := client.ListAccounts(context.Background())
	if err != nil {
		t.Fatalf("list accounts: %v", err)
	}
	if len(accounts) != 1 || accounts[0].TransactionsInitialSyncCompleted == nil || !*accounts[0].TransactionsInitialSyncCompleted || accounts[0].TransactionsLastSuccessfulSync != "2026-12-18" {
		t.Fatalf("accounts = %#v", accounts)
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

type trackingSnapTradeClient struct {
	fakeSnapTradeClient
	mu        sync.Mutex
	active    int
	maxActive int
}

func (c *trackingSnapTradeClient) ListTransactions(ctx context.Context, accountID, startDate, endDate string) ([]SnapTradeTransaction, error) {
	c.mu.Lock()
	c.active++
	if c.active > c.maxActive {
		c.maxActive = c.active
	}
	c.mu.Unlock()
	time.Sleep(2 * time.Millisecond)
	c.mu.Lock()
	c.active--
	c.mu.Unlock()
	return []SnapTradeTransaction{{ID: accountID + "_tx", Date: "2026-12-10", Currency: "USD"}}, nil
}

type fakeSnapTradeClient struct {
	mu            sync.Mutex
	auths         []SnapTradeAuthorization
	loginURL      string
	accounts      []SnapTradeAccount
	txByAccount   map[string][]SnapTradeTransaction
	posByAccount  map[string][]SnapTradePosition
	errByAccount  map[string]error
	lastStartDate string
	lastEndDate   string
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

func (f *fakeSnapTradeClient) ListTransactions(ctx context.Context, accountID, startDate, endDate string) ([]SnapTradeTransaction, error) {
	if err := f.errByAccount[accountID]; err != nil {
		return nil, err
	}
	f.mu.Lock()
	f.lastStartDate = startDate
	f.lastEndDate = endDate
	f.mu.Unlock()
	return f.txByAccount[accountID], nil
}

func (f *fakeSnapTradeClient) ListPositions(ctx context.Context, accountID string) ([]SnapTradePosition, error) {
	return f.posByAccount[accountID], nil
}

func TestAggregateSnapTradeHoldingsIsDeterministic(t *testing.T) {
	costBasis := 90.0
	accounts := []SnapTradeAccount{
		{ID: "acct_1", Kind: "investment", DisplayName: "One", Currency: "USD"},
		{ID: "acct_2", Kind: "line_of_credit", DisplayName: "LOC", Currency: "USD"},
		{ID: "acct_3", Kind: "investment", DisplayName: "Three", Currency: "USD"},
	}
	positions := [][]SnapTradePosition{
		{
			{SecurityID: "sec_vti", Symbol: "VTI", Name: "VTI", Units: 2, Price: 100, CostBasis: &costBasis, Currency: "USD"},
			{SecurityID: "sec_vti", Symbol: "VTI", Name: "VTI", Units: 1, Price: 110, Currency: "USD"},
		},
		nil,
		{
			{SecurityID: "sec_vti", Symbol: "VTI", Name: "VTI", Units: 4, Price: 105, Currency: "USD"},
		},
	}
	first, err := aggregateSnapTradeHoldings("snaptrade:conn", accounts, positions)
	if err != nil {
		t.Fatalf("aggregate: %v", err)
	}
	for run := 0; run < 5; run++ {
		again, err := aggregateSnapTradeHoldings("snaptrade:conn", accounts, positions)
		if err != nil {
			t.Fatalf("aggregate: %v", err)
		}
		if !reflect.DeepEqual(first, again) {
			t.Fatalf("run %d differs:\n%#v\n%#v", run, first, again)
		}
	}
	if len(first.Accounts) != 3 {
		t.Fatalf("accounts = %#v", first.Accounts)
	}
	if len(first.Securities) != 1 || first.Securities[0].SecurityID != "sec_vti" {
		t.Fatalf("securities = %#v", first.Securities)
	}
	if len(first.Holdings) != 2 {
		t.Fatalf("holdings = %#v", first.Holdings)
	}
	merged := first.Holdings[0]
	if merged.AccountID != "acct_1" || merged.Quantity != 3 {
		t.Fatalf("merged holding = %#v", merged)
	}
	wantValue := 2*100.0 + 1*110.0
	if merged.InstitutionValue != wantValue {
		t.Fatalf("value = %v want %v", merged.InstitutionValue, wantValue)
	}
	if merged.CostBasis == nil || *merged.CostBasis != 180 {
		t.Fatalf("cost basis = %#v", merged.CostBasis)
	}
	if first.Holdings[1].AccountID != "acct_3" || first.Holdings[1].Quantity != 4 {
		t.Fatalf("second holding = %#v", first.Holdings[1])
	}
}

func TestAggregateSnapTradeHoldingsRejectsMissingSecurityIdentity(t *testing.T) {
	accounts := []SnapTradeAccount{{ID: "acct_1", Kind: "investment", Currency: "USD"}}
	positions := [][]SnapTradePosition{{{Units: 1, Price: 10, Currency: "USD"}}}
	if _, err := aggregateSnapTradeHoldings("snaptrade:conn", accounts, positions); err == nil {
		t.Fatal("expected error for position without security ID or symbol")
	}
}

func TestParallelMapPreservesOrderAndBoundsConcurrency(t *testing.T) {
	ctx := context.Background()
	inputs := []int{0, 1, 2, 3, 4, 5, 6, 7}
	var inFlight atomic.Int32
	var maxInFlight atomic.Int32
	results, err := parallelMap(ctx, 4, inputs, func(ctx context.Context, input *int) (int, error) {
		current := inFlight.Add(1)
		for {
			peak := maxInFlight.Load()
			if current <= peak || maxInFlight.CompareAndSwap(peak, current) {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
		inFlight.Add(-1)
		return *input * 2, nil
	})
	if err != nil {
		t.Fatalf("parallelMap: %v", err)
	}
	for i := range inputs {
		if results[i] != inputs[i]*2 {
			t.Fatalf("results = %#v", results)
		}
	}
	if peak := maxInFlight.Load(); peak > 4 {
		t.Fatalf("peak concurrency = %d, want <= 4", peak)
	}
}

func TestParallelMapReturnsFirstError(t *testing.T) {
	ctx := context.Background()
	inputs := []int{0, 1, 2}
	wantErr := fmt.Errorf("boom")
	_, err := parallelMap(ctx, 2, inputs, func(ctx context.Context, input *int) (int, error) {
		if *input == 0 {
			return 0, wantErr
		}
		time.Sleep(50 * time.Millisecond)
		return *input, nil
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
}
