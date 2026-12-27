// Package core defines the domain types shared across store, CLI, and
// provider layers: accounts, transactions, categories, budgets, rules,
// and money formatting helpers.
package core

import (
	"crypto/rand"
	"encoding/base32"
	"fmt"
	"strconv"
	"strings"
	"sync"
)

type Money struct {
	MinorUnits int64  `json:"-"`
	Currency   string `json:"currency"`
}

func FormatMinorUnits(minorUnits int64, currency string) string {
	negative := minorUnits < 0
	u := uint64(minorUnits)
	if negative {
		u = -u
	}
	var arr [24]byte
	buf := arr[:0]
	if negative {
		buf = append(buf, '-')
	}
	var dig [20]byte
	db := strconv.AppendUint(dig[:0], u, 10)
	switch len(db) {
	case 1:
		buf = append(buf, '0', '.', '0', db[0])
	case 2:
		buf = append(buf, '0', '.', db[0], db[1])
	default:
		whole := len(db) - 2
		buf = append(buf, db[:whole]...)
		buf = append(buf, '.')
		buf = append(buf, db[whole:]...)
	}
	return string(buf)
}

func ParseUnsignedDecimalMinorUnits(input string) (int64, error) {
	if unsignedDecimalFastPath(input) {
		return parseUnsignedDecimalMinorUnitsNormalized(input)
	}
	normalized := strings.ReplaceAll(strings.TrimSpace(input), ",", "")
	return parseUnsignedDecimalMinorUnitsNormalized(normalized)
}

func unsignedDecimalFastPath(input string) bool {
	for i := 0; i < len(input); i++ {
		c := input[i]
		if c == ',' || c <= ' ' || c >= 0x80 {
			return false
		}
	}
	return true
}

func parseUnsignedDecimalMinorUnitsNormalized(normalized string) (int64, error) {
	if normalized == "" {
		return 0, fmt.Errorf("amount is required")
	}
	if normalized[0] == '+' || normalized[0] == '-' {
		return 0, fmt.Errorf("amount must be unsigned")
	}

	whole, frac, _ := strings.Cut(normalized, ".")
	if !onlyDigits(whole) {
		return 0, fmt.Errorf("amount must contain only digits, thousands separators, and one decimal point")
	}
	if len(frac) > 2 || !onlyDigits(frac) {
		return 0, fmt.Errorf("amount must use at most two decimal places")
	}
	wholeUnits := int64(0)
	if whole != "" {
		var err error
		wholeUnits, err = strconv.ParseInt(whole, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("amount is too large")
		}
	}
	fractionUnits := int64(0)
	switch len(frac) {
	case 1:
		fractionUnits = int64(frac[0]-'0') * 10
	case 2:
		fractionUnits = int64(frac[0]-'0')*10 + int64(frac[1]-'0')
	}
	return wholeUnits*100 + fractionUnits, nil
}

func SignedManualBalance(accountType string, unsignedMinorUnits int64) (signedMinorUnits int64, position string, err error) {
	switch accountType {
	case "credit", "loan", "other_liability":
		return -unsignedMinorUnits, "decreases", nil
	case "depository", "investment", "property", "vehicle", "other_asset":
		return unsignedMinorUnits, "increases", nil
	default:
		return 0, "", fmt.Errorf("unsupported manual account type %q", accountType)
	}
}

const (
	localIDEntropyBytes      = 16
	localIDsPerEntropyFill   = 256
	localIDEntropyBufferSize = localIDEntropyBytes * localIDsPerEntropyFill
)

type localIDEntropyBuffer struct {
	data   [localIDEntropyBufferSize]byte
	cursor int
}

var localIDEntropyPool = sync.Pool{
	New: func() any {
		return &localIDEntropyBuffer{cursor: localIDEntropyBufferSize}
	},
}

func readLocalIDEntropy(raw *[localIDEntropyBytes]byte) error {
	entropy, ok := localIDEntropyPool.Get().(*localIDEntropyBuffer)
	if !ok {
		entropy = &localIDEntropyBuffer{cursor: localIDEntropyBufferSize}
	}
	if entropy.cursor == len(entropy.data) {
		if _, err := rand.Read(entropy.data[:]); err != nil {
			return err
		}
		entropy.cursor = 0
	}
	copy(raw[:], entropy.data[entropy.cursor:entropy.cursor+localIDEntropyBytes])
	entropy.cursor += localIDEntropyBytes
	localIDEntropyPool.Put(entropy)
	return nil
}

