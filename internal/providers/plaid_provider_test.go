package providers

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	plaid "github.com/plaid/plaid-go/v49/legacy"

	"github.com/thedavidweng/money/internal/config"
)

func TestPlaidProviderCreateLinkSessionCreatesPlaidLinkToken(t *testing.T) {
	client := &fakePlaidLinkTokenClient{linkToken: "link-sandbox-token"}
	provider := plaidProvider{
		cfg: config.ProviderConfig{Fields: map[string]string{
			"client_id":                      "client-id",
			"secret":                         "secret",
			"environment":                    "sandbox",
			"products":                       "transactions,liabilities",
			"country_codes":                  "US,CA",
			"redirect_uri":                   "http://127.0.0.1:4000/callback",
			"institution_id":                 "ignored",
			"additional_consented_products":  "investments",
			"required_if_supported_products": "liabilities",
			"optional_products":              "auth",
		}},
		client: client,
	}

	session, err := provider.CreateLinkSession(context.Background(), &LinkRequest{
		Institution: Institution{ProviderInstitutionID: "ins_123"},
		RedirectURI: "http://127.0.0.1:4000/callback",
		State:       "state-123",
	})
	if err != nil {
		t.Fatalf("create link session: %v", err)
	}

	if session.Provider != "plaid" || session.LinkToken != "link-sandbox-token" || session.State != "state-123" {
		t.Fatalf("session = %#v", session)
	}
	request := client.request
	if request.ClientName != "money" || request.Language != "en" {
		t.Fatalf("request identity = %q/%q", request.ClientName, request.Language)
	}
	if request.User == nil || request.User.ClientUserId != "state-123" {
		t.Fatalf("client user = %#v", request.User)
	}
	if len(request.Products) != 2 || request.Products[0] != plaid.PRODUCTS_TRANSACTIONS || request.Products[1] != plaid.PRODUCTS_LIABILITIES {
		t.Fatalf("products = %#v", request.Products)
	}
	if len(request.CountryCodes) != 2 || request.CountryCodes[0] != plaid.COUNTRYCODE_US || request.CountryCodes[1] != plaid.COUNTRYCODE_CA {
		t.Fatalf("country codes = %#v", request.CountryCodes)
	}
	if request.InstitutionId == nil || *request.InstitutionId != "ins_123" {
		t.Fatalf("institution id = %#v", request.InstitutionId)
	}
	if len(request.AdditionalConsentedProducts) != 1 || request.AdditionalConsentedProducts[0] != plaid.PRODUCTS_INVESTMENTS {
		t.Fatalf("additional consented products = %#v", request.AdditionalConsentedProducts)
	}
	if len(request.RequiredIfSupportedProducts) != 1 || request.RequiredIfSupportedProducts[0] != plaid.PRODUCTS_LIABILITIES {
		t.Fatalf("required if supported products = %#v", request.RequiredIfSupportedProducts)
	}
	if len(request.OptionalProducts) != 1 || request.OptionalProducts[0] != plaid.PRODUCTS_AUTH {
		t.Fatalf("optional products = %#v", request.OptionalProducts)
	}
}

func TestPlaidProviderSearchInstitutionsUsesConfiguredProductsAndCountries(t *testing.T) {
	client := &fakePlaidLinkTokenClient{
		institutions: []plaid.Institution{
			*plaid.NewInstitution(
				"ins_123",
				"Bank",
				[]plaid.Products{plaid.PRODUCTS_TRANSACTIONS},
				[]plaid.CountryCode{plaid.COUNTRYCODE_US},
				nil,
				false,
				plaid.INSTITUTIONCONNECTIONAVAILABILITY_SUPPORTED,
			),
		},
	}
	provider := plaidProvider{
		cfg: config.ProviderConfig{Fields: map[string]string{
			"client_id":     "client-id",
			"secret":        "secret",
			"products":      "transactions",
			"country_codes": "US,CA",
		}},
		client: client,
	}

	institutions, err := provider.SearchInstitutions(context.Background(), "bank")
	if err != nil {
		t.Fatalf("search institutions: %v", err)
	}

	if client.searchRequest.Query != "bank" {
		t.Fatalf("query = %q", client.searchRequest.Query)
	}
	if len(client.searchRequest.Products) != 1 || client.searchRequest.Products[0] != plaid.PRODUCTS_TRANSACTIONS {
		t.Fatalf("products = %#v", client.searchRequest.Products)
	}
	if len(client.searchRequest.CountryCodes) != 2 || client.searchRequest.CountryCodes[0] != plaid.COUNTRYCODE_US || client.searchRequest.CountryCodes[1] != plaid.COUNTRYCODE_CA {
		t.Fatalf("country codes = %#v", client.searchRequest.CountryCodes)
	}
	if len(institutions) != 1 || institutions[0].ID != "plaid:ins_123" || institutions[0].ProviderInstitutionID != "ins_123" {
		t.Fatalf("institutions = %#v", institutions)
	}
}

