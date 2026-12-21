package providers

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	plaid "github.com/plaid/plaid-go/v49/legacy"
)

type PlaidClientConfig struct {
	ClientID    string
	Secret      string
	Environment string
}

type PlaidClient struct {
	APIClient     *plaid.APIClient
	Configuration *plaid.Configuration
}

func NewPlaidClient(cfg PlaidClientConfig) (PlaidClient, error) {
	if cfg.ClientID == "" || cfg.Secret == "" {
		return PlaidClient{}, fmt.Errorf("plaid client ID and secret are required")
	}

	configuration := plaid.NewConfiguration()
	configuration.AddDefaultHeader("PLAID-CLIENT-ID", cfg.ClientID)
	configuration.AddDefaultHeader("PLAID-SECRET", cfg.Secret)

	switch strings.ToLower(cfg.Environment) {
	case "", "sandbox":
		configuration.UseEnvironment(plaid.Sandbox)
	case "production":
		configuration.UseEnvironment(plaid.Production)
	default:
		return PlaidClient{}, fmt.Errorf("unsupported Plaid environment %q", cfg.Environment)
	}

	configuration.HTTPClient = &http.Client{Timeout: 30 * time.Second}

	return PlaidClient{
		APIClient:     plaid.NewAPIClient(configuration),
		Configuration: configuration,
	}, nil
}

func wrapPlaidError(httpResponse *http.Response, err error) error {
	if httpResponse != nil {
		return ProviderAPIError{
			Provider:   "plaid",
			StatusCode: httpResponse.StatusCode,
			Code:       httpResponse.Status,
			Message:    err.Error(),
		}
	}
	return err
}

func (c PlaidClient) CreateLinkToken(ctx context.Context, request *plaid.LinkTokenCreateRequest) (string, error) {
	response, httpResponse, err := c.APIClient.PlaidApi.LinkTokenCreate(ctx).LinkTokenCreateRequest(*request).Execute()
	if err != nil {
		return "", wrapPlaidError(httpResponse, err)
	}
	return response.GetLinkToken(), nil
}

func (c PlaidClient) CreateSandboxPublicToken(ctx context.Context, institutionID string, products []plaid.Products) (string, error) {
	request := plaid.NewSandboxPublicTokenCreateRequest(institutionID, products)
	response, httpResponse, err := c.APIClient.PlaidApi.SandboxPublicTokenCreate(ctx).SandboxPublicTokenCreateRequest(*request).Execute()
	if err != nil {
		return "", wrapPlaidError(httpResponse, err)
	}
	return response.GetPublicToken(), nil
}

func (c PlaidClient) ExchangePublicToken(ctx context.Context, publicToken string) (PlaidPublicTokenExchangeResult, error) {
	request := plaid.NewItemPublicTokenExchangeRequest(publicToken)
	response, httpResponse, err := c.APIClient.PlaidApi.ItemPublicTokenExchange(ctx).ItemPublicTokenExchangeRequest(*request).Execute()
	if err != nil {
		return PlaidPublicTokenExchangeResult{}, wrapPlaidError(httpResponse, err)
	}
	return PlaidPublicTokenExchangeResult{
		AccessToken: response.GetAccessToken(),
		ItemID:      response.GetItemId(),
	}, nil
}

func (c PlaidClient) GetItem(ctx context.Context, accessToken string) (plaid.ItemWithConsentFields, error) {
	request := plaid.NewItemGetRequest(accessToken)
	response, httpResponse, err := c.APIClient.PlaidApi.ItemGet(ctx).ItemGetRequest(*request).Execute()
	if err != nil {
		return plaid.ItemWithConsentFields{}, wrapPlaidError(httpResponse, err)
	}
	return response.GetItem(), nil
}

func (c PlaidClient) SearchInstitutions(ctx context.Context, request *plaid.InstitutionsSearchRequest) ([]plaid.Institution, error) {
	response, httpResponse, err := c.APIClient.PlaidApi.InstitutionsSearch(ctx).InstitutionsSearchRequest(*request).Execute()
	if err != nil {
		return nil, wrapPlaidError(httpResponse, err)
	}
	return response.GetInstitutions(), nil
}

