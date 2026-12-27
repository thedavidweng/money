package providers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const defaultSnapTradeBaseURL = "https://api.snaptrade.com"

type SnapTradeClientConfig struct {
	ClientID    string
	ConsumerKey string
	UserID      string
	UserSecret  string
	BaseURL     string
	HTTPClient  *http.Client
	Now         func() time.Time
	Sleep       func(context.Context, time.Duration) error
}

type SnapTradeClient struct {
	clientID          string
	consumerKey       string
	userID            string
	userSecret        string
	escapedClientID   string
	escapedUserID     string
	escapedUserSecret string
	baseURL           string
	httpClient        *http.Client
	hmacInnerPad      [sha256.BlockSize]byte
	hmacOuterPad      [sha256.BlockSize]byte
	now               func() time.Time
	sleep             func(context.Context, time.Duration) error
}

func NewSnapTradeClient(cfg *SnapTradeClientConfig) (*SnapTradeClient, error) {
	if strings.TrimSpace(cfg.ClientID) == "" || strings.TrimSpace(cfg.ConsumerKey) == "" {
		return nil, fmt.Errorf("snaptrade client ID and consumer key are required")
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		baseURL = defaultSnapTradeBaseURL
	}
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	sleep := cfg.Sleep
	if sleep == nil {
		sleep = sleepWithContext
	}
	clientID := strings.TrimSpace(cfg.ClientID)
	consumerKey := strings.TrimSpace(cfg.ConsumerKey)
	userID := strings.TrimSpace(cfg.UserID)
	userSecret := strings.TrimSpace(cfg.UserSecret)
	hmacInnerPad, hmacOuterPad := snapTradeHMACKeyPads([]byte(consumerKey))
	return &SnapTradeClient{
		clientID:          clientID,
		consumerKey:       consumerKey,
		userID:            userID,
		userSecret:        userSecret,
		escapedClientID:   url.QueryEscape(clientID),
		escapedUserID:     url.QueryEscape(userID),
		escapedUserSecret: url.QueryEscape(userSecret),
		baseURL:           baseURL,
		httpClient:        httpClient,
		hmacInnerPad:      hmacInnerPad,
		hmacOuterPad:      hmacOuterPad,
		now:               now,
		sleep:             sleep,
	}, nil
}

type SnapTradeAuthorization struct {
	ID            string
	Name          string
	Type          string
	Disabled      bool
	BrokerageID   string
	BrokerageName string
	BrokerageSlug string
}

type SnapTradeAccount struct {
	ID                               string
	ConnectionID                     string
	Kind                             string
	DisplayName                      string
	Status                           string
	MaskedAccountNumber              string
	RawType                          string
	NetValue                         float64
	Currency                         string
	TransactionsInitialSyncCompleted *bool
	TransactionsLastSuccessfulSync   string
}

type SnapTradeTransaction struct {
	ID          string
	Type        string
	Date        string
	Description string
	Amount      float64
	Price       float64
	Units       float64
	Fee         float64
	FXRate      float64
	Currency    string
	Symbol      string
}

type SnapTradePosition struct {
	SecurityID     string
	Symbol         string
	Name           string
	Type           string
	Units          float64
	Price          float64
	CostBasis      *float64
	Currency       string
	Multiplier     float64
	CashEquivalent bool
}

type SnapTradeLoginRequest struct {
	Broker         string `json:"broker,omitempty"`
	ConnectionType string `json:"connectionType,omitempty"`
	CustomRedirect string `json:"customRedirect,omitempty"`
}

