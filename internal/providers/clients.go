package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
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

type BridgeClientConfig struct {
	ClientID     string
	ClientSecret string
	BaseURL      string
}

type BridgeClient struct {
	ClientID      string
	ClientSecret  string
	BaseURL       string
	HTTPClient    *http.Client
	parsedBaseURL *url.URL
}

func NewBridgeClient(cfg BridgeClientConfig) (BridgeClient, error) {
	if cfg.ClientID == "" || cfg.ClientSecret == "" {
		return BridgeClient{}, fmt.Errorf("bridge client ID and client secret are required")
	}
	baseURL := strings.TrimRight(cfg.BaseURL, "/")
	if baseURL == "" {
		baseURL = "https://api.bridgeapi.io/v3"
	}
	parsedBaseURL, err := url.Parse(baseURL + "/")
	if err != nil {
		return BridgeClient{}, err
	}
	return BridgeClient{
		ClientID:      cfg.ClientID,
		ClientSecret:  cfg.ClientSecret,
		BaseURL:       baseURL,
		HTTPClient:    &http.Client{Timeout: 30 * time.Second},
		parsedBaseURL: parsedBaseURL,
	}, nil
}

func (c BridgeClient) NewRequest(ctx context.Context, method, path, accessToken string, body []byte) (*http.Request, error) {
	baseURL := c.parsedBaseURL
	if baseURL == nil {
		var err error
		baseURL, err = url.Parse(strings.TrimRight(c.BaseURL, "/") + "/")
		if err != nil {
			return nil, err
		}
	}
	relative, err := url.Parse(strings.TrimLeft(path, "/"))
	if err != nil {
		return nil, err
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, baseURL.ResolveReference(relative).String(), reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Bridge-Version", "2025-01-15")
	req.Header.Set("Client-Id", c.ClientID)
	req.Header.Set("Client-Secret", c.ClientSecret)
	if accessToken != "" {
		req.Header.Set("Authorization", "Bearer "+accessToken)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}

func (c BridgeClient) CreateBridgeUser(ctx context.Context, externalUserID string) error {
	return c.doBridgeJSON(ctx, http.MethodPost, "/aggregation/users", "", map[string]string{"external_user_id": externalUserID}, nil)
}

func (c BridgeClient) CreateBridgeAuthToken(ctx context.Context, externalUserID string) (BridgeAuthToken, error) {
	var response struct {
		AccessToken string `json:"access_token"`
		User        struct {
			UUID           string `json:"uuid"`
			ExternalUserID string `json:"external_user_id"`
		} `json:"user"`
	}
	if err := c.doBridgeJSON(ctx, http.MethodPost, "/aggregation/authorization/token", "", map[string]string{"external_user_id": externalUserID}, &response); err != nil {
		return BridgeAuthToken{}, err
	}
	return BridgeAuthToken{
		AccessToken:    response.AccessToken,
		UserUUID:       response.User.UUID,
		ExternalUserID: response.User.ExternalUserID,
	}, nil
}

func (c BridgeClient) CreateBridgeConnectSession(ctx context.Context, accessToken string, request *BridgeConnectSessionRequest) (BridgeConnectSession, error) {
	var response BridgeConnectSession
	if err := c.doBridgeJSON(ctx, http.MethodPost, "/aggregation/connect-sessions", accessToken, request, &response); err != nil {
		return BridgeConnectSession{}, err
	}
	return response, nil
}

func (c BridgeClient) ListBridgeItems(ctx context.Context, accessToken string) ([]BridgeItem, error) {
	var response struct {
		Resources []struct {
			ID           any    `json:"id"`
			ProviderID   any    `json:"provider_id"`
			ProviderName string `json:"provider_name"`
			StatusCode   any    `json:"status_code"`
			Status       any    `json:"status"`
		} `json:"resources"`
	}
	if err := c.doBridgeJSON(ctx, http.MethodGet, "/aggregation/items?limit=50", accessToken, nil, &response); err != nil {
		return nil, err
	}
	items := make([]BridgeItem, 0, len(response.Resources))
	for _, resource := range response.Resources {
		status := bridgeStringID(resource.StatusCode)
		if status == "" {
			status = bridgeStringID(resource.Status)
		}
		items = append(items, BridgeItem{
			ID:           bridgeStringID(resource.ID),
			ProviderID:   bridgeStringID(resource.ProviderID),
			ProviderName: resource.ProviderName,
			Status:       status,
		})
	}
	return items, nil
}

func (c BridgeClient) ListBridgeAccounts(ctx context.Context, accessToken, itemID string) ([]BridgeAccount, error) {
	path := "/aggregation/accounts?limit=500"
	if itemID != "" {
		path += "&item_id=" + url.QueryEscape(itemID)
	}
	var response struct {
		Resources []struct {
			ID           any     `json:"id"`
			ItemID       any     `json:"item_id"`
			Name         string  `json:"name"`
			Type         string  `json:"type"`
			Balance      float64 `json:"balance"`
			Currency     string  `json:"currency_code"`
			DataAccess   string  `json:"data_access"`
			UpdatedAt    string  `json:"updated_at"`
			ProviderID   any     `json:"provider_id"`
			ProviderName string  `json:"provider_name"`
		} `json:"resources"`
	}
	if err := c.doBridgeJSON(ctx, http.MethodGet, path, accessToken, nil, &response); err != nil {
		return nil, err
	}
	accounts := make([]BridgeAccount, 0, len(response.Resources))
	for i := range response.Resources {
		resource := &response.Resources[i]
		accounts = append(accounts, BridgeAccount{
			ID:           bridgeStringID(resource.ID),
			ItemID:       bridgeStringID(resource.ItemID),
			Name:         resource.Name,
			Type:         resource.Type,
			Balance:      resource.Balance,
			Currency:     resource.Currency,
			DataAccess:   resource.DataAccess,
			UpdatedAt:    resource.UpdatedAt,
			ProviderID:   bridgeStringID(resource.ProviderID),
			ProviderName: resource.ProviderName,
		})
	}
	return accounts, nil
}

func (c BridgeClient) ListBridgeTransactions(ctx context.Context, accessToken, since string) ([]BridgeSyncTransaction, error) {
	path := "/aggregation/transactions?limit=500"
	if since != "" {
		path += "&since=" + url.QueryEscape(since)
	}
	var response struct {
		Resources []struct {
			ID                  any     `json:"id"`
			AccountID           any     `json:"account_id"`
			Date                string  `json:"date"`
			UpdatedAt           string  `json:"updated_at"`
			Amount              float64 `json:"amount"`
			CleanDescription    string  `json:"clean_description"`
			ProviderDescription string  `json:"provider_description"`
			Currency            string  `json:"currency_code"`
			Deleted             bool    `json:"deleted"`
			Future              bool    `json:"future"`
		} `json:"resources"`
	}
	if err := c.doBridgeJSON(ctx, http.MethodGet, path, accessToken, nil, &response); err != nil {
		return nil, err
	}
	transactions := make([]BridgeSyncTransaction, 0, len(response.Resources))
	for i := range response.Resources {
		resource := &response.Resources[i]
		description := resource.CleanDescription
		if description == "" {
			description = resource.ProviderDescription
		}
		transactions = append(transactions, BridgeSyncTransaction{
			ID:          bridgeStringID(resource.ID),
			AccountID:   bridgeStringID(resource.AccountID),
			Date:        resource.Date,
			UpdatedAt:   resource.UpdatedAt,
			Amount:      resource.Amount,
			Description: description,
			Currency:    resource.Currency,
			Deleted:     resource.Deleted,
			Future:      resource.Future,
		})
	}
	return transactions, nil
}

func (c BridgeClient) doBridgeJSON(ctx context.Context, method, path, accessToken string, input, output any) error {
	var body []byte
	if input != nil {
		var err error
		body, err = json.Marshal(input)
		if err != nil {
			return err
		}
	}
	req, err := c.NewRequest(ctx, method, path, accessToken, body)
	if err != nil {
		return err
	}
	return c.doBridge(req, output)
}

func (c BridgeClient) doBridge(req *http.Request, output any) error {
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		return ProviderAPIError{
			Provider:   "bridge",
			StatusCode: resp.StatusCode,
			Code:       resp.Status,
			Message:    string(body),
		}
	}
	if output == nil {
		_, err := io.Copy(io.Discard, resp.Body)
		return err
	}
	return json.NewDecoder(resp.Body).Decode(output)
}
