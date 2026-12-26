package providers

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/thedavidweng/money/internal/config"
)

type snapTradeAPI interface {
	ListAuthorizations(ctx context.Context) ([]SnapTradeAuthorization, error)
	CreateLoginURL(ctx context.Context, req SnapTradeLoginRequest) (string, error)
	ListAccounts(ctx context.Context) ([]SnapTradeAccount, error)
	ListTransactions(ctx context.Context, accountID, startDate, endDate string) ([]SnapTradeTransaction, error)
	ListPositions(ctx context.Context, accountID string) ([]SnapTradePosition, error)
}

type snapTradeProvider struct {
	cfg          config.ProviderConfig
	client       snapTradeAPI
	pollInterval time.Duration
}

var (
	_ Provider           = snapTradeProvider{}
	_ TransactionQuerier = snapTradeProvider{}
	_ HoldingQuerier     = snapTradeProvider{}
)

func newSnapTradeProvider(cfg config.ProviderConfig) snapTradeProvider {
	return snapTradeProvider{
		cfg:          cfg,
		pollInterval: 2 * time.Second,
	}
}

func (p snapTradeProvider) Name() string {
	return "snaptrade"
}

func (p snapTradeProvider) ValidateConfig(ctx context.Context) []ConfigDiagnostic {
	return requiredCredentialsDiagnostic(p.cfg, "snaptrade", "client_id", "consumer_key")
}

func (p snapTradeProvider) SearchInstitutions(ctx context.Context, query string) ([]Institution, error) {
	return nil, ErrProviderNotImplemented
}

func (p snapTradeProvider) CreateLinkSession(ctx context.Context, request *LinkRequest) (LinkSession, error) {
	client, err := p.snapTradeClient()
	if err != nil {
		return LinkSession{}, err
	}
	existing, err := client.ListAuthorizations(ctx)
	if err != nil {
		return LinkSession{}, err
	}
	loginURL, err := client.CreateLoginURL(ctx, SnapTradeLoginRequest{
		ConnectionType: "read",
		CustomRedirect: request.RedirectURI,
	})
	if err != nil {
		return LinkSession{}, err
	}
	return LinkSession{
		Provider:                "snaptrade",
		URL:                     loginURL,
		State:                   request.State,
		Products:                []string{"transactions", "investments"},
		ExistingProviderItemIDs: snapTradeAuthIDs(existing),
	}, nil
}

func (p snapTradeProvider) ExchangeLinkToken(ctx context.Context, session *LinkSession, callback *LinkCallback) (LinkedItem, error) {
	client, err := p.snapTradeClient()
	if err != nil {
		return LinkedItem{}, err
	}
	auth, err := pollForNewItem(ctx, p.pollInterval, session.ExistingProviderItemIDs, func(ctx context.Context) ([]SnapTradeAuthorization, error) {
		return client.ListAuthorizations(ctx)
	}, func(auth *SnapTradeAuthorization) string {
		return auth.ID
	}, func(auth *SnapTradeAuthorization) bool {
		return !auth.Disabled
	})
	if err != nil {
		return LinkedItem{}, err
	}
	return p.linkedItem(&auth), nil
}

// ListExistingItems returns all active brokerage authorizations currently connected
// to this SnapTrade account, mapped into money LinkedItems for direct import.
func (p snapTradeProvider) ListExistingItems(ctx context.Context) ([]LinkedItem, error) {
	client, err := p.snapTradeClient()
	if err != nil {
		return nil, err
	}
	auths, err := client.ListAuthorizations(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]LinkedItem, 0, len(auths))
	for i := range auths {
		if auths[i].Disabled {
			continue
		}
		items = append(items, p.linkedItem(&auths[i]))
	}
	return items, nil
}