func TestPlaidProviderCreateLinkSessionRequiresExplicitProducts(t *testing.T) {
	provider := plaidProvider{
		cfg: config.ProviderConfig{Fields: map[string]string{
			"client_id":     "client-id",
			"secret":        "secret",
			"country_codes": "US",
		}},
		client: &fakePlaidLinkTokenClient{},
	}

	_, err := provider.CreateLinkSession(context.Background(), &LinkRequest{State: "state-123"})
	if err == nil {
		t.Fatal("expected explicit products error")
	}
}

func TestPlaidProviderExchangeLinkTokenExchangesPublicTokenAndMapsLinkedItem(t *testing.T) {
	client := &fakePlaidLinkTokenClient{
		exchangeResult: PlaidPublicTokenExchangeResult{
			AccessToken: "access-token",
			ItemID:      "item_123",
		},
	}
	provider := plaidProvider{
		cfg: config.ProviderConfig{Fields: map[string]string{
			"client_id": "client-id",
			"secret":    "secret",
			"products":  "transactions,liabilities",
		}},
		client: client,
	}

	linked, err := provider.ExchangeLinkToken(context.Background(), &LinkSession{
		Provider: "plaid",
		State:    "state-123",
	}, &LinkCallback{
		PublicToken: "public-token",
		State:       "state-123",
		Metadata: LinkMetadata{
			Institution: LinkInstitutionMetadata{ID: "ins_123", Name: "Bank"},
		},
	})
	if err != nil {
		t.Fatalf("exchange link token: %v", err)
	}

	if client.publicToken != "public-token" {
		t.Fatalf("public token = %q", client.publicToken)
	}
	if linked.Institution.ID != "plaid:ins_123" || linked.Institution.ProviderInstitutionID != "ins_123" {
		t.Fatalf("institution = %#v", linked.Institution)
	}
	if linked.ProviderItem.ID != "plaid:item_123" || linked.ProviderItem.ProviderExternalItemID != "item_123" {
		t.Fatalf("provider item = %#v", linked.ProviderItem)
	}
	if string(linked.ProviderItem.EncryptedAccessToken) != "access-token" || linked.ProviderItem.ExternalUserID != "state-123" {
		t.Fatalf("provider item token/user = %#v", linked.ProviderItem)
	}
	if len(linked.ProviderItem.Products) != 2 || linked.ProviderItem.Products[0] != "transactions" || linked.ProviderItem.Products[1] != "liabilities" {
		t.Fatalf("products = %#v", linked.ProviderItem.Products)
	}
}

func TestPlaidProviderExchangeLinkTokenStoresGrantedItemProducts(t *testing.T) {
	granted := []plaid.Products{plaid.PRODUCTS_TRANSACTIONS, plaid.PRODUCTS_INVESTMENTS}
	client := &fakePlaidLinkTokenClient{
		exchangeResult: PlaidPublicTokenExchangeResult{AccessToken: "access-token", ItemID: "item_123"},
		item:           plaid.ItemWithConsentFields{Products: &granted},
	}
	provider := plaidProvider{
		cfg:    config.ProviderConfig{Fields: map[string]string{"client_id": "client-id", "secret": "secret", "products": "transactions"}},
		client: client,
	}

	linked, err := provider.ExchangeLinkToken(context.Background(), &LinkSession{State: "state-123", Products: []string{"transactions"}}, &LinkCallback{
		PublicToken: "public-token",
		State:       "state-123",
		Metadata:    LinkMetadata{Institution: LinkInstitutionMetadata{ID: "ins_123", Name: "Bank"}},
	})
	if err != nil {
		t.Fatalf("exchange link token: %v", err)
	}
	if client.itemAccessToken != "access-token" {
		t.Fatalf("item access token = %q", client.itemAccessToken)
	}
	if strings.Join(linked.ProviderItem.Products, ",") != "transactions,investments" {
		t.Fatalf("products = %#v", linked.ProviderItem.Products)
	}
}

func TestPlaidProviderCreateSandboxPublicToken(t *testing.T) {
	client := &fakePlaidLinkTokenClient{sandboxPublicToken: "public-sandbox"}
	provider := plaidProvider{
		cfg: config.ProviderConfig{Fields: map[string]string{
			"client_id": "client-id",
			"secret":    "secret",
		}},
		client: client,
	}
	publicToken, err := provider.CreateSandboxPublicToken(context.Background(), SandboxPublicTokenRequest{
		InstitutionID: "ins_56",
		Products:      []string{"transactions", "liabilities"},
	})
	if err != nil {
		t.Fatalf("CreateSandboxPublicToken: %v", err)
	}
	if publicToken != "public-sandbox" {
		t.Fatalf("publicToken = %q", publicToken)
	}
	if client.sandboxInstitutionID != "ins_56" {
		t.Fatalf("institution = %q", client.sandboxInstitutionID)
	}
	if len(client.sandboxProducts) != 2 || client.sandboxProducts[0] != plaid.PRODUCTS_TRANSACTIONS || client.sandboxProducts[1] != plaid.PRODUCTS_LIABILITIES {
		t.Fatalf("products = %#v", client.sandboxProducts)
	}
}