func (c *SnapTradeClient) ListAuthorizations(ctx context.Context) ([]SnapTradeAuthorization, error) {
	var raw []struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Type      string `json:"type"`
		Disabled  bool   `json:"disabled"`
		Brokerage struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			DisplayName string `json:"display_name"`
			Slug        string `json:"slug"`
		} `json:"brokerage"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/authorizations", nil, nil, &raw); err != nil {
		return nil, err
	}
	result := make([]SnapTradeAuthorization, 0, len(raw))
	for _, item := range raw {
		name := item.Brokerage.DisplayName
		if name == "" {
			name = item.Brokerage.Name
		}
		if name == "" {
			name = item.Name
		}
		result = append(result, SnapTradeAuthorization{
			ID:            item.ID,
			Name:          item.Name,
			Type:          item.Type,
			Disabled:      item.Disabled,
			BrokerageID:   item.Brokerage.ID,
			BrokerageName: name,
			BrokerageSlug: item.Brokerage.Slug,
		})
	}
	return result, nil
}

func (c *SnapTradeClient) CreateLoginURL(ctx context.Context, req SnapTradeLoginRequest) (string, error) {
	var resp struct {
		RedirectURI string `json:"redirectURI"`
	}
	var body any
	if req.Broker != "" || req.ConnectionType != "" || req.CustomRedirect != "" {
		body = req
	}
	if err := c.doJSON(ctx, http.MethodPost, "/snapTrade/login", nil, body, &resp); err != nil {
		return "", err
	}
	if resp.RedirectURI == "" {
		return "", fmt.Errorf("snaptrade login did not return a redirect URI")
	}
	return resp.RedirectURI, nil
}

func (c *SnapTradeClient) ListAccounts(ctx context.Context) ([]SnapTradeAccount, error) {
	var resp struct {
		Results []struct {
			ID                  string `json:"id"`
			ConnectionID        string `json:"connection_id"`
			Kind                string `json:"kind"`
			DisplayName         string `json:"display_name"`
			Status              string `json:"status"`
			MaskedAccountNumber string `json:"masked_account_number"`
			RawType             string `json:"raw_type"`
			NetValue            *struct {
				Amount   float64 `json:"amount"`
				Currency string  `json:"currency"`
			} `json:"net_value"`
			SyncStatus *struct {
				Transactions *struct {
					InitialSyncCompleted *bool   `json:"initial_sync_completed"`
					LastSuccessfulSync   *string `json:"last_successful_sync"`
				} `json:"transactions"`
			} `json:"sync_status"`
		} `json:"results"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/accounts/all", nil, nil, &resp); err != nil {
		return nil, err
	}
	accounts := make([]SnapTradeAccount, 0, len(resp.Results))
	for i := range resp.Results {
		item := &resp.Results[i]
		var netVal float64
		currency := "USD"
		if item.NetValue != nil {
			netVal = item.NetValue.Amount
			if item.NetValue.Currency != "" {
				currency = item.NetValue.Currency
			}
		}
		account := SnapTradeAccount{
			ID:                  item.ID,
			ConnectionID:        item.ConnectionID,
			Kind:                item.Kind,
			DisplayName:         item.DisplayName,
			Status:              item.Status,
			MaskedAccountNumber: item.MaskedAccountNumber,
			RawType:             item.RawType,
			NetValue:            netVal,
			Currency:            currency,
		}
		if item.SyncStatus != nil && item.SyncStatus.Transactions != nil {
			account.TransactionsInitialSyncCompleted = item.SyncStatus.Transactions.InitialSyncCompleted
			if item.SyncStatus.Transactions.LastSuccessfulSync != nil {
				account.TransactionsLastSuccessfulSync = *item.SyncStatus.Transactions.LastSuccessfulSync
			}
		}
		accounts = append(accounts, account)
	}
	return accounts, nil
}