func (p snapTradeProvider) Sync(ctx context.Context, item *ProviderItem, sink SyncSink) (SyncResult, error) {
	client, err := p.snapTradeClient()
	if err != nil {
		return SyncResult{}, err
	}
	result := SyncResult{Provider: "snaptrade", ProviderItemID: item.ID}

	allAccounts, err := client.ListAccounts(ctx)
	if err != nil {
		return SyncResult{}, err
	}
	accounts := filterSnapTradeAccounts(allAccounts, item.ProviderExternalItemID)
	for i := range accounts {
		mapped := mapSnapTradeAccount(item.ID, &accounts[i])
		if err := sink.UpsertAccount(ctx, &mapped); err != nil {
			return SyncResult{}, err
		}
		result.AccountsSeen++
	}

	startDate := snapTradeStartDate(item.TransactionCursor)
	transactionsByAccount, err := fetchSnapTradeTransactionsParallel(ctx, client, accounts, startDate, "")
	if err != nil {
		return SyncResult{}, err
	}
	transactions := mapSnapTradeTransactionsByAccount(item.ID, accounts, transactionsByAccount)
	offset := 0
	for i := range accounts {
		count := 0
		if i < len(transactionsByAccount) {
			count = len(transactionsByAccount[i])
		}
		if err := UpsertTransactions(ctx, sink, transactions[offset:offset+count]); err != nil {
			return SyncResult{}, err
		}
		result.TransactionsAdded += count
		offset += count
	}

	if watermark := snapTradeTransactionWatermark(accounts); watermark != "" {
		result.NextTransactionCursor = watermark
	} else {
		result.NextTransactionCursor = item.TransactionCursor
	}
	return result, nil
}

func (p snapTradeProvider) QueryTransactions(ctx context.Context, item *ProviderItem, startDate, endDate string) ([]Transaction, error) {
	client, err := p.snapTradeClient()
	if err != nil {
		return nil, err
	}
	allAccounts, err := client.ListAccounts(ctx)
	if err != nil {
		return nil, err
	}
	accounts := filterSnapTradeAccounts(allAccounts, item.ProviderExternalItemID)
	transactionsByAccount, err := fetchSnapTradeTransactionsParallel(ctx, client, accounts, startDate, endDate)
	if err != nil {
		return nil, err
	}
	return mapSnapTradeTransactionsByAccount(item.ID, accounts, transactionsByAccount), nil
}

func mapSnapTradeTransactionsByAccount(providerItemID string, accounts []SnapTradeAccount, transactionsByAccount [][]SnapTradeTransaction) []Transaction {
	total := 0
	for i := range transactionsByAccount {
		total += len(transactionsByAccount[i])
	}
	transactions := make([]Transaction, 0, total)
	for i := range accounts {
		var accountTransactions []SnapTradeTransaction
		if i < len(transactionsByAccount) {
			accountTransactions = transactionsByAccount[i]
		}
		transactions = appendSnapTradeTransactions(transactions, providerItemID, accounts[i].ID, accounts[i].Currency, accountTransactions)
	}
	return transactions
}

func fetchSnapTradeTransactionsParallel(ctx context.Context, client snapTradeAPI, accounts []SnapTradeAccount, startDate, endDate string) ([][]SnapTradeTransaction, error) {
	if len(accounts) == 0 {
		return nil, nil
	}
	results := make([][]SnapTradeTransaction, len(accounts))
	workers := providerFanoutWorkers(len(accounts))
	if workers <= 1 {
		for i := range accounts {
			transactions, err := client.ListTransactions(ctx, accounts[i].ID, startDate, endDate)
			if err != nil {
				return nil, err
			}
			results[i] = transactions
		}
		return results, nil
	}

	fetchCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	// finished is needed only when the semaphore can prevent queued accounts from starting.
	var finished []bool
	var semaphore chan struct{}
	if workers < len(accounts) {
		finished = make([]bool, len(accounts))
		semaphore = make(chan struct{}, workers)
	}
	state := &snapTradeFetchState{
		ctx:       fetchCtx,
		cancel:    cancel,
		client:    client,
		accounts:  accounts,
		startDate: startDate,
		endDate:   endDate,
		results:   results,
		finished:  finished,
		semaphore: semaphore,
	}
	state.wg.Add(len(accounts))
	for i := 1; i < len(accounts); i++ {
		go fetchSnapTradeAccountTransactions(state, i)
	}
	fetchSnapTradeAccountTransactions(state, 0)
	state.wg.Wait()
	for i := range state.errs {
		if state.errs[i] != nil {
			return nil, state.errs[i]
		}
	}
	for i := range finished {
		if !finished[i] {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return nil, context.Canceled
		}
	}
	return results, nil
}