func TestPlaidProviderCreateSandboxPublicTokenRejectsBalance(t *testing.T) {
	provider := plaidProvider{
		cfg:    config.ProviderConfig{Fields: map[string]string{"client_id": "client-id", "secret": "secret"}},
		client: &fakePlaidLinkTokenClient{},
	}
	_, err := provider.CreateSandboxPublicToken(context.Background(), SandboxPublicTokenRequest{
		InstitutionID: "ins_56",
		Products:      []string{"balance"},
	})
	if err == nil || !strings.Contains(err.Error(), "unsupported Plaid Link product") {
		t.Fatalf("err = %v", err)
	}
}

func TestPlaidProviderExchangeLinkTokenRejectsStateMismatch(t *testing.T) {
	provider := plaidProvider{
		cfg:    config.ProviderConfig{Fields: map[string]string{"client_id": "client-id", "secret": "secret"}},
		client: &fakePlaidLinkTokenClient{},
	}

	_, err := provider.ExchangeLinkToken(context.Background(), &LinkSession{State: "state-123"}, &LinkCallback{
		PublicToken: "public-token",
		State:       "wrong",
		Metadata:    LinkMetadata{Institution: LinkInstitutionMetadata{ID: "ins_123", Name: "Bank"}},
	})
	if err == nil {
		t.Fatal("expected state mismatch error")
	}
}

func TestPlaidProviderSyncFallsBackToSingleTransactionUpserts(t *testing.T) {
	current := nullablePlaidFloat(12.34)
	available := nullablePlaidFloat(10.00)
	currency := nullablePlaidString("USD")
	subtype := nullablePlaidAccountSubtype(plaid.ACCOUNTSUBTYPE_CHECKING)
	client := &fakePlaidLinkTokenClient{
		accounts: []plaid.AccountBase{{
			AccountId: "acc_1",
			Balances: plaid.AccountBalance{
				Current:         current,
				Available:       available,
				IsoCurrencyCode: currency,
			},
			Name:    "Checking",
			Type:    plaid.ACCOUNTTYPE_DEPOSITORY,
			Subtype: subtype,
		}},
		transactionPages: []plaid.TransactionsSyncResponse{{
			Added: []plaid.Transaction{{
				AccountId:       "acc_1",
				Amount:          6.25,
				IsoCurrencyCode: currency,
				Date:            "2026-05-10",
				Name:            "Coffee",
				MerchantName:    nullablePlaidString("Coffee Shop"),
				Pending:         false,
				TransactionId:   "tx_added",
				Category:        []string{"Food and Drink", "Coffee Shop"},
			}},
			Modified: []plaid.Transaction{{
				AccountId:       "acc_1",
				Amount:          -20,
				IsoCurrencyCode: currency,
				Date:            "2026-05-11",
				Name:            "Refund",
				Pending:         false,
				TransactionId:   "tx_modified",
			}},
			Removed:    []plaid.RemovedTransaction{{TransactionId: "tx_removed", AccountId: "acc_1"}},
			NextCursor: "cursor-next",
			HasMore:    false,
		}},
	}
	provider := plaidProvider{
		cfg:    config.ProviderConfig{Fields: map[string]string{"client_id": "client-id", "secret": "secret"}},
		client: client,
	}
	sink := &recordingSyncSink{}

	result, err := provider.Sync(context.Background(), &ProviderItem{
		ID:                   "pi_1",
		EncryptedAccessToken: []byte("access-token"),
		TransactionCursor:    "cursor-old",
	}, sink)
	if err != nil {
		t.Fatalf("sync: %v", err)
	}

	if client.accountsAccessToken != "access-token" {
		t.Fatalf("accounts access token = %q", client.accountsAccessToken)
	}
	if len(client.transactionRequests) != 1 || client.transactionRequests[0].cursor != "cursor-old" {
		t.Fatalf("transaction requests = %#v", client.transactionRequests)
	}
	if len(sink.calls) != 4 || sink.calls[0] != "account:acc_1" || sink.calls[1] != "transaction:tx_added" || sink.calls[2] != "transaction:tx_modified" || sink.calls[3] != "removed:tx_removed" {
		t.Fatalf("calls = %#v", sink.calls)
	}
	if sink.accounts[0].ProviderItemID != "pi_1" || sink.accounts[0].CurrentBalanceMinorUnits != 1234 {
		t.Fatalf("account = %#v", sink.accounts[0])
	}
	if sink.transactions[0].AmountMinorUnits != -625 || sink.transactions[1].AmountMinorUnits != 2000 {
		t.Fatalf("transactions = %#v", sink.transactions)
	}
	if result.AccountsSeen != 1 || result.TransactionsAdded != 1 || result.TransactionsModified != 1 || result.TransactionsRemoved != 1 || result.NextTransactionCursor != "cursor-next" {
		t.Fatalf("result = %#v", result)
	}
}

