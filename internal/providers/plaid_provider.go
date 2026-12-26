package providers

import (
	"context"
	"fmt"
	"slices"
	"time"

	plaid "github.com/plaid/plaid-go/v49/legacy"

	"github.com/thedavidweng/money/internal/config"
)

type plaidClient interface {
	CreateLinkToken(ctx context.Context, request *plaid.LinkTokenCreateRequest) (string, error)
	CreateSandboxPublicToken(ctx context.Context, institutionID string, products []plaid.Products) (string, error)
	ExchangePublicToken(ctx context.Context, publicToken string) (PlaidPublicTokenExchangeResult, error)
	GetItem(ctx context.Context, accessToken string) (plaid.ItemWithConsentFields, error)
	SearchInstitutions(ctx context.Context, request *plaid.InstitutionsSearchRequest) ([]plaid.Institution, error)
	GetAccounts(ctx context.Context, accessToken string) ([]plaid.AccountBase, error)
	SyncTransactions(ctx context.Context, accessToken, cursor string) (plaid.TransactionsSyncResponse, error)
	GetTransactions(ctx context.Context, accessToken, startDate, endDate string) ([]plaid.Transaction, error)
	GetInvestmentTransactions(ctx context.Context, accessToken, startDate, endDate string) ([]plaid.InvestmentTransaction, error)
	GetHoldings(ctx context.Context, accessToken string) (plaid.InvestmentsHoldingsGetResponse, error)
	GetLiabilities(ctx context.Context, accessToken string) (plaid.LiabilitiesGetResponse, error)
}

type PlaidPublicTokenExchangeResult struct {
	AccessToken string
	ItemID      string
}

type plaidProvider struct {
	cfg    config.ProviderConfig
	client plaidClient
}

var _ HoldingQuerier = plaidProvider{}

func newPlaidProvider(cfg config.ProviderConfig) plaidProvider {
	return plaidProvider{cfg: cfg}
}

func (p plaidProvider) Name() string {
	return "plaid"
}

func (p plaidProvider) ValidateConfig(ctx context.Context) []ConfigDiagnostic {
	return requiredCredentialsDiagnostic(p.cfg, "plaid", "client_id", "secret")
}

func (p plaidProvider) SearchInstitutions(ctx context.Context, query string) ([]Institution, error) {
	client, err := p.plaidClient()
	if err != nil {
		return nil, err
	}
	countries, err := plaidCountryCodes(providerListField(p.cfg, "country_codes"))
	if err != nil {
		return nil, err
	}
	products, err := plaidLinkProducts(providerListField(p.cfg, "products"))
	if err != nil {
		return nil, err
	}
	request := plaid.NewInstitutionsSearchRequest(query, countries)
	request.SetProducts(products)
	plaidInstitutions, err := client.SearchInstitutions(ctx, request)
	if err != nil {
		return nil, err
	}
	institutions := make([]Institution, 0, len(plaidInstitutions))
	for i := range plaidInstitutions {
		institution := &plaidInstitutions[i]
		institutions = append(institutions, Institution{
			ID:                    providerScopedID("plaid", institution.GetInstitutionId()),
			Name:                  institution.GetName(),
			Provider:              "plaid",
			ProviderInstitutionID: institution.GetInstitutionId(),
		})
	}
	return institutions, nil
}

func (p plaidProvider) CreateLinkSession(ctx context.Context, request *LinkRequest) (LinkSession, error) {
	client, err := p.plaidClient()
	if err != nil {
		return LinkSession{}, err
	}
	products := linkProductsOrConfig(request.Products, p.cfg, "products")
	linkTokenRequest, err := BuildPlaidLinkTokenCreateRequest(&PlaidLinkTokenRequestConfig{
		ClientName:                  "money",
		Language:                    "en",
		ClientUserID:                request.State,
		Products:                    products,
		CountryCodes:                linkProductsOrConfig(request.CountryCodes, p.cfg, "country_codes"),
		RedirectURI:                 request.RedirectURI,
		InstitutionID:               request.Institution.ProviderInstitutionID,
		AdditionalConsentedProducts: linkProductsOrConfig(request.AdditionalConsentedProducts, p.cfg, "additional_consented_products"),
		RequiredIfSupportedProducts: linkProductsOrConfig(request.RequiredIfSupportedProducts, p.cfg, "required_if_supported_products"),
		OptionalProducts:            linkProductsOrConfig(request.OptionalProducts, p.cfg, "optional_products"),
	})
	if err != nil {
		return LinkSession{}, err
	}
	linkToken, err := client.CreateLinkToken(ctx, &linkTokenRequest)
	if err != nil {
		return LinkSession{}, err
	}
	return LinkSession{Provider: "plaid", LinkToken: linkToken, State: request.State, Products: products}, nil
}