type snapTradeFetchState struct {
	ctx       context.Context
	cancel    context.CancelFunc
	client    snapTradeAPI
	accounts  []SnapTradeAccount
	startDate string
	endDate   string
	results   [][]SnapTradeTransaction
	finished  []bool
	errOnce   sync.Once
	errs      []error
	wg        sync.WaitGroup
	semaphore chan struct{}
}

func fetchSnapTradeAccountTransactions(state *snapTradeFetchState, index int) {
	defer state.wg.Done()
	ctx := state.ctx
	if state.semaphore != nil {
		select {
		case state.semaphore <- struct{}{}:
		case <-ctx.Done():
			return
		}
	}
	transactions, err := state.client.ListTransactions(ctx, state.accounts[index].ID, state.startDate, state.endDate)
	if state.semaphore != nil {
		<-state.semaphore
	}
	if state.finished != nil {
		state.finished[index] = true
	}
	if err != nil {
		state.errOnce.Do(func() {
			state.errs = make([]error, len(state.accounts))
		})
		state.errs[index] = err
		state.cancel()
		return
	}
	state.results[index] = transactions
}

func (p snapTradeProvider) QueryHoldings(ctx context.Context, item *ProviderItem) (InvestmentHoldings, error) {
	client, err := p.snapTradeClient()
	if err != nil {
		return InvestmentHoldings{}, err
	}
	allAccounts, err := client.ListAccounts(ctx)
	if err != nil {
		return InvestmentHoldings{}, err
	}
	accounts := filterSnapTradeAccounts(allAccounts, item.ProviderExternalItemID)

	positionsByAccount, err := parallelMap(ctx, providerFanoutWorkers(len(accounts)), accounts, func(ctx context.Context, acct *SnapTradeAccount) ([]SnapTradePosition, error) {
		if strings.EqualFold(acct.Kind, "line_of_credit") {
			return nil, nil
		}
		return client.ListPositions(ctx, acct.ID)
	})
	if err != nil {
		return InvestmentHoldings{}, err
	}
	return aggregateSnapTradeHoldings(item.ID, accounts, positionsByAccount)
}

// aggregateSnapTradeHoldings folds per-account positions into normalized investment
// holdings. Iteration follows input account and position order exactly, so output is
// deterministic for a given input.
func aggregateSnapTradeHoldings(providerItemID string, accounts []SnapTradeAccount, positionsByAccount [][]SnapTradePosition) (InvestmentHoldings, error) {
	out := InvestmentHoldings{
		Accounts: make([]FinancialAccount, 0, len(accounts)),
	}
	seenSecurities := map[string]bool{}
	type aggregateHolding struct {
		holding    InvestmentHolding
		multiplier float64
	}
	aggregated := map[string]*aggregateHolding{}
	holdingOrder := []string{}
	for i := range accounts {
		acct := &accounts[i]
		out.Accounts = append(out.Accounts, mapSnapTradeAccount(providerItemID, acct))
		if strings.EqualFold(acct.Kind, "line_of_credit") {
			continue
		}
		var positions []SnapTradePosition
		if i < len(positionsByAccount) {
			positions = positionsByAccount[i]
		}
		for j := range positions {
			pos := &positions[j]
			secID := pos.SecurityID
			if secID == "" && pos.Symbol != "" {
				secID = "snaptrade:symbol:" + pos.Symbol
			}
			if secID == "" {
				return InvestmentHoldings{}, fmt.Errorf("snaptrade position in account %q has neither an instrument ID nor a symbol", acct.ID)
			}
			currency := pos.Currency
			if currency == "" {
				currency = acct.Currency
			}
			if currency == "" {
				return InvestmentHoldings{}, fmt.Errorf("snaptrade position %q in account %q is missing a currency", secID, acct.ID)
			}
			if !seenSecurities[secID] {
				seenSecurities[secID] = true
				var ticker *string
				if pos.Symbol != "" {
					s := pos.Symbol
					ticker = &s
				}
				out.Securities = append(out.Securities, InvestmentSecurity{
					SecurityID:   secID,
					Name:         pos.Name,
					TickerSymbol: ticker,
					Type:         pos.Type,
					ClosePrice:   pos.Price,
					Currency:     currency,
				})
			}
			multiplier := pos.Multiplier
			if multiplier == 0 {
				multiplier = 1
			}
			value := pos.Units * pos.Price * multiplier
			key := acct.ID + "\x00" + secID
			aggregate, ok := aggregated[key]
			if !ok {
				aggregate = &aggregateHolding{
					holding: InvestmentHolding{
						AccountID:        acct.ID,
						SecurityID:       secID,
						InstitutionPrice: pos.Price,
						Currency:         currency,
					},
					multiplier: multiplier,
				}
				aggregated[key] = aggregate
				holdingOrder = append(holdingOrder, key)
			}
			aggregate.holding.Quantity += pos.Units
			aggregate.holding.InstitutionValue += value
			if pos.CostBasis != nil {
				total := *pos.CostBasis * pos.Units * multiplier
				if aggregate.holding.CostBasis == nil {
					aggregate.holding.CostBasis = new(float64)
				}
				*aggregate.holding.CostBasis += total
			}
		}
	}
	for _, key := range holdingOrder {
		aggregate := aggregated[key]
		if aggregate.holding.Quantity != 0 && aggregate.multiplier != 0 {
			aggregate.holding.InstitutionPrice = aggregate.holding.InstitutionValue / (aggregate.holding.Quantity * aggregate.multiplier)
		}
		out.Holdings = append(out.Holdings, aggregate.holding)
	}
	return out, nil
}