func (c *SnapTradeClient) ListTransactions(ctx context.Context, accountID, startDate, endDate string) ([]SnapTradeTransaction, error) {
	const pageSize = 1000
	var all []SnapTradeTransaction
	for offset := 0; ; {
		params := [][2]string{
			{"limit", strconv.Itoa(pageSize)},
			{"offset", strconv.Itoa(offset)},
		}
		if startDate != "" {
			params = append(params, [2]string{"startDate", startDate})
		}
		if endDate != "" {
			params = append(params, [2]string{"endDate", endDate})
		}
		var resp struct {
			Data []struct {
				TransactionID string  `json:"transaction_id"`
				Type          string  `json:"type"`
				Date          string  `json:"date"`
				Description   string  `json:"description"`
				Amount        string  `json:"amount"`
				Price         *string `json:"price"`
				Units         string  `json:"units"`
				Fee           string  `json:"fee"`
				FXRate        *string `json:"fx_rate"`
				PricedIn      *struct {
					Code string `json:"code"`
				} `json:"priced_in"`
				Instrument *struct {
					Symbol string `json:"symbol"`
				} `json:"instrument"`
			} `json:"data"`
			Pagination struct {
				Offset int `json:"offset"`
				Limit  int `json:"limit"`
				Total  int `json:"total"`
			} `json:"pagination"`
		}
		path := "/accounts/" + url.PathEscape(accountID) + "/transactions"
		if err := c.doJSON(ctx, http.MethodGet, path, params, nil, &resp); err != nil {
			return nil, err
		}
		for i := range resp.Data {
			item := &resp.Data[i]
			amount, err := parseSnapTradeDecimal(item.Amount)
			if err != nil {
				return nil, fmt.Errorf("parse snaptrade transaction amount %q: %w", item.Amount, err)
			}
			price, err := parseOptionalSnapTradeDecimal(item.Price)
			if err != nil {
				return nil, fmt.Errorf("parse snaptrade transaction price %q: %w", valueOrEmpty(item.Price), err)
			}
			units, err := parseSnapTradeDecimal(item.Units)
			if err != nil {
				return nil, fmt.Errorf("parse snaptrade transaction units %q: %w", item.Units, err)
			}
			fee, err := parseSnapTradeDecimal(item.Fee)
			if err != nil {
				return nil, fmt.Errorf("parse snaptrade transaction fee %q: %w", item.Fee, err)
			}
			fxRate, err := parseOptionalSnapTradeDecimal(item.FXRate)
			if err != nil {
				return nil, fmt.Errorf("parse snaptrade transaction fx_rate %q: %w", valueOrEmpty(item.FXRate), err)
			}
			currency := ""
			if item.PricedIn != nil {
				currency = item.PricedIn.Code
			}
			symbol := ""
			if item.Instrument != nil {
				symbol = item.Instrument.Symbol
			}
			all = append(all, SnapTradeTransaction{
				ID:          item.TransactionID,
				Type:        item.Type,
				Date:        item.Date,
				Description: item.Description,
				Amount:      amount,
				Price:       price,
				Units:       units,
				Fee:         fee,
				FXRate:      fxRate,
				Currency:    currency,
				Symbol:      symbol,
			})
		}
		if len(resp.Data) == 0 || offset+len(resp.Data) >= resp.Pagination.Total {
			return all, nil
		}
		offset += len(resp.Data)
	}
}

func (c *SnapTradeClient) ListPositions(ctx context.Context, accountID string) ([]SnapTradePosition, error) {
	var resp struct {
		Results []struct {
			Instrument struct {
				ID          string  `json:"id"`
				Kind        string  `json:"kind"`
				Code        string  `json:"code"`
				Symbol      string  `json:"symbol"`
				RawSymbol   string  `json:"raw_symbol"`
				Description string  `json:"description"`
				Currency    string  `json:"currency"`
				Multiplier  *string `json:"multiplier"`
			} `json:"instrument"`
			Units          string  `json:"units"`
			Price          string  `json:"price"`
			CostBasis      *string `json:"cost_basis"`
			Currency       string  `json:"currency"`
			CashEquivalent bool    `json:"cash_equivalent"`
		} `json:"results"`
	}
	path := "/accounts/" + url.PathEscape(accountID) + "/positions/all"
	if err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &resp); err != nil {
		return nil, err
	}
	positions := make([]SnapTradePosition, 0, len(resp.Results))
	for i := range resp.Results {
		item := &resp.Results[i]
		units, err := parseSnapTradeDecimal(item.Units)
		if err != nil {
			return nil, fmt.Errorf("parse snaptrade position units %q: %w", item.Units, err)
		}
		price, err := parseSnapTradeDecimal(item.Price)
		if err != nil {
			return nil, fmt.Errorf("parse snaptrade position price %q: %w", item.Price, err)
		}
		var costBasis *float64
		if item.CostBasis != nil && strings.TrimSpace(*item.CostBasis) != "" {
			val, err := parseSnapTradeDecimal(*item.CostBasis)
			if err != nil {
				return nil, fmt.Errorf("parse snaptrade position cost_basis %q: %w", *item.CostBasis, err)
			}
			costBasis = &val
		}
		multiplier := 1.0
		if item.Instrument.Multiplier != nil && strings.TrimSpace(*item.Instrument.Multiplier) != "" {
			multiplier, err = parseSnapTradeDecimal(*item.Instrument.Multiplier)
			if err != nil {
				return nil, fmt.Errorf("parse snaptrade instrument multiplier %q: %w", *item.Instrument.Multiplier, err)
			}
		}
		symbol := item.Instrument.Symbol
		if symbol == "" {
			symbol = item.Instrument.RawSymbol
		}
		if symbol == "" {
			symbol = item.Instrument.Code
		}
		name := item.Instrument.Description
		if name == "" {
			name = symbol
		}
		currency := item.Currency
		if currency == "" {
			currency = item.Instrument.Currency
		}
		if currency == "" {
			currency = item.Instrument.Code
		}
		securityID := item.Instrument.ID
		if securityID == "" && item.Instrument.Kind == "cash" && item.Instrument.Code != "" {
			securityID = "snaptrade:cash:" + item.Instrument.Code
		}
		positions = append(positions, SnapTradePosition{
			SecurityID:     securityID,
			Symbol:         symbol,
			Name:           name,
			Type:           item.Instrument.Kind,
			Units:          units,
			Price:          price,
			CostBasis:      costBasis,
			Currency:       currency,
			Multiplier:     multiplier,
			CashEquivalent: item.CashEquivalent,
		})
	}
	return positions, nil
}