func (p plaidProvider) CreateSandboxPublicToken(ctx context.Context, request SandboxPublicTokenRequest) (string, error) {
	client, err := p.plaidClient()
	if err != nil {
		return "", err
	}
	products, err := plaidLinkProducts(request.Products)
	if err != nil {
		return "", err
	}
	if len(products) == 0 {
		return "", fmt.Errorf("at least one Plaid Sandbox product is required")
	}
	return client.CreateSandboxPublicToken(ctx, request.InstitutionID, products)
}

func (p plaidProvider) ExchangeLinkToken(ctx context.Context, session *LinkSession, callback *LinkCallback) (LinkedItem, error) {
	if callback.State != session.State {
		return LinkedItem{}, fmt.Errorf("plaid Link callback state does not match session state")
	}
	if callback.PublicToken == "" {
		return LinkedItem{}, fmt.Errorf("plaid Link callback public token is required")
	}
	if callback.Metadata.Institution.ID == "" || callback.Metadata.Institution.Name == "" {
		return LinkedItem{}, fmt.Errorf("plaid Link callback institution metadata is required")
	}
	client, err := p.plaidClient()
	if err != nil {
		return LinkedItem{}, err
	}
	exchanged, err := client.ExchangePublicToken(ctx, callback.PublicToken)
	if err != nil {
		return LinkedItem{}, err
	}
	plaidItem, err := client.GetItem(ctx, exchanged.AccessToken)
	if err != nil {
		return LinkedItem{}, err
	}
	institutionID := providerScopedID("plaid", callback.Metadata.Institution.ID)
	return LinkedItem{
		Institution: Institution{
			ID:                    institutionID,
			Name:                  callback.Metadata.Institution.Name,
			Provider:              "plaid",
			ProviderInstitutionID: callback.Metadata.Institution.ID,
		},
		ProviderItem: ProviderItem{
			ID:                     providerScopedID("plaid", exchanged.ItemID),
			Provider:               "plaid",
			InstitutionID:          institutionID,
			ProviderExternalItemID: exchanged.ItemID,
			EncryptedAccessToken:   []byte(exchanged.AccessToken),
			ExternalUserID:         session.State,
			Status:                 "active",
			Products:               plaidItemProductNames(&plaidItem, linkProductsOrConfig(session.Products, p.cfg, "products")),
		},
	}, nil
}

type plaidInvestmentFetch struct {
	activity []Transaction
	err      error
}

func (p plaidProvider) QueryTransactions(ctx context.Context, item *ProviderItem, startDate, endDate string) ([]Transaction, error) {
	client, err := p.plaidClient()
	if err != nil {
		return nil, err
	}
	accessToken := string(item.EncryptedAccessToken)
	if accessToken == "" {
		return nil, fmt.Errorf("plaid access token is required")
	}
	investments := slices.Contains(item.Products, "investments")
	queryBank := !investments || slices.Contains(item.Products, "transactions")
	if !queryBank || !investments {
		var transactions []Transaction
		if queryBank {
			plaidTxs, err := client.GetTransactions(ctx, accessToken, startDate, endDate)
			if err != nil {
				return nil, err
			}
			transactions = make([]Transaction, 0, len(plaidTxs))
			for i := range plaidTxs {
				transactions = append(transactions, mapPlaidSDKTransaction(item.ID, &plaidTxs[i]))
			}
			return transactions, nil
		}
		return queryPlaidInvestmentTransactions(ctx, client, item, startDate, endDate)
	}

	investmentResults := make(chan plaidInvestmentFetch, 1)
	fetchCtx, cancelFetch := context.WithCancel(ctx)
	defer cancelFetch()
	go func() {
		activity, err := queryPlaidInvestmentTransactions(fetchCtx, client, item, startDate, endDate)
		investmentResults <- plaidInvestmentFetch{activity: activity, err: err}
	}()
	plaidTxs, bankErr := client.GetTransactions(ctx, accessToken, startDate, endDate)
	if bankErr != nil {
		return nil, bankErr
	}
	fetched := <-investmentResults
	if fetched.err != nil {
		return nil, fetched.err
	}
	transactions := make([]Transaction, 0, len(plaidTxs)+len(fetched.activity))
	for i := range plaidTxs {
		transactions = append(transactions, mapPlaidSDKTransaction(item.ID, &plaidTxs[i]))
	}
	return append(transactions, fetched.activity...), nil
}