func TestPlaidProviderSyncImportsInvestmentTransactions(t *testing.T) {
	client := &fakePlaidLinkTokenClient{
		accounts: []plaid.AccountBase{{AccountId: "brokerage"}},
		investmentTransactions: []plaid.InvestmentTransaction{
			{InvestmentTransactionId: "credit", AccountId: "brokerage", Date: "2026-11-27", Amount: -20347, Name: "MoneyLink", IsoCurrencyCode: nullablePlaidString("USD")},
			{InvestmentTransactionId: "debit", AccountId: "brokerage", Date: "2026-11-27", Amount: 26.02, Name: "MoneyLink", IsoCurrencyCode: nullablePlaidString("USD")},
		},
	}
	provider := plaidProvider{client: client}
	sink := &recordingSyncSink{}

	result, err := provider.Sync(context.Background(), &ProviderItem{
		ID:                   "pi_1",
		EncryptedAccessToken: []byte("access-token"),
		Products:             []string{"investments"},
	}, sink)
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if len(client.transactionRequests) != 0 {
		t.Fatalf("transaction requests = %#v", client.transactionRequests)
	}
	if result.NextTransactionCursor != "" {
		t.Fatalf("next cursor = %q", result.NextTransactionCursor)
	}
	if result.TransactionsAdded != 2 || !slices.Equal(sink.calls, []string{"account:brokerage", "transaction:credit", "transaction:debit"}) {
		t.Fatalf("result = %#v, calls = %v", result, sink.calls)
	}
	credit, debit := sink.transactions[0], sink.transactions[1]
	if credit.AmountMinorUnits != 2034700 || debit.AmountMinorUnits != -2602 || credit.Currency != "USD" ||
		credit.ProviderItemID != "pi_1" || credit.ProviderAccountID != "brokerage" || credit.Date != "2026-11-27" || credit.Name != "MoneyLink" {
		t.Fatalf("investment transactions = %#v", sink.transactions)
	}
}

func TestPlaidProviderQueriesDateRangeByProduct(t *testing.T) {
	for _, tc := range []struct {
		name         string
		products     []string
		wantIDs      []string
		wantRequests []string
	}{
		{"legacy", nil, []string{"bank"}, []string{"bank"}},
		{"investment", []string{"investments"}, []string{"brokerage"}, []string{"investments"}},
		{"mixed", []string{"transactions", "investments"}, []string{"bank", "brokerage"}, []string{"bank", "investments"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &fakePlaidLinkTokenClient{
				queriedTransactions:    []plaid.Transaction{{TransactionId: "bank"}},
				investmentTransactions: []plaid.InvestmentTransaction{{InvestmentTransactionId: "brokerage"}},
			}
			provider := plaidProvider{client: client}
			rows, err := provider.QueryTransactions(context.Background(), &ProviderItem{
				EncryptedAccessToken: []byte("access-token"), Products: tc.products,
			}, "2026-11-01", "2026-11-30")
			if err != nil {
				t.Fatal(err)
			}
			ids := make([]string, 0, len(rows))
			for _, row := range rows {
				ids = append(ids, row.ProviderTransactionID)
			}
			requests := make([]string, 0, len(client.dateRangeRequests))
			for _, request := range client.dateRangeRequests {
				requests = append(requests, request.product)
				if request.accessToken != "access-token" || request.startDate != "2026-11-01" || request.endDate != "2026-11-30" {
					t.Fatalf("request = %#v", request)
				}
			}
			slices.Sort(requests)
			if !slices.Equal(ids, tc.wantIDs) || !slices.Equal(requests, tc.wantRequests) {
				t.Fatalf("transaction IDs = %v, product requests = %v", ids, requests)
			}
		})
	}
}

func TestPlaidProviderQueryOverlapsBankAndInvestmentFetches(t *testing.T) {
	client := &plaidOverlapClient{fakePlaidLinkTokenClient: fakePlaidLinkTokenClient{
		queriedTransactions:    []plaid.Transaction{{TransactionId: "bank"}},
		investmentTransactions: []plaid.InvestmentTransaction{{InvestmentTransactionId: "brokerage"}},
	}}
	provider := plaidProvider{client: client}
	rows, err := provider.QueryTransactions(context.Background(), &ProviderItem{
		EncryptedAccessToken: []byte("access-token"), Products: []string{"transactions", "investments"},
	}, "2026-11-01", "2026-11-30")
	if err != nil {
		t.Fatalf("query transactions: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %#v", rows)
	}
	if !client.bankSawInvestment() || !client.investmentSawBank() {
		t.Fatalf("bank/investment fetches did not overlap: bank saw investment %t, investment saw bank %t", client.bankSawInvestment(), client.investmentSawBank())
	}
}

type plaidOverlapClient struct {
	fakePlaidLinkTokenClient
	mu                     sync.Mutex
	bankStarted            bool
	investmentStarted      bool
	bankObservedInvestment bool
	investmentObservedBank bool
}

