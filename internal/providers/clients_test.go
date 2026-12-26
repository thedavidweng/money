package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	plaid "github.com/plaid/plaid-go/v49/legacy"
)

type pollTestItem struct {
	id      string
	enabled bool
}

func TestPollForNewItemSkipsExistingAndExcludedItems(t *testing.T) {
	items := []pollTestItem{{id: "existing"}, {id: "disabled", enabled: false}, {id: "new", enabled: true}}
	item, err := pollForNewItem(context.Background(), time.Millisecond, []string{"existing"}, func(ctx context.Context) ([]pollTestItem, error) {
		return items, nil
	}, func(item *pollTestItem) string {
		return item.id
	}, func(item *pollTestItem) bool {
		return item.enabled
	})
	if err != nil {
		t.Fatalf("poll: %v", err)
	}
	if item.id != "new" {
		t.Fatalf("item = %#v", item)
	}
}

func TestPollForNewItemWaitsAndHonorsCancellation(t *testing.T) {
	calls := 0
	item, err := pollForNewItem(context.Background(), time.Millisecond, nil, func(ctx context.Context) ([]pollTestItem, error) {
		calls++
		if calls < 2 {
			return nil, nil
		}
		return []pollTestItem{{id: "new", enabled: true}}, nil
	}, func(item *pollTestItem) string {
		return item.id
	}, nil)
	if err != nil || item.id != "new" {
		t.Fatalf("item = %#v, err = %v", item, err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := pollForNewItem(ctx, time.Hour, nil, func(ctx context.Context) ([]pollTestItem, error) {
		return nil, nil
	}, func(item *pollTestItem) string {
		return item.id
	}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation error = %v", err)
	}
}

func TestPlaidClientUsesOfficialSDKAndDirectEnvironment(t *testing.T) {
	client, err := NewPlaidClient(PlaidClientConfig{
		ClientID:    "client-id",
		Secret:      "secret",
		Environment: "sandbox",
	})
	if err != nil {
		t.Fatalf("new plaid client: %v", err)
	}

	serverURL, err := client.Configuration.ServerURL(0, nil)
	if err != nil {
		t.Fatalf("server url: %v", err)
	}
	if serverURL != "https://sandbox.plaid.com" {
		t.Fatalf("server URL = %q, want Plaid sandbox", serverURL)
	}
	if client.Configuration.DefaultHeader["PLAID-CLIENT-ID"] != "client-id" {
		t.Fatal("PLAID-CLIENT-ID header was not set")
	}
	if client.Configuration.DefaultHeader["PLAID-SECRET"] != "secret" {
		t.Fatal("PLAID-SECRET header was not set")
	}
	if client.Configuration.HTTPClient == nil || client.Configuration.HTTPClient.Timeout != 30*time.Second {
		t.Fatalf("Plaid HTTP client timeout = %v", client.Configuration.HTTPClient)
	}
}

func TestWrapPlaidErrorPreservesProviderAPIErrorFields(t *testing.T) {
	cause := errors.New("plaid request failed")
	wrapped := wrapPlaidError(&http.Response{StatusCode: http.StatusBadRequest, Status: "400 Bad Request"}, cause)

	var apiErr ProviderAPIError
	if !errors.As(wrapped, &apiErr) {
		t.Fatalf("wrapped error type = %T", wrapped)
	}
	if apiErr.Provider != "plaid" || apiErr.StatusCode != http.StatusBadRequest || apiErr.Code != "400 Bad Request" || apiErr.Message != cause.Error() {
		t.Fatalf("api error = %#v", apiErr)
	}
	if unwrapped := wrapPlaidError(nil, cause); !errors.Is(unwrapped, cause) {
		t.Fatalf("unwrapped error = %v", unwrapped)
	}
}

func TestPlaidClientRejectsUnknownEnvironmentInsteadOfFallingBack(t *testing.T) {
	_, err := NewPlaidClient(PlaidClientConfig{
		ClientID:    "client-id",
		Secret:      "secret",
		Environment: "ray-proxy",
	})
	if err == nil {
		t.Fatal("expected unknown Plaid environment error")
	}
}

func TestPlaidClientPaginatesInvestmentTransactions(t *testing.T) {
	for _, stalled := range []bool{false, true} {
		t.Run(fmt.Sprintf("stalled=%t", stalled), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request plaid.InvestmentsTransactionsGetRequest
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
					http.Error(w, "invalid body", http.StatusBadRequest)
					return
				}
				if r.Method != http.MethodPost || r.URL.Path != "/investments/transactions/get" ||
					request.AccessToken != "token" || request.StartDate != "2026-11-01" || request.EndDate != "2026-11-30" ||
					request.Options == nil || request.Options.GetCount() != 500 {
					t.Errorf("unexpected request: %s %s %#v", r.Method, r.URL.Path, request)
					http.Error(w, "unexpected request", http.StatusBadRequest)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				transactions := []plaid.InvestmentTransaction{}
				switch request.Options.GetOffset() {
				case 0:
					transactions = append(transactions, plaid.InvestmentTransaction{InvestmentTransactionId: "first"})
				case 1:
					if !stalled {
						transactions = append(transactions, plaid.InvestmentTransaction{InvestmentTransactionId: "second"})
					}
				default:
					t.Errorf("unexpected offset: %d", request.Options.GetOffset())
					http.Error(w, "unexpected offset", http.StatusBadRequest)
					return
				}
				response := plaid.InvestmentsTransactionsGetResponse{InvestmentTransactions: transactions, TotalInvestmentTransactions: 2}
				if err := json.NewEncoder(w).Encode(response); err != nil {
					t.Error(err)
				}
			}))
			t.Cleanup(server.Close)
			client, err := NewPlaidClient(PlaidClientConfig{ClientID: "client-id", Secret: "secret"})
			if err != nil {
				t.Fatal(err)
			}
			client.Configuration.Servers = plaid.ServerConfigurations{{URL: server.URL}}
			transactions, err := client.GetInvestmentTransactions(context.Background(), "token", "2026-11-01", "2026-11-30")
			if stalled {
				if err == nil || len(transactions) != 0 {
					t.Fatalf("incomplete history returned: %#v, err = %v", transactions, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			ids := make([]string, 0, len(transactions))
			for _, transaction := range transactions {
				ids = append(ids, transaction.InvestmentTransactionId)
			}
			if !slices.Equal(ids, []string{"first", "second"}) {
				t.Fatalf("investment transaction IDs = %v", ids)
			}
		})
	}
}

func TestBridgeClientUsesDirectBridgeAPIBaseURL(t *testing.T) {
	client, err := NewBridgeClient(BridgeClientConfig{
		ClientID:     "client-id",
		ClientSecret: "secret",
	})
	if err != nil {
		t.Fatalf("new bridge client: %v", err)
	}

	if client.BaseURL != "https://api.bridgeapi.io/v3" {
		t.Fatalf("base URL = %q, want direct Bridge API", client.BaseURL)
	}
	if client.HTTPClient == nil || client.HTTPClient == http.DefaultClient {
		t.Fatal("Bridge client should own an HTTP client")
	}
}

func TestBridgeClientBuildsVersionedAuthenticatedRequest(t *testing.T) {
	client, err := NewBridgeClient(BridgeClientConfig{
		ClientID:     "client-id",
		ClientSecret: "secret",
	})
	if err != nil {
		t.Fatalf("new bridge client: %v", err)
	}

	req, err := client.NewRequest(context.Background(), http.MethodGet, "/aggregation/transactions", "access-token", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}

	if req.URL.String() != "https://api.bridgeapi.io/v3/aggregation/transactions" {
		t.Fatalf("url = %s", req.URL.String())
	}
	if req.Header.Get("Bridge-Version") != "2025-01-15" {
		t.Fatalf("Bridge-Version = %q", req.Header.Get("Bridge-Version"))
	}
	if req.Header.Get("Client-Id") != "client-id" || req.Header.Get("Client-Secret") != "secret" {
		t.Fatalf("Bridge credentials headers missing: %#v", req.Header)
	}
	if req.Header.Get("Authorization") != "Bearer access-token" {
		t.Fatalf("Authorization = %q", req.Header.Get("Authorization"))
	}
}