func queryPlaidInvestmentTransactions(ctx context.Context, client plaidClient, item *ProviderItem, startDate, endDate string) ([]Transaction, error) {
	activity, err := client.GetInvestmentTransactions(ctx, string(item.EncryptedAccessToken), startDate, endDate)
	if err != nil {
		return nil, fmt.Errorf("plaid investment transactions: %w", err)
	}
	transactions := make([]Transaction, 0, len(activity))
	for i := range activity {
		transaction := &activity[i]
		transactions = append(transactions, MapPlaidTransaction(&PlaidTransaction{
			ProviderItemID:        item.ID,
			ProviderTransactionID: transaction.GetInvestmentTransactionId(),
			ProviderAccountID:     transaction.GetAccountId(),
			Date:                  transaction.GetDate(),
			Amount:                transaction.GetAmount(),
			Name:                  transaction.GetName(),
			Currency:              plaidCurrency(transaction.GetIsoCurrencyCode(), transaction.GetUnofficialCurrencyCode()),
		}))
	}
	return transactions, nil
}

func (p plaidProvider) QueryHoldings(ctx context.Context, item *ProviderItem) (InvestmentHoldings, error) {
	client, err := p.plaidClient()
	if err != nil {
		return InvestmentHoldings{}, err
	}
	accessToken := string(item.EncryptedAccessToken)
	if accessToken == "" {
		return InvestmentHoldings{}, fmt.Errorf("plaid access token is required")
	}
	response, err := client.GetHoldings(ctx, accessToken)
	if err != nil {
		return InvestmentHoldings{}, err
	}
	plaidAccounts := response.GetAccounts()
	accounts := make([]FinancialAccount, 0, len(plaidAccounts))
	for i := range plaidAccounts {
		accounts = append(accounts, mapPlaidSDKInvestmentAccount(item.ID, &plaidAccounts[i]))
	}
	plaidSecurities := response.GetSecurities()
	securities := make([]InvestmentSecurity, 0, len(plaidSecurities))
	for i := range plaidSecurities {
		securities = append(securities, mapPlaidSDKSecurity(&plaidSecurities[i]))
	}
	plaidHoldings := response.GetHoldings()
	holdings := make([]InvestmentHolding, 0, len(plaidHoldings))
	for i := range plaidHoldings {
		holdings = append(holdings, mapPlaidSDKHolding(&plaidHoldings[i]))
	}
	if err := normalizeInvestmentHoldings(accounts, securities, holdings); err != nil {
		return InvestmentHoldings{}, err
	}
	return InvestmentHoldings{
		Accounts:   accounts,
		Holdings:   holdings,
		Securities: securities,
	}, nil
}