func (c *plaidOverlapClient) SyncTransactions(ctx context.Context, accessToken, cursor string) (plaid.TransactionsSyncResponse, error) {
	c.mu.Lock()
	c.bankStarted = true
	observed := c.investmentStarted
	c.mu.Unlock()
	if !observed {
		time.Sleep(20 * time.Millisecond)
		c.mu.Lock()
		observed = c.investmentStarted
		c.mu.Unlock()
	}
	c.mu.Lock()
	c.bankObservedInvestment = observed
	c.mu.Unlock()
	return c.fakePlaidLinkTokenClient.SyncTransactions(ctx, accessToken, cursor)
}

func (c *plaidOverlapClient) GetTransactions(ctx context.Context, accessToken, startDate, endDate string) ([]plaid.Transaction, error) {
	c.mu.Lock()
	c.bankStarted = true
	observed := c.investmentStarted
	c.mu.Unlock()
	if !observed {
		time.Sleep(20 * time.Millisecond)
		c.mu.Lock()
		observed = c.investmentStarted
		c.mu.Unlock()
	}
	c.mu.Lock()
	c.bankObservedInvestment = observed
	c.mu.Unlock()
	return c.fakePlaidLinkTokenClient.GetTransactions(ctx, accessToken, startDate, endDate)
}

func (c *plaidOverlapClient) GetInvestmentTransactions(ctx context.Context, accessToken, startDate, endDate string) ([]plaid.InvestmentTransaction, error) {
	c.mu.Lock()
	c.investmentStarted = true
	observed := c.bankStarted
	c.mu.Unlock()
	if !observed {
		time.Sleep(20 * time.Millisecond)
		c.mu.Lock()
		observed = c.bankStarted
		c.mu.Unlock()
	}
	c.mu.Lock()
	c.investmentObservedBank = observed
	c.mu.Unlock()
	return c.fakePlaidLinkTokenClient.GetInvestmentTransactions(ctx, accessToken, startDate, endDate)
}

func (c *plaidOverlapClient) bankSawInvestment() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.bankObservedInvestment
}

func (c *plaidOverlapClient) investmentSawBank() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.investmentObservedBank
}

func TestPlaidProviderSyncOverlapsFetchesAndSerializesWrites(t *testing.T) {
	client := &plaidOverlapClient{fakePlaidLinkTokenClient: fakePlaidLinkTokenClient{
		transactionPages: []plaid.TransactionsSyncResponse{{
			Added:      []plaid.Transaction{{TransactionId: "bank", AccountId: "checking", Date: "2026-11-01", Amount: -1}},
			NextCursor: "cursor-next",
			HasMore:    false,
		}},
		investmentTransactions: []plaid.InvestmentTransaction{{InvestmentTransactionId: "investment", AccountId: "brokerage", Date: "2026-11-01", Amount: 1}},
	}}
	provider := plaidProvider{client: client}
	sink := &recordingSyncSink{}
	if _, err := provider.Sync(context.Background(), &ProviderItem{
		ID: "pi_mixed", EncryptedAccessToken: []byte("access-token"), Products: []string{"transactions", "investments"},
	}, sink); err != nil {
		t.Fatalf("sync: %v", err)
	}
	if !client.bankSawInvestment() || !client.investmentSawBank() {
		t.Fatalf("bank/investment sync fetches did not overlap: bank saw investment %t, investment saw bank %t", client.bankSawInvestment(), client.investmentSawBank())
	}
	if !slices.Equal(sink.calls, []string{"transaction:bank", "transaction:investment"}) {
		t.Fatalf("sink calls = %v, want bank writes before investment writes", sink.calls)
	}
}

func TestUpsertTransactionsFallsBackToSingleUpserts(t *testing.T) {
	sink := &recordingSyncSink{}
	transactions := []Transaction{
		{ProviderTransactionID: "tx_1"},
		{ProviderTransactionID: "tx_2"},
	}

	if err := UpsertTransactions(context.Background(), sink, transactions); err != nil {
		t.Fatalf("upsert transactions: %v", err)
	}
	if len(sink.calls) != 2 || sink.calls[0] != "transaction:tx_1" || sink.calls[1] != "transaction:tx_2" {
		t.Fatalf("calls = %#v", sink.calls)
	}
}