func (c *SnapTradeClient) doJSON(ctx context.Context, method, path string, extraQuery [][2]string, body, out any) error {
	const maxAttempts = 4
	var bodyBytes []byte
	if body != nil {
		var err error
		bodyBytes, err = marshalCanonicalJSON(body)
		if err != nil {
			return err
		}
	}

	escapedClientID := c.escapedClientID
	if escapedClientID == "" {
		escapedClientID = url.QueryEscape(c.clientID)
	}
	escapedUserID := c.escapedUserID
	if escapedUserID == "" {
		escapedUserID = url.QueryEscape(c.userID)
	}
	escapedUserSecret := c.escapedUserSecret
	if escapedUserSecret == "" {
		escapedUserSecret = url.QueryEscape(c.userSecret)
	}
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		timestamp := strconv.FormatInt(c.now().Unix(), 10)
		querySize := len("clientId=&timestamp=") + len(escapedClientID) + len(timestamp) + len(extraQuery)*8
		includeUser := c.userID != "" && c.userSecret != ""
		if includeUser {
			querySize += len("&userId=&userSecret=") + len(escapedUserID) + len(escapedUserSecret)
		}
		for _, kv := range extraQuery {
			querySize += len(kv[0]) + len(kv[1])
		}
		var query strings.Builder
		query.Grow(querySize)
		query.WriteString("clientId=")
		query.WriteString(escapedClientID)
		query.WriteString("&timestamp=")
		query.WriteString(timestamp)
		if includeUser {
			query.WriteString("&userId=")
			query.WriteString(escapedUserID)
			query.WriteString("&userSecret=")
			query.WriteString(escapedUserSecret)
		}
		for _, kv := range extraQuery {
			query.WriteByte('&')
			query.WriteString(url.QueryEscape(kv[0]))
			query.WriteByte('=')
			query.WriteString(url.QueryEscape(kv[1]))
		}
		rawQuery := query.String()

		signature, err := signSnapTradeRequestWithPads(&c.hmacInnerPad, &c.hmacOuterPad, body, path, rawQuery)
		if err != nil {
			return err
		}

		var bodyReader io.Reader
		if len(bodyBytes) > 0 {
			bodyReader = bytes.NewReader(bodyBytes)
		}
		req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path+"?"+rawQuery, bodyReader)
		if err != nil {
			return err
		}
		req.Header.Set("Signature", signature)
		if len(bodyBytes) > 0 {
			req.Header.Set("Content-Type", "application/json")
		}

		resp, err := c.httpClient.Do(req)
		if err != nil {
			return redactedSnapTradeNetworkError{message: redactSnapTradeSecrets(err.Error(), c.userSecret, c.consumerKey), err: err}
		}
		retry := resp.StatusCode == http.StatusTooManyRequests && attempt < maxAttempts
		failed := resp.StatusCode < 200 || resp.StatusCode >= 300
		if retry || failed {
			payload, readErr := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if readErr != nil {
				return readErr
			}
			if retry {
				wait := snapTradeRetryAfter(resp.Header.Get("Retry-After"), payload)
				if err := c.sleep(ctx, wait); err != nil {
					return err
				}
				continue
			}
			return ProviderAPIError{
				Provider:   "snaptrade",
				StatusCode: resp.StatusCode,
				Code:       resp.Status,
				Message:    redactSnapTradeSecrets(strings.TrimSpace(string(payload)), c.userSecret, c.consumerKey, req.Header.Get("Signature")),
			}
		}
		if out == nil {
			_, copyErr := io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if copyErr != nil {
				return copyErr
			}
			return nil
		}
		decoder := json.NewDecoder(resp.Body)
		decodeErr := decoder.Decode(out)
		if decodeErr == nil {
			decodeErr = validateSnapTradeJSONEnd(decoder, resp.Body)
		}
		_ = resp.Body.Close()
		if decodeErr != nil {
			return fmt.Errorf("decode snaptrade response for %s: %w", path, decodeErr)
		}
		return nil
	}
	return fmt.Errorf("snaptrade request to %s exceeded retry attempts", path)
}