func (p plaidProvider) Sync(ctx context.Context, item *ProviderItem, sink SyncSink) (SyncResult, error) {
	client, err := p.plaidClient()
	if err != nil {
		return SyncResult{}, err
	}
	accessToken := string(item.EncryptedAccessToken)
	if accessToken == "" {
		return SyncResult{}, fmt.Errorf("plaid access token is required")
	}
	result := SyncResult{Provider: "plaid", ProviderItemID: item.ID}
	accounts, err := client.GetAccounts(ctx, accessToken)
	if err != nil {
		return SyncResult{}, err
	}
	for i := range accounts {
		acct := mapPlaidSDKAccount(item.ID, &accounts[i])
		if err := sink.UpsertAccount(ctx, &acct); err != nil {
			return SyncResult{}, err
		}
		result.AccountsSeen++
	}
	syncBank := len(item.Products) == 0 || slices.Contains(item.Products, "transactions")
	syncInvestments := slices.Contains(item.Products, "investments")
	var investmentResults <-chan plaidInvestmentFetch
	cancelInvestment := context.CancelFunc(func() {})
	if syncBank && syncInvestments {
		fetchCtx, cancel := context.WithCancel(ctx)
		cancelInvestment = cancel
		results := make(chan plaidInvestmentFetch, 1)
		investmentResults = results
		now := time.Now()
		startDate := now.AddDate(-2, 0, 0).Format(time.DateOnly)
		endDate := now.Format(time.DateOnly)
		go func() {
			activity, err := queryPlaidInvestmentTransactions(fetchCtx, client, item, startDate, endDate)
			results <- plaidInvestmentFetch{activity: activity, err: err}
		}()
	}
	defer cancelInvestment()
	if syncBank {
		if err := syncPlaidBankTransactions(ctx, client, item, sink, &result); err != nil {
			return SyncResult{}, err
		}
	}
	if syncInvestments {
		var activity []Transaction
		var err error
		if investmentResults != nil {
			fetched := <-investmentResults
			activity, err = fetched.activity, fetched.err
		} else {
			now := time.Now()
			activity, err = queryPlaidInvestmentTransactions(ctx, client, item, now.AddDate(-2, 0, 0).Format(time.DateOnly), now.Format(time.DateOnly))
		}
		if err != nil {
			return SyncResult{}, err
		}
		if err := UpsertTransactions(ctx, sink, activity); err != nil {
			return SyncResult{}, fmt.Errorf("upsert plaid investment transactions: %w", err)
		}
		result.TransactionsAdded += len(activity)
	}
	return result, nil
}

func syncPlaidBankTransactions(ctx context.Context, client plaidClient, item *ProviderItem, sink SyncSink, result *SyncResult) error {
	accessToken := string(item.EncryptedAccessToken)
	cursor := item.TransactionCursor
	for {
		page, err := client.SyncTransactions(ctx, accessToken, cursor)
		if err != nil {
			return err
		}
		added := page.GetAdded()
		modified := page.GetModified()
		transactions := mapPlaidSyncPageTransactions(item.ID, added, modified)
		if err := UpsertTransactions(ctx, sink, transactions); err != nil {
			return err
		}
		result.TransactionsAdded += len(added)
		result.TransactionsModified += len(modified)
		for _, removed := range page.GetRemoved() {
			if err := sink.MarkTransactionRemoved(ctx, item.ID, removed.GetTransactionId()); err != nil {
				return err
			}
			result.TransactionsRemoved++
		}
		cursor = page.GetNextCursor()
		if !page.GetHasMore() {
			result.NextTransactionCursor = cursor
			return nil
		}
	}
}

func mapPlaidSyncPageTransactions(providerItemID string, added, modified []plaid.Transaction) []Transaction {
	transactions := make([]Transaction, 0, len(added)+len(modified))
	for i := range added {
		transactions = append(transactions, mapPlaidSDKTransaction(providerItemID, &added[i]))
	}
	for i := range modified {
		transactions = append(transactions, mapPlaidSDKTransaction(providerItemID, &modified[i]))
	}
	return transactions
}

func (p plaidProvider) plaidClient() (plaidClient, error) {
	if p.client != nil {
		return p.client, nil
	}
	return NewPlaidClient(PlaidClientConfig{
		ClientID:    p.cfg.Fields["client_id"],
		Secret:      p.cfg.Fields["secret"],
		Environment: p.cfg.Fields["environment"],
	})
}

func plaidItemProductNames(item *plaid.ItemWithConsentFields, fallback []string) []string {
	var products []plaid.Products
	if item != nil {
		if item.Products != nil {
			products = *item.Products
		} else {
			products = item.BilledProducts
		}
	}
	if len(products) == 0 {
		return append([]string(nil), fallback...)
	}
	names := make([]string, 0, len(products))
	seen := map[string]bool{}
	for _, product := range products {
		name := string(product)
		if name != "" && !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return append([]string(nil), fallback...)
	}
	return names
}

func providerScopedID(provider, externalID string) string {
	return provider + ":" + externalID
}