func TestPlaidProviderMixedSyncPreservesBankCursor(t *testing.T) {
	currency := nullablePlaidString("USD")
	client := &fakePlaidLinkTokenClient{
		transactionPages: []plaid.TransactionsSyncResponse{
			{
				Added: []plaid.Transaction{
					{AccountId: "acc_1", Amount: 6.25, IsoCurrencyCode: currency, Date: "2026-05-10", Name: "Coffee", TransactionId: "tx_added_1"},
					{AccountId: "acc_1", Amount: 7.25, IsoCurrencyCode: currency, Date: "2026-05-10", Name: "Tea", TransactionId: "tx_added_2"},
				},
				NextCursor: "cursor-1",
				HasMore:    true,
			},
			{
				Modified: []plaid.Transaction{
					{AccountId: "acc_1", Amount: -20, IsoCurrencyCode: currency, Date: "2026-05-11", Name: "Refund", TransactionId: "tx_modified"},
				},
				NextCursor: "cursor-2",
				HasMore:    false,
			},
		},
		investmentTransactions: []plaid.InvestmentTransaction{{InvestmentTransactionId: "dividend", AccountId: "brokerage", Date: "2026-05-11", Amount: -20, IsoCurrencyCode: currency}},
	}
	provider := plaidProvider{
		cfg:    config.ProviderConfig{Fields: map[string]string{"client_id": "client-id", "secret": "secret"}},
		client: client,
	}
	sink := &batchRecordingSyncSink{}

	result, err := provider.Sync(context.Background(), &ProviderItem{
		ID:                   "pi_1",
		EncryptedAccessToken: []byte("access-token"),
		Products:             []string{"transactions", "investments"},
	}, sink)
	if err != nil {
		t.Fatalf("sync: %v", err)
	}

	if len(sink.batches) != 3 || len(sink.batches[0]) != 2 || len(sink.batches[1]) != 1 || len(sink.batches[2]) != 1 {
		t.Fatalf("batch sizes = %#v", sink.batches)
	}
	if sink.batches[0][0].ProviderTransactionID != "tx_added_1" || sink.batches[0][1].ProviderTransactionID != "tx_added_2" ||
		sink.batches[1][0].ProviderTransactionID != "tx_modified" || sink.batches[2][0].ProviderTransactionID != "dividend" {
		t.Fatalf("batches = %#v", sink.batches)
	}
	if len(client.transactionRequests) != 2 || client.transactionRequests[1].cursor != "cursor-1" {
		t.Fatalf("transaction requests = %#v", client.transactionRequests)
	}
	if result.TransactionsAdded != 3 || result.TransactionsModified != 1 || result.NextTransactionCursor != "cursor-2" {
		t.Fatalf("result = %#v", result)
	}
}

func TestPlaidProviderQueryHoldingsMapsAccountsSecuritiesAndHoldings(t *testing.T) {
	acct := plaid.NewInvestmentAccountWithDefaults()
	acct.SetAccountId("acc_inv_1")
	acct.SetName("Brokerage")
	acct.SetOfficialName("Joint Brokerage")
	acct.SetMask("8080")
	acct.SetType(plaid.ACCOUNTTYPE_INVESTMENT)
	acct.SetSubtype(plaid.ACCOUNTSUBTYPE_BROKERAGE)
	bal := plaid.NewInvestmentAccountBalanceWithDefaults()
	bal.SetCurrent(15000.50)
	bal.SetIsoCurrencyCode("USD")
	acct.SetBalances(*bal)

	sec := plaid.NewSecurityWithDefaults()
	sec.SetSecurityId("sec_vti")
	sec.SetIsin("US9229087690")
	sec.SetCusip("922908769")
	sec.SetName("Vanguard Total Stock Market ETF")
	sec.SetTickerSymbol("VTI")
	sec.SetType("etf")
	sec.SetClosePrice(285.50)
	sec.SetClosePriceAsOf("2026-12-18")
	sec.SetIsoCurrencyCode("USD")

	hld := plaid.NewHoldingWithDefaults()
	hld.SetAccountId("acc_inv_1")
	hld.SetSecurityId("sec_vti")
	hld.SetQuantity(10.5)
	hld.SetInstitutionPrice(285.50)
	hld.SetInstitutionValue(2997.75)
	hld.SetCostBasis(2500.00)
	hld.SetIsoCurrencyCode("USD")

	var resp plaid.InvestmentsHoldingsGetResponse
	resp.SetAccounts([]plaid.InvestmentAccount{*acct})
	resp.SetSecurities([]plaid.Security{*sec})
	resp.SetHoldings([]plaid.Holding{*hld})

	client := &fakePlaidLinkTokenClient{holdingsResponse: resp}
	provider := plaidProvider{client: client}

	got, err := provider.QueryHoldings(context.Background(), &ProviderItem{
		ID:                   "plaid:item_1",
		EncryptedAccessToken: []byte("access-token"),
	})
	if err != nil {
		t.Fatalf("query holdings: %v", err)
	}
	if client.holdingsAccessToken != "access-token" {
		t.Fatalf("access token = %q", client.holdingsAccessToken)
	}
	if len(got.Accounts) != 1 || got.Accounts[0].ProviderAccountID != "acc_inv_1" || got.Accounts[0].ProviderItemID != "plaid:item_1" {
		t.Fatalf("accounts = %#v", got.Accounts)
	}
	if len(got.Securities) != 1 {
		t.Fatalf("securities = %#v", got.Securities)
	}
	gotSec := got.Securities[0]
	if gotSec.SecurityID != "sec_vti" || gotSec.Name != "Vanguard Total Stock Market ETF" || gotSec.Type != "etf" || gotSec.ClosePrice != 285.50 || gotSec.Currency != "USD" {
		t.Fatalf("security = %#v", gotSec)
	}
	if gotSec.TickerSymbol == nil || *gotSec.TickerSymbol != "VTI" || gotSec.ISIN == nil || *gotSec.ISIN != "US9229087690" || gotSec.CUSIP == nil || *gotSec.CUSIP != "922908769" || gotSec.SEDOL != nil || gotSec.ClosePriceAsOf == nil || *gotSec.ClosePriceAsOf != "2026-12-18" {
		t.Fatalf("security nullable fields = %#v", gotSec)
	}
	if len(got.Holdings) != 1 {
		t.Fatalf("holdings = %#v", got.Holdings)
	}
	gotHld := got.Holdings[0]
	if gotHld.AccountID != "acc_inv_1" || gotHld.SecurityID != "sec_vti" || gotHld.Quantity != 10.5 || gotHld.InstitutionPrice != 285.50 || gotHld.InstitutionValue != 2997.75 || gotHld.Currency != "USD" {
		t.Fatalf("holding = %#v", gotHld)
	}
	if gotHld.CostBasis == nil || *gotHld.CostBasis != 2500.00 {
		t.Fatalf("holding cost basis = %#v", gotHld.CostBasis)
	}
}