var lowerBase32 = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

func NewLocalID(prefix string) (string, error) {
	var raw [localIDEntropyBytes]byte
	if err := readLocalIDEntropy(&raw); err != nil {
		return "", err
	}
	encodedLen := lowerBase32.EncodedLen(len(raw))
	if len(prefix)+encodedLen <= 64 {
		var buf [64]byte
		copy(buf[:], prefix)
		lowerBase32.Encode(buf[len(prefix):], raw[:])
		return string(buf[:len(prefix)+encodedLen]), nil
	}
	return prefix + lowerBase32.EncodeToString(raw[:]), nil
}

func onlyDigits(value string) bool {
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

type CashflowPeriod struct {
	Period        string `json:"period"`
	Income        string `json:"income"`
	IncomeMinor   int64  `json:"-"`
	Expenses      string `json:"expenses"`
	ExpensesMinor int64  `json:"-"`
	Net           string `json:"net"`
	NetMinor      int64  `json:"-"`
	Currency      string `json:"currency"`
}

type NetWorth struct {
	Total          string `json:"total"`
	TotalMinor     int64  `json:"-"`
	Currency       string `json:"currency"`
	AssetCount     int    `json:"asset_count"`
	LiabilityCount int    `json:"liability_count"`
	UpdatedAt      string `json:"updated_at,omitempty"`
}

type Source struct {
	Kind                   string  `json:"kind"`
	Provider               *string `json:"provider"`
	ProviderItemID         *string `json:"provider_item_id"`
	ProviderExternalItemID *string `json:"provider_external_item_id"`
	InstitutionID          *string `json:"institution_id"`
	ProviderAccountID      *string `json:"provider_account_id"`
	ProviderTransactionID  *string `json:"provider_transaction_id"`
	ImportSourceID         *string `json:"import_source_id"`
	ImportBatchID          *string `json:"import_batch_id"`
}

type Account struct {
	ID                         string  `json:"id"`
	DisplayName                string  `json:"display_name"`
	Name                       string  `json:"name,omitempty"`
	OfficialName               string  `json:"official_name,omitempty"`
	Alias                      string  `json:"alias,omitempty"`
	Mask                       string  `json:"mask,omitempty"`
	InstitutionID              string  `json:"institution_id,omitempty"`
	Type                       string  `json:"type"`
	Subtype                    string  `json:"subtype,omitempty"`
	CurrentBalanceMinorUnits   int64   `json:"-"`
	CurrentBalance             string  `json:"current_balance"`
	AvailableBalanceMinorUnits *int64  `json:"-"`
	AvailableBalance           *string `json:"available_balance,omitempty"`
	AvailableCreditMinorUnits  *int64  `json:"-"`
	AvailableCredit            *string `json:"available_credit,omitempty"`
	Currency                   string  `json:"currency"`
	Source                     Source  `json:"source"`
	Hidden                     bool    `json:"hidden,omitempty"`
	UpdatedAt                  string  `json:"updated_at,omitempty"`
}

type Transaction struct {
	ID                     string   `json:"id"`
	AccountID              string   `json:"account_id"`
	AccountName            string   `json:"account_name,omitempty"`
	Date                   string   `json:"date"`
	AuthorizedDate         *string  `json:"authorized_date,omitempty"`
	Datetime               *string  `json:"datetime,omitempty"`
	AuthorizedDatetime     *string  `json:"authorized_datetime,omitempty"`
	AmountMinorUnits       int64    `json:"-"`
	Amount                 string   `json:"amount"`
	Name                   string   `json:"name"`
	MerchantName           string   `json:"merchant_name,omitempty"`
	CategoryID             *string  `json:"category_id"`
	CategoryName           *string  `json:"category_name"`
	CategorySource         string   `json:"category_source"`
	ProviderCategory       *string  `json:"provider_category,omitempty"`
	ProviderSubcategory    *string  `json:"provider_subcategory,omitempty"`
	Pending                bool     `json:"pending"`
	Removed                bool     `json:"removed,omitempty"`
	Currency               string   `json:"currency"`
	Source                 Source   `json:"source"`
	NeedsReview            bool     `json:"needs_review"`
	Note                   *string  `json:"note"`
	TagIDs                 []string `json:"tag_ids"`
	Tags                   []Tag    `json:"tags"`
	RecurringTransactionID *string  `json:"recurring_transaction_id,omitempty"`
	LastChangedAt          string   `json:"last_changed_at,omitempty"`
}

type Category struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	GroupName *string `json:"group_name,omitempty"`
	Hidden    bool    `json:"hidden,omitempty"`
	UpdatedAt string  `json:"updated_at,omitempty"`
}