func (p snapTradeProvider) snapTradeClient() (snapTradeAPI, error) {
	if p.client != nil {
		return p.client, nil
	}
	return NewSnapTradeClient(&SnapTradeClientConfig{
		ClientID:    p.cfg.Fields["client_id"],
		ConsumerKey: p.cfg.Fields["consumer_key"],
		UserID:      p.cfg.Fields["user_id"],
		UserSecret:  p.cfg.Fields["user_secret"],
		BaseURL:     p.cfg.Fields["base_url"],
	})
}

func (p snapTradeProvider) linkedItem(auth *SnapTradeAuthorization) LinkedItem {
	instKey := auth.BrokerageSlug
	if instKey == "" {
		instKey = auth.BrokerageID
	}
	if instKey == "" {
		instKey = auth.ID
	}
	institutionID := providerScopedID("snaptrade", instKey)
	return LinkedItem{
		Institution: Institution{
			ID:                    institutionID,
			Name:                  auth.BrokerageName,
			Provider:              "snaptrade",
			ProviderInstitutionID: instKey,
		},
		ProviderItem: ProviderItem{
			ID:                     providerScopedID("snaptrade", auth.ID),
			Provider:               "snaptrade",
			InstitutionID:          institutionID,
			ProviderExternalItemID: auth.ID,
			EncryptedAccessToken:   []byte(auth.ID),
			Status:                 "active",
			Products:               []string{"transactions", "investments"},
		},
	}
}

func snapTradeAuthIDs(auths []SnapTradeAuthorization) []string {
	ids := make([]string, 0, len(auths))
	for _, a := range auths {
		ids = append(ids, a.ID)
	}
	return ids
}

func filterSnapTradeAccounts(accounts []SnapTradeAccount, connectionID string) []SnapTradeAccount {
	if connectionID == "" {
		return accounts
	}
	filtered := make([]SnapTradeAccount, 0, len(accounts))
	for i := range accounts {
		if accounts[i].ConnectionID == connectionID {
			filtered = append(filtered, accounts[i])
		}
	}
	return filtered
}

func mapSnapTradeAccount(providerItemID string, acct *SnapTradeAccount) FinancialAccount {
	acctType := mapSnapTradeAccountType(acct.Kind)
	mask := strings.TrimLeft(strings.TrimSpace(acct.MaskedAccountNumber), "*")
	return FinancialAccount{
		ProviderItemID:           providerItemID,
		ProviderAccountID:        acct.ID,
		Name:                     acct.DisplayName,
		OfficialName:             acct.DisplayName,
		Mask:                     mask,
		Type:                     acctType,
		Subtype:                  strings.ToLower(strings.TrimSpace(acct.RawType)),
		CurrentBalanceMinorUnits: minorUnits(acct.NetValue),
		Currency:                 acct.Currency,
	}
}