func TestNormalizeInvestmentHoldingsFillsCurrencyAndRejectsUnknownReferences(t *testing.T) {
	accounts := []FinancialAccount{{ProviderAccountID: "acc_1", Currency: "USD"}}
	securities := []InvestmentSecurity{{SecurityID: "sec_1"}}
	holdings := []InvestmentHolding{{AccountID: "acc_1", SecurityID: "sec_1"}}
	if err := normalizeInvestmentHoldings(accounts, securities, holdings); err != nil {
		t.Fatalf("normalize holdings: %v", err)
	}
	if holdings[0].Currency != "USD" {
		t.Fatalf("currency = %q", holdings[0].Currency)
	}

	unknownAccount := []InvestmentHolding{{AccountID: "missing", SecurityID: "sec_1"}}
	if err := normalizeInvestmentHoldings(accounts, securities, unknownAccount); err == nil {
		t.Fatal("expected unknown account error")
	}
	unknownSecurity := []InvestmentHolding{{AccountID: "acc_1", SecurityID: "missing"}}
	if err := normalizeInvestmentHoldings(accounts, securities, unknownSecurity); err == nil {
		t.Fatal("expected unknown security error")
	}
}

func TestPlaidProviderQueryHoldingsRequiresAccessToken(t *testing.T) {
	provider := plaidProvider{client: &fakePlaidLinkTokenClient{}}
	if _, err := provider.QueryHoldings(context.Background(), &ProviderItem{ID: "plaid:item_1"}); err == nil {
		t.Fatal("expected error when access token is missing")
	}
}

type fakePlaidLinkTokenClient struct {
	mu                     sync.Mutex
	request                plaid.LinkTokenCreateRequest
	searchRequest          plaid.InstitutionsSearchRequest
	linkToken              string
	publicToken            string
	exchangeResult         PlaidPublicTokenExchangeResult
	item                   plaid.ItemWithConsentFields
	itemAccessToken        string
	institutions           []plaid.Institution
	accountsAccessToken    string
	accounts               []plaid.AccountBase
	transactionRequests    []plaidTransactionRequest
	transactionPages       []plaid.TransactionsSyncResponse
	queriedTransactions    []plaid.Transaction
	investmentTransactions []plaid.InvestmentTransaction
	dateRangeRequests      []plaidDateRangeRequest
	holdingsAccessToken    string
	holdingsResponse       plaid.InvestmentsHoldingsGetResponse
	holdingsErr            error
	sandboxInstitutionID   string
	sandboxProducts        []plaid.Products
	sandboxPublicToken     string
}

func (c *fakePlaidLinkTokenClient) CreateLinkToken(ctx context.Context, request *plaid.LinkTokenCreateRequest) (string, error) {
	c.request = *request
	return c.linkToken, nil
}

func (c *fakePlaidLinkTokenClient) CreateSandboxPublicToken(ctx context.Context, institutionID string, products []plaid.Products) (string, error) {
	c.sandboxInstitutionID = institutionID
	c.sandboxProducts = products
	return c.sandboxPublicToken, nil
}

func (c *fakePlaidLinkTokenClient) ExchangePublicToken(ctx context.Context, publicToken string) (PlaidPublicTokenExchangeResult, error) {
	c.publicToken = publicToken
	return c.exchangeResult, nil
}

func (c *fakePlaidLinkTokenClient) GetItem(ctx context.Context, accessToken string) (plaid.ItemWithConsentFields, error) {
	c.itemAccessToken = accessToken
	return c.item, nil
}

func (c *fakePlaidLinkTokenClient) SearchInstitutions(ctx context.Context, request *plaid.InstitutionsSearchRequest) ([]plaid.Institution, error) {
	c.searchRequest = *request
	return c.institutions, nil
}

func (c *fakePlaidLinkTokenClient) GetAccounts(ctx context.Context, accessToken string) ([]plaid.AccountBase, error) {
	c.accountsAccessToken = accessToken
	return c.accounts, nil
}