func (c PlaidClient) GetAccounts(ctx context.Context, accessToken string) ([]plaid.AccountBase, error) {
	request := plaid.NewAccountsGetRequest(accessToken)
	response, httpResponse, err := c.APIClient.PlaidApi.AccountsGet(ctx).AccountsGetRequest(*request).Execute()
	if err != nil {
		return nil, wrapPlaidError(httpResponse, err)
	}
	return response.GetAccounts(), nil
}

func (c PlaidClient) SyncTransactions(ctx context.Context, accessToken, cursor string) (plaid.TransactionsSyncResponse, error) {
	request := plaid.NewTransactionsSyncRequest(accessToken)
	if cursor != "" {
		request.SetCursor(cursor)
	}
	response, httpResponse, err := c.APIClient.PlaidApi.TransactionsSync(ctx).TransactionsSyncRequest(*request).Execute()
	if err != nil {
		return plaid.TransactionsSyncResponse{}, wrapPlaidError(httpResponse, err)
	}
	return response, nil
}

func (c PlaidClient) GetTransactions(ctx context.Context, accessToken, startDate, endDate string) ([]plaid.Transaction, error) {
	request := plaid.NewTransactionsGetRequest(accessToken, startDate, endDate)
	var all []plaid.Transaction
	offset := int32(0)
	for {
		request.Options = &plaid.TransactionsGetRequestOptions{
			Offset: new(offset),
			Count:  plaid.PtrInt32(500),
		}
		response, httpResponse, err := c.APIClient.PlaidApi.TransactionsGet(ctx).TransactionsGetRequest(*request).Execute()
		if err != nil {
			return nil, wrapPlaidError(httpResponse, err)
		}
		page := response.GetTransactions()
		if len(page) == 0 {
			break
		}
		all = append(all, page...)
		if len(all) >= int(response.GetTotalTransactions()) {
			break
		}
		offset = int32(len(all))
	}
	return all, nil
}

func (c PlaidClient) GetInvestmentTransactions(ctx context.Context, accessToken, startDate, endDate string) ([]plaid.InvestmentTransaction, error) {
	request := plaid.NewInvestmentsTransactionsGetRequest(accessToken, startDate, endDate)
	request.Options = plaid.NewInvestmentsTransactionsGetRequestOptions()
	request.Options.SetCount(500)
	var transactions []plaid.InvestmentTransaction
	for {
		request.Options.SetOffset(int32(len(transactions)))
		response, httpResponse, err := c.APIClient.PlaidApi.InvestmentsTransactionsGet(ctx).InvestmentsTransactionsGetRequest(*request).Execute()
		if err != nil {
			return nil, wrapPlaidError(httpResponse, err)
		}
		page := response.GetInvestmentTransactions()
		transactions = append(transactions, page...)
		if len(transactions) >= int(response.GetTotalInvestmentTransactions()) {
			return transactions, nil
		}
		if len(page) == 0 {
			return nil, fmt.Errorf("plaid investment transaction pagination stalled at offset %d", len(transactions))
		}
	}
}

func (c PlaidClient) GetHoldings(ctx context.Context, accessToken string) (plaid.InvestmentsHoldingsGetResponse, error) {
	request := plaid.NewInvestmentsHoldingsGetRequest(accessToken)
	response, httpResponse, err := c.APIClient.PlaidApi.InvestmentsHoldingsGet(ctx).InvestmentsHoldingsGetRequest(*request).Execute()
	if err != nil {
		return plaid.InvestmentsHoldingsGetResponse{}, wrapPlaidError(httpResponse, err)
	}
	return response, nil
}

func (c PlaidClient) GetLiabilities(ctx context.Context, accessToken string) (plaid.LiabilitiesGetResponse, error) {
	request := plaid.NewLiabilitiesGetRequest(accessToken)
	response, httpResponse, err := c.APIClient.PlaidApi.LiabilitiesGet(ctx).LiabilitiesGetRequest(*request).Execute()
	if err != nil {
		return plaid.LiabilitiesGetResponse{}, wrapPlaidError(httpResponse, err)
	}
	return response, nil
}