type Tag struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

type InvestmentHolding struct {
	ID               string   `json:"id"`
	AccountID        string   `json:"account_id"`
	SecurityID       string   `json:"security_id"`
	Quantity         float64  `json:"quantity"`
	InstitutionPrice float64  `json:"institution_price"`
	InstitutionValue float64  `json:"institution_value"`
	CostBasis        *float64 `json:"cost_basis,omitempty"`
	Currency         string   `json:"currency"`
	UpdatedAt        string   `json:"updated_at,omitempty"`
}

type InvestmentSecurity struct {
	ID             string  `json:"id"`
	SecurityID     string  `json:"security_id"`
	ISIN           *string `json:"isin,omitempty"`
	CUSIP          *string `json:"cusip,omitempty"`
	SEDOL          *string `json:"sedol,omitempty"`
	Name           string  `json:"name"`
	TickerSymbol   *string `json:"ticker_symbol,omitempty"`
	Type           string  `json:"type"`
	ClosePrice     float64 `json:"close_price"`
	ClosePriceAsOf *string `json:"close_price_as_of,omitempty"`
	Currency       string  `json:"currency"`
	UpdatedAt      string  `json:"updated_at,omitempty"`
}

type Liability struct {
	ID                 string   `json:"id"`
	AccountID          string   `json:"account_id"`
	Type               string   `json:"type"`
	CurrentBalance     float64  `json:"current_balance"`
	OriginalBalance    *float64 `json:"original_balance,omitempty"`
	Currency           string   `json:"currency"`
	Name               string   `json:"name"`
	LastPaymentDate    *string  `json:"last_payment_date,omitempty"`
	LastPaymentAmount  *float64 `json:"last_payment_amount,omitempty"`
	NextPaymentDueDate *string  `json:"next_payment_due_date,omitempty"`
	APR                *float64 `json:"apr,omitempty"`
	UpdatedAt          string   `json:"updated_at,omitempty"`
}

type Recurring struct {
	ID                      string  `json:"id"`
	AccountID               string  `json:"account_id"`
	MerchantName            string  `json:"merchant_name"`
	AverageAmount           string  `json:"average_amount"`
	AverageAmountMinorUnits int64   `json:"-"`
	Currency                string  `json:"currency"`
	Frequency               string  `json:"frequency"`
	NextDate                *string `json:"next_date"`
	Source                  Source  `json:"source"`
	UpdatedAt               string  `json:"updated_at,omitempty"`
}

type Budget struct {
	ID         string           `json:"id"`
	Name       string           `json:"name"`
	Currency   string           `json:"currency"`
	Period     string           `json:"period"`
	StartDate  string           `json:"start_date"`
	EndDate    string           `json:"end_date"`
	Categories []BudgetCategory `json:"categories,omitempty"`
	CreatedAt  string           `json:"created_at,omitempty"`
	UpdatedAt  string           `json:"updated_at,omitempty"`
}

type BudgetCategory struct {
	ID              string  `json:"id"`
	BudgetID        string  `json:"budget_id"`
	CategoryID      *string `json:"category_id"`
	Name            string  `json:"name"`
	LimitMinorUnits int64   `json:"-"`
	Limit           string  `json:"limit"`
	Currency        string  `json:"currency"`
	CreatedAt       string  `json:"created_at,omitempty"`
	UpdatedAt       string  `json:"updated_at,omitempty"`
}

type Rule struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	ConditionField string `json:"condition_field"`
	ConditionOp    string `json:"condition_op"`
	ConditionValue string `json:"condition_value"`
	ActionType     string `json:"action_type"`
	ActionValue    string `json:"action_value"`
	Priority       int    `json:"priority"`
	Enabled        bool   `json:"enabled"`
	CreatedAt      string `json:"created_at,omitempty"`
	UpdatedAt      string `json:"updated_at,omitempty"`
}

type ApplyRulesResult struct {
	TransactionsUpdated int `json:"transactions_updated"`
}