func mapPlaidSDKAccount(providerItemID string, account *plaid.AccountBase) FinancialAccount {
	balances := account.GetBalances()
	return MapPlaidAccount(&PlaidAccount{
		ProviderItemID:    providerItemID,
		ProviderAccountID: account.GetAccountId(),
		Name:              account.GetName(),
		OfficialName:      account.GetOfficialName(),
		Mask:              account.GetMask(),
		Type:              string(account.GetType()),
		Subtype:           string(account.GetSubtype()),
		CurrentBalance:    balances.GetCurrent(),
		AvailableBalance:  plaidNullableFloat(balances.GetAvailableOk()),
		AvailableCredit:   plaidNullableFloat(balances.GetLimitOk()),
		Currency:          plaidCurrency(balances.GetIsoCurrencyCode(), balances.GetUnofficialCurrencyCode()),
	})
}

func mapPlaidSDKInvestmentAccount(providerItemID string, account *plaid.InvestmentAccount) FinancialAccount {
	balances := account.GetBalances()
	return MapPlaidAccount(&PlaidAccount{
		ProviderItemID:    providerItemID,
		ProviderAccountID: account.GetAccountId(),
		Name:              account.GetName(),
		OfficialName:      account.GetOfficialName(),
		Mask:              account.GetMask(),
		Type:              string(account.GetType()),
		Subtype:           string(account.GetSubtype()),
		CurrentBalance:    balances.GetCurrent(),
		AvailableBalance:  plaidNullableFloat(balances.GetAvailableOk()),
		AvailableCredit:   plaidNullableFloat(balances.GetLimitOk()),
		Currency:          plaidCurrency(balances.GetIsoCurrencyCode(), balances.GetUnofficialCurrencyCode()),
	})
}

func mapPlaidSDKTransaction(providerItemID string, transaction *plaid.Transaction) Transaction {
	category, subcategory := plaidCategories(transaction.Category)
	return MapPlaidTransaction(&PlaidTransaction{
		ProviderItemID:        providerItemID,
		ProviderTransactionID: transaction.GetTransactionId(),
		ProviderAccountID:     transaction.GetAccountId(),
		Date:                  transaction.GetDate(),
		AuthorizedDate:        plaidNullableString(transaction.GetAuthorizedDateOk()),
		Amount:                transaction.GetAmount(),
		Name:                  transaction.GetName(),
		MerchantName:          transaction.GetMerchantName(),
		Currency:              plaidCurrency(transaction.GetIsoCurrencyCode(), transaction.GetUnofficialCurrencyCode()),
		Pending:               transaction.GetPending(),
		ProviderCategory:      category,
		ProviderSubcategory:   subcategory,
	})
}

func mapPlaidSDKSecurity(security *plaid.Security) InvestmentSecurity {
	return InvestmentSecurity{
		SecurityID:     security.GetSecurityId(),
		ISIN:           plaidNullableString(security.GetIsinOk()),
		CUSIP:          plaidNullableString(security.GetCusipOk()),
		SEDOL:          plaidNullableString(security.GetSedolOk()),
		Name:           security.GetName(),
		TickerSymbol:   plaidNullableString(security.GetTickerSymbolOk()),
		Type:           security.GetType(),
		ClosePrice:     security.GetClosePrice(),
		ClosePriceAsOf: plaidNullableString(security.GetClosePriceAsOfOk()),
		Currency:       plaidCurrency(security.GetIsoCurrencyCode(), security.GetUnofficialCurrencyCode()),
	}
}

func mapPlaidSDKHolding(holding *plaid.Holding) InvestmentHolding {
	return InvestmentHolding{
		AccountID:        holding.GetAccountId(),
		SecurityID:       holding.GetSecurityId(),
		Quantity:         holding.GetQuantity(),
		InstitutionPrice: holding.GetInstitutionPrice(),
		InstitutionValue: holding.GetInstitutionValue(),
		CostBasis:        plaidNullableFloat(holding.GetCostBasisOk()),
		Currency:         plaidCurrency(holding.GetIsoCurrencyCode(), holding.GetUnofficialCurrencyCode()),
	}
}

func plaidNullableFloat(value *float64, ok bool) *float64 {
	if !ok {
		return nil
	}
	return value
}

func plaidNullableString(value *string, ok bool) *string {
	if !ok {
		return nil
	}
	return value
}

func plaidCurrency(iso, unofficial string) string {
	if iso != "" {
		return iso
	}
	return unofficial
}

func plaidCategories(categories []string) (category, subcategory *string) {
	if len(categories) == 0 {
		return nil, nil
	}
	first := categories[0]
	category = &first
	if len(categories) > 1 {
		subcategory = &categories[len(categories)-1]
	}
	return category, subcategory
}