func mapSnapTradeAccountType(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "line_of_credit", "credit":
		return "credit"
	case "depository", "bank", "checking", "savings":
		return "depository"
	case "loan":
		return "loan"
	default:
		return "investment"
	}
}

func mapSnapTradeTransactions(providerItemID, providerAccountID, defaultCurrency string, txs []SnapTradeTransaction) []Transaction {
	return appendSnapTradeTransactions(make([]Transaction, 0, len(txs)), providerItemID, providerAccountID, defaultCurrency, txs)
}

func appendSnapTradeTransactions(dst []Transaction, providerItemID, providerAccountID, defaultCurrency string, txs []SnapTradeTransaction) []Transaction {
	var fallbackOccurrences map[string]int
	for i := range txs {
		tx := mapSnapTradeTransaction(providerItemID, providerAccountID, defaultCurrency, &txs[i])
		if txs[i].ID == "" {
			if fallbackOccurrences == nil {
				fallbackOccurrences = map[string]int{}
			}
			fallbackOccurrences[tx.ProviderTransactionID]++
			tx.ProviderTransactionID = fmt.Sprintf("%s:occurrence:%d", tx.ProviderTransactionID, fallbackOccurrences[tx.ProviderTransactionID])
		}
		dst = append(dst, tx)
	}
	return dst
}

func mapSnapTradeTransaction(providerItemID, providerAccountID, defaultCurrency string, tx *SnapTradeTransaction) Transaction {
	date := tx.Date
	if len(date) >= 10 {
		date = date[:10]
	}
	name := strings.TrimSpace(tx.Description)
	if name == "" {
		if tx.Symbol != "" {
			name = strings.TrimSpace(tx.Type + " " + tx.Symbol)
		} else {
			name = tx.Type
		}
	}
	currency := tx.Currency
	if currency == "" {
		currency = defaultCurrency
	}
	if currency == "" {
		currency = "USD"
	}
	var category *string
	if tx.Type != "" {
		cat := tx.Type
		category = &cat
	}
	txID := tx.ID
	if txID == "" {
		txID = fmt.Sprintf(
			"%q|%q|%q|%q|%q|%q|%.12g|%.12g|%.12g|%.12g|%.12g",
			providerAccountID, date, tx.Type, tx.Symbol, name, currency, tx.Amount, tx.Price, tx.Units, tx.Fee, tx.FXRate,
		)
	}
	return Transaction{
		ProviderItemID:        providerItemID,
		ProviderTransactionID: txID,
		ProviderAccountID:     providerAccountID,
		Date:                  date,
		AmountMinorUnits:      minorUnits(tx.Amount),
		Name:                  name,
		MerchantName:          name,
		ProviderCategory:      category,
		Currency:              currency,
	}
}

func snapTradeTransactionWatermark(accounts []SnapTradeAccount) string {
	if len(accounts) == 0 {
		return ""
	}
	watermark := ""
	for i := range accounts {
		completed := accounts[i].TransactionsInitialSyncCompleted
		if completed == nil || !*completed {
			return ""
		}
		date := accounts[i].TransactionsLastSuccessfulSync
		if len(date) != len("2006-01-02") {
			return ""
		}
		if _, err := time.Parse("2006-01-02", date); err != nil {
			return ""
		}
		if watermark == "" || date < watermark {
			watermark = date
		}
	}
	return watermark
}

// snapTradeStartDate subtracts a 7-day overlap window from the stored cursor date
// so incremental syncs pick up late-settling or backdated transactions.
func snapTradeStartDate(cursor string) string {
	trimmed := strings.TrimSpace(cursor)
	if trimmed == "" {
		return ""
	}
	parsed, err := time.Parse("2006-01-02", trimmed)
	if err != nil {
		return ""
	}
	return parsed.AddDate(0, 0, -7).Format("2006-01-02")
}
