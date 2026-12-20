// Package providers defines the interface for financial data providers and
// ships a Plaid adapter. Provider adapters sync institutions, accounts,
// transactions, holdings, and liabilities into the local store.
package providers

import (
	"context"
	"fmt"
	"strings"

	"github.com/thedavidweng/money/internal/config"

	"github.com/thedavidweng/money/internal/core"
)

// Type aliases: these types are defined in core and re-exported here
// so that provider adapters can use them without importing core directly.
// The store package imports core directly — it no longer imports providers.
type (
	Institution        = core.Institution
	ProviderItem       = core.ProviderItem
	FinancialAccount   = core.FinancialAccount
	Transaction        = core.ProviderTransaction
	Recurring          = core.ProviderRecurring
	SyncRun            = core.SyncRun
	SyncResult         = core.SyncResult
	InvestmentHolding  = core.InvestmentHolding
	InvestmentSecurity = core.InvestmentSecurity
	Liability          = core.Liability
	SyncSink           = core.SyncSink
)

// requiredCredentialsDiagnostic centralizes the missing-credential diagnostic every
// provider reports for its required config fields.
func requiredCredentialsDiagnostic(cfg config.ProviderConfig, provider string, fields ...string) []ConfigDiagnostic {
	for _, field := range fields {
		if cfg.Fields == nil || cfg.Fields[field] == "" {
			return []ConfigDiagnostic{{
				Code:     "PROVIDER_CREDENTIALS_MISSING",
				Message:  provider + " credentials are missing.",
				Severity: "warn",
			}}
		}
	}
	return nil
}

// providerListField parses a comma-separated provider config field into trimmed values.
func providerListField(cfg config.ProviderConfig, name string) []string {
	value := cfg.Fields[name]
	if value == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	values := make([]string, 0, len(parts))
	for _, part := range parts {
		values = append(values, strings.TrimSpace(part))
	}
	return values
}

func linkProductsOrConfig(requestValues []string, cfg config.ProviderConfig, name string) []string {
	if len(requestValues) > 0 {
		return requestValues
	}
	return providerListField(cfg, name)
}

type Provider interface {
	Name() string
	ValidateConfig(ctx context.Context) []ConfigDiagnostic
	SearchInstitutions(ctx context.Context, query string) ([]Institution, error)
	CreateLinkSession(ctx context.Context, request *LinkRequest) (LinkSession, error)
	ExchangeLinkToken(ctx context.Context, session *LinkSession, callback *LinkCallback) (LinkedItem, error)
	Sync(ctx context.Context, item *ProviderItem, sink SyncSink) (SyncResult, error)
}

// TransactionQuerier is an optional interface for providers that support
// querying transactions by date range without syncing.
type TransactionQuerier interface {
	QueryTransactions(ctx context.Context, item *ProviderItem, startDate, endDate string) ([]Transaction, error)
}

// HoldingQuerier is an optional interface for providers that support
// querying investment holdings.
type HoldingQuerier interface {
	QueryHoldings(ctx context.Context, item *ProviderItem) (InvestmentHoldings, error)
}

// LiabilityQuerier is an optional interface for providers that support
// querying liabilities.
type LiabilityQuerier interface {
	QueryLiabilities(ctx context.Context, item ProviderItem) (Liabilities, error)
}

// ExistingItemLister is an optional interface for providers that can import
// already-authorized connections directly without starting a new link session.
type ExistingItemLister interface {
	ListExistingItems(ctx context.Context) ([]LinkedItem, error)
}

type InvestmentHoldings struct {
	Accounts   []FinancialAccount   `json:"accounts"`
	Holdings   []InvestmentHolding  `json:"holdings"`
	Securities []InvestmentSecurity `json:"securities"`
}

func normalizeInvestmentHoldings(accounts []FinancialAccount, securities []InvestmentSecurity, holdings []InvestmentHolding) error {
	accountCurrencies := map[string]string{}
	for i := range accounts {
		account := &accounts[i]
		if account.ProviderAccountID == "" {
			return fmt.Errorf("investment holdings response contains an account without a provider account ID")
		}
		if account.Currency == "" {
			return fmt.Errorf("investment account %q is missing a currency", account.ProviderAccountID)
		}
		accountCurrencies[account.ProviderAccountID] = account.Currency
	}
	securityCurrencies := map[string]string{}
	for i := range securities {
		security := &securities[i]
		if security.SecurityID == "" {
			return fmt.Errorf("investment holdings response contains a security without a security ID")
		}
		securityCurrencies[security.SecurityID] = security.Currency
	}
	for i := range holdings {
		holding := &holdings[i]
		accountCurrency, ok := accountCurrencies[holding.AccountID]
		if holding.AccountID == "" || !ok {
			return fmt.Errorf("investment holding references unknown account %q", holding.AccountID)
		}
		if holding.SecurityID != "" {
			if _, ok := securityCurrencies[holding.SecurityID]; !ok {
				return fmt.Errorf("investment holding references unknown security %q", holding.SecurityID)
			}
		}
		if holding.Currency == "" {
			holding.Currency = securityCurrencies[holding.SecurityID]
		}
		if holding.Currency == "" {
			holding.Currency = accountCurrency
		}
	}
	return nil
}

type Liabilities struct {
	Accounts    []FinancialAccount `json:"accounts"`
	Liabilities []Liability        `json:"liabilities"`
}

type ConfigDiagnostic struct {
	Code     string `json:"code"`
	Message  string `json:"message"`
	Severity string `json:"severity"`
}

type LinkRequest struct {
	Institution                 Institution
	Products                    []string
	CountryCodes                []string
	RedirectURI                 string
	State                       string
	AdditionalConsentedProducts []string
	RequiredIfSupportedProducts []string
	OptionalProducts            []string
}

type SandboxPublicTokenRequest struct {
	InstitutionID string
	Products      []string
}

type SandboxPublicTokenCreator interface {
	CreateSandboxPublicToken(ctx context.Context, request SandboxPublicTokenRequest) (string, error)
}

type LinkSession struct {
	Provider                string   `json:"provider"`
	URL                     string   `json:"url,omitempty"`
	LinkToken               string   `json:"link_token,omitempty"`
	State                   string   `json:"state"`
	Products                []string `json:"products,omitempty"`
	ProviderAccessToken     string   `json:"-"`
	ExistingProviderItemIDs []string `json:"-"`
}

type LinkCallback struct {
	PublicToken string
	State       string
	Status      string
	Metadata    LinkMetadata
	Error       LinkError
}

type LinkMetadata struct {
	Institution   LinkInstitutionMetadata `json:"institution"`
	Accounts      []LinkAccountMetadata   `json:"accounts"`
	RequestID     string                  `json:"request_id"`
	LinkSessionID string                  `json:"link_session_id"`
}

type LinkError struct {
	Type           string `json:"error_type"`
	Code           string `json:"error_code"`
	Message        string `json:"error_message"`
	DisplayMessage string `json:"display_message"`
}

type LinkInstitutionMetadata struct {
	ID   string `json:"institution_id"`
	Name string `json:"name"`
}

type LinkAccountMetadata struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Mask    string `json:"mask"`
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
}

type LinkedItem struct {
	Institution  Institution
	ProviderItem ProviderItem
}