func (c *fakePlaidLinkTokenClient) SyncTransactions(ctx context.Context, accessToken, cursor string) (plaid.TransactionsSyncResponse, error) {
	c.mu.Lock()
	c.transactionRequests = append(c.transactionRequests, plaidTransactionRequest{accessToken: accessToken, cursor: cursor})
	index := len(c.transactionRequests) - 1
	c.mu.Unlock()
	if index >= len(c.transactionPages) {
		return plaid.TransactionsSyncResponse{}, nil
	}
	return c.transactionPages[index], nil
}

func (c *fakePlaidLinkTokenClient) GetTransactions(ctx context.Context, accessToken, startDate, endDate string) ([]plaid.Transaction, error) {
	c.mu.Lock()
	c.dateRangeRequests = append(c.dateRangeRequests, plaidDateRangeRequest{"bank", accessToken, startDate, endDate})
	c.mu.Unlock()
	return c.queriedTransactions, nil
}

func (c *fakePlaidLinkTokenClient) GetInvestmentTransactions(ctx context.Context, accessToken, startDate, endDate string) ([]plaid.InvestmentTransaction, error) {
	c.mu.Lock()
	c.dateRangeRequests = append(c.dateRangeRequests, plaidDateRangeRequest{"investments", accessToken, startDate, endDate})
	c.mu.Unlock()
	return c.investmentTransactions, nil
}

func (c *fakePlaidLinkTokenClient) GetHoldings(ctx context.Context, accessToken string) (plaid.InvestmentsHoldingsGetResponse, error) {
	c.holdingsAccessToken = accessToken
	return c.holdingsResponse, c.holdingsErr
}

func (c *fakePlaidLinkTokenClient) GetLiabilities(ctx context.Context, accessToken string) (plaid.LiabilitiesGetResponse, error) {
	return plaid.LiabilitiesGetResponse{}, nil
}

type plaidTransactionRequest struct {
	accessToken string
	cursor      string
}

type plaidDateRangeRequest struct {
	product, accessToken, startDate, endDate string
}

type recordingSyncSink struct {
	calls        []string
	accounts     []FinancialAccount
	transactions []Transaction
}

type batchRecordingSyncSink struct {
	recordingSyncSink
	batches [][]Transaction
}

func (s *batchRecordingSyncSink) UpsertTransactions(ctx context.Context, transactions []Transaction) error {
	batch := append([]Transaction(nil), transactions...)
	s.calls = append(s.calls, "batch")
	s.batches = append(s.batches, batch)
	s.transactions = append(s.transactions, batch...)
	return nil
}

func (s *recordingSyncSink) UpsertInstitution(ctx context.Context, institution Institution) error {
	return nil
}

func (s *recordingSyncSink) UpsertProviderItem(ctx context.Context, item *ProviderItem) error {
	return nil
}

func (s *recordingSyncSink) UpsertAccount(ctx context.Context, account *FinancialAccount) error {
	s.calls = append(s.calls, "account:"+account.ProviderAccountID)
	s.accounts = append(s.accounts, *account)
	return nil
}

func (s *recordingSyncSink) UpsertTransaction(ctx context.Context, transaction *Transaction) error {
	s.calls = append(s.calls, "transaction:"+transaction.ProviderTransactionID)
	s.transactions = append(s.transactions, *transaction)
	return nil
}

func (s *recordingSyncSink) UpsertRecurring(ctx context.Context, recurring *Recurring) error {
	return nil
}

func (s *recordingSyncSink) MarkTransactionRemoved(ctx context.Context, providerItemID, providerTransactionID string) error {
	s.calls = append(s.calls, "removed:"+providerTransactionID)
	return nil
}
func (s *recordingSyncSink) RecordSyncRun(ctx context.Context, run *SyncRun) error { return nil }
func (s *recordingSyncSink) UpsertSecurity(ctx context.Context, security *InvestmentSecurity) error {
	return nil
}

func (s *recordingSyncSink) UpsertHolding(ctx context.Context, providerItemID string, holding *InvestmentHolding) error {
	return nil
}

func (s *recordingSyncSink) ClearHoldings(ctx context.Context, providerItemID string) error {
	return nil
}

func (s *recordingSyncSink) UpsertLiability(ctx context.Context, providerItemID string, liability *Liability) error {
	return nil
}

func (s *recordingSyncSink) ClearLiabilities(ctx context.Context, providerItemID string) error {
	return nil
}

func nullablePlaidString(value string) plaid.NullableString {
	var nullable plaid.NullableString
	nullable.Set(&value)
	return nullable
}

func nullablePlaidFloat(value float64) plaid.NullableFloat64 {
	var nullable plaid.NullableFloat64
	nullable.Set(&value)
	return nullable
}

func nullablePlaidAccountSubtype(value plaid.AccountSubtype) plaid.NullableAccountSubtype {
	var nullable plaid.NullableAccountSubtype
	nullable.Set(&value)
	return nullable
}