type redactedSnapTradeNetworkError struct {
	message string
	err     error
}

func (e redactedSnapTradeNetworkError) Error() string { return e.message }
func (e redactedSnapTradeNetworkError) Unwrap() error { return e.err }

func (e redactedSnapTradeNetworkError) Timeout() bool {
	var netErr net.Error
	return errors.As(e.err, &netErr) && netErr.Timeout()
}

func validateSnapTradeJSONEnd(decoder *json.Decoder, body io.Reader) error {
	for _, reader := range []io.Reader{decoder.Buffered(), body} {
		if err := validateSnapTradeJSONTrailing(reader); err != nil {
			return err
		}
	}
	return nil
}

func validateSnapTradeJSONTrailing(reader io.Reader) error {
	var buf [64]byte
	pending := 0
	for {
		n, readErr := reader.Read(buf[pending:])
		total := pending + n
		consumed := 0
		for consumed < total {
			r, size := utf8.DecodeRune(buf[consumed:total])
			if r == utf8.RuneError && size == 1 && !utf8.FullRune(buf[consumed:total]) {
				break
			}
			if !unicode.IsSpace(r) {
				return errors.New("unexpected data after JSON response")
			}
			consumed += size
		}
		pending = total - consumed
		copy(buf[:pending], buf[consumed:total])
		if readErr == io.EOF {
			if pending != 0 {
				return errors.New("unexpected data after JSON response")
			}
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}

func redactSnapTradeSecrets(text string, secrets ...string) string {
	redacted := text
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		for _, form := range []string{secret, url.QueryEscape(secret), url.PathEscape(secret)} {
			if form != "" {
				redacted = strings.ReplaceAll(redacted, form, "[redacted]")
			}
		}
	}
	return redacted
}

var snapTradeRetrySecondsPattern = regexp.MustCompile(`(?i)available in (\d+) seconds?`)

func snapTradeRetryAfter(header string, body []byte) time.Duration {
	if secs, err := strconv.Atoi(strings.TrimSpace(header)); err == nil && secs > 0 {
		return time.Duration(secs+1) * time.Second
	}
	if match := snapTradeRetrySecondsPattern.FindSubmatch(body); len(match) == 2 {
		if secs, err := strconv.Atoi(string(match[1])); err == nil && secs > 0 {
			return time.Duration(secs+1) * time.Second
		}
	}
	return 2 * time.Second
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

type snapTradeSignaturePayload struct {
	Content any    `json:"content"`
	Path    string `json:"path"`
	Query   string `json:"query"`
}

type snapTradeSignScratch struct {
	canonical   []byte
	encoded     [44]byte
	innerPad    [sha256.BlockSize]byte
	outerPad    [sha256.BlockSize]byte
	innerDigest [sha256.Size]byte
	digest      [sha256.Size]byte
	innerHash   hash.Hash
	outerHash   hash.Hash
}

var snapTradeSignScratchPool = sync.Pool{New: func() any {
	return &snapTradeSignScratch{
		canonical: make([]byte, 0, 256),
		innerHash: sha256.New(),
		outerHash: sha256.New(),
	}
}}

func acquireSnapTradeSignScratch() *snapTradeSignScratch {
	scratch, _ := snapTradeSignScratchPool.Get().(*snapTradeSignScratch)
	return scratch
}

// signSnapTradeRequest signs {"content":...,"path":...,"query":...} using HMAC-SHA256
// per https://docs.snaptrade.com/docs/request-signatures.
func signSnapTradeRequest(consumerKey string, content any, path, query string) (string, error) {
	scratch := acquireSnapTradeSignScratch()
	defer releaseSnapTradeSignScratch(scratch)
	writeSnapTradeHMACKeyPads([]byte(consumerKey), &scratch.innerPad, &scratch.outerPad)
	return signSnapTradeRequestWithScratch(scratch, &scratch.innerPad, &scratch.outerPad, content, path, query)
}

func signSnapTradeRequestWithPads(innerPad, outerPad *[sha256.BlockSize]byte, content any, path, query string) (string, error) {
	scratch := acquireSnapTradeSignScratch()
	defer releaseSnapTradeSignScratch(scratch)
	return signSnapTradeRequestWithScratch(scratch, innerPad, outerPad, content, path, query)
}

func signSnapTradeRequestWithScratch(scratch *snapTradeSignScratch, innerPad, outerPad *[sha256.BlockSize]byte, content any, path, query string) (string, error) {
	canonical, err := appendCanonicalSnapTradeSignature(scratch.canonical[:0], content, path, query)
	if err != nil {
		return "", err
	}
	scratch.canonical = canonical
	signature := hmacSHA256SumWithPads(scratch, innerPad, outerPad, scratch.canonical)
	base64.StdEncoding.Encode(scratch.encoded[:], signature[:])
	return string(scratch.encoded[:]), nil
}

func releaseSnapTradeSignScratch(scratch *snapTradeSignScratch) {
	clear(scratch.canonical[:cap(scratch.canonical)])
	scratch.canonical = scratch.canonical[:0]
	clear(scratch.encoded[:])
	clear(scratch.innerPad[:])
	clear(scratch.outerPad[:])
	clear(scratch.innerDigest[:])
	clear(scratch.digest[:])
	scratch.innerHash.Reset()
	scratch.outerHash.Reset()
	snapTradeSignScratchPool.Put(scratch)
}

func hmacSHA256Sum(key, message []byte) [sha256.Size]byte {
	scratch := acquireSnapTradeSignScratch()
	defer releaseSnapTradeSignScratch(scratch)
	writeSnapTradeHMACKeyPads(key, &scratch.innerPad, &scratch.outerPad)
	return hmacSHA256SumWithPads(scratch, &scratch.innerPad, &scratch.outerPad, message)
}

func snapTradeHMACKeyPads(key []byte) (innerPad, outerPad [sha256.BlockSize]byte) {
	writeSnapTradeHMACKeyPads(key, &innerPad, &outerPad)
	return innerPad, outerPad
}

func writeSnapTradeHMACKeyPads(key []byte, innerPad, outerPad *[sha256.BlockSize]byte) {
	var keyBlock [sha256.BlockSize]byte
	if len(key) > sha256.BlockSize {
		keyDigest := sha256.Sum256(key)
		copy(keyBlock[:], keyDigest[:])
	} else {
		copy(keyBlock[:], key)
	}
	for i := range keyBlock {
		innerPad[i] = keyBlock[i] ^ 0x36
		outerPad[i] = keyBlock[i] ^ 0x5c
	}
}

func hmacSHA256SumWithPads(scratch *snapTradeSignScratch, innerPad, outerPad *[sha256.BlockSize]byte, message []byte) [sha256.Size]byte {
	scratch.innerHash.Reset()
	scratch.innerHash.Write(innerPad[:])
	scratch.innerHash.Write(message)
	scratch.innerHash.Sum(scratch.innerDigest[:0])
	scratch.outerHash.Reset()
	scratch.outerHash.Write(outerPad[:])
	scratch.outerHash.Write(scratch.innerDigest[:])
	scratch.outerHash.Sum(scratch.digest[:0])
	return scratch.digest
}

func marshalCanonicalJSON(v any) ([]byte, error) {
	return appendCanonicalJSONValue(make([]byte, 0, 256), v)
}

func appendCanonicalSnapTradeSignature(dst []byte, content any, path, query string) ([]byte, error) {
	dst = append(dst, `{"content":`...)
	var err error
	dst, err = appendCanonicalJSONValue(dst, content)
	if err != nil {
		return nil, err
	}
	dst = append(dst, `,"path":`...)
	dst = appendCanonicalJSONString(dst, path)
	dst = append(dst, `,"query":`...)
	dst = appendCanonicalJSONString(dst, query)
	return append(dst, '}'), nil
}

func appendCanonicalJSONValue(dst []byte, value any) ([]byte, error) {
	switch typed := value.(type) {
	case nil:
		return append(dst, "null"...), nil
	case snapTradeSignaturePayload:
		return appendCanonicalSnapTradeSignature(dst, typed.Content, typed.Path, typed.Query)
	case SnapTradeLoginRequest:
		return appendCanonicalSnapTradeLogin(dst, typed), nil
	case *SnapTradeLoginRequest:
		if typed == nil {
			return append(dst, "null"...), nil
		}
		return appendCanonicalSnapTradeLogin(dst, *typed), nil
	case string:
		return appendCanonicalJSONString(dst, typed), nil
	default:
		encoded, err := marshalCanonicalJSONReflect(value)
		if err != nil {
			return nil, err
		}
		return append(dst, encoded...), nil
	}
}

func appendCanonicalSnapTradeLogin(dst []byte, request SnapTradeLoginRequest) []byte {
	dst = append(dst, '{')
	first := true
	if request.Broker != "" {
		dst = appendCanonicalJSONStringField(dst, &first, "broker", request.Broker)
	}
	if request.ConnectionType != "" {
		dst = appendCanonicalJSONStringField(dst, &first, "connectionType", request.ConnectionType)
	}
	if request.CustomRedirect != "" {
		dst = appendCanonicalJSONStringField(dst, &first, "customRedirect", request.CustomRedirect)
	}
	return append(dst, '}')
}

func appendCanonicalJSONStringField(dst []byte, first *bool, name, value string) []byte {
	if !*first {
		dst = append(dst, ',')
	}
	*first = false
	dst = append(dst, '"')
	dst = append(dst, name...)
	dst = append(dst, '"', ':')
	return appendCanonicalJSONString(dst, value)
}

func appendCanonicalJSONString(dst []byte, value string) []byte {
	const hex = "0123456789abcdef"
	dst = append(dst, '"')
	start := 0
	for i := 0; i < len(value); {
		c := value[i]
		if c < utf8.RuneSelf {
			if c >= 0x20 && c != '"' && c != '\\' {
				i++
				continue
			}
			dst = append(dst, value[start:i]...)
			switch c {
			case '"', '\\':
				dst = append(dst, '\\', c)
			case '\b':
				dst = append(dst, `\b`...)
			case '\f':
				dst = append(dst, `\f`...)
			case '\n':
				dst = append(dst, `\n`...)
			case '\r':
				dst = append(dst, `\r`...)
			case '\t':
				dst = append(dst, `\t`...)
			default:
				dst = append(dst, `\u00`...)
				dst = append(dst, hex[c>>4], hex[c&0x0f])
			}
			i++
			start = i
			continue
		}
		r, size := utf8.DecodeRuneInString(value[i:])
		if r == utf8.RuneError && size == 1 {
			dst = append(dst, value[start:i]...)
			dst = append(dst, "\uFFFD"...)
			i++
			start = i
			continue
		}
		if r == '\u2028' || r == '\u2029' {
			dst = append(dst, value[start:i]...)
			if r == '\u2028' {
				dst = append(dst, `\u2028`...)
			} else {
				dst = append(dst, `\u2029`...)
			}
			i += size
			start = i
			continue
		}
		i += size
	}
	dst = append(dst, value[start:]...)
	return append(dst, '"')
}

func marshalCanonicalJSONReflect(v any) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var canonical any
	if err := json.Unmarshal(raw, &canonical); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(canonical); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

func parseSnapTradeDecimal(value string) (float64, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return 0, nil
	}
	return strconv.ParseFloat(trimmed, 64)
}

func parseOptionalSnapTradeDecimal(value *string) (float64, error) {
	if value == nil {
		return 0, nil
	}
	return parseSnapTradeDecimal(*value)
}

func valueOrEmpty(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
