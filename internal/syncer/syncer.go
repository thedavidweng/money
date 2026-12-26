package syncer

import (
	"context"
	"fmt"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/thedavidweng/money/internal/providers"
	"github.com/thedavidweng/money/internal/store"
)

type Registry interface {
	Get(name string) (providers.Provider, bool)
}

type Options struct {
	Provider       string
	ProviderItemID string
	StartDate      string
	EndDate        string
}

type Result struct {
	Items    []ItemResult `json:"items"`
	Warnings []Warning    `json:"warnings"`
}

type ItemResult struct {
	Provider              string `json:"provider"`
	ProviderItemID        string `json:"provider_item_id"`
	Status                string `json:"status"`
	AccountsSeen          int    `json:"accounts_seen"`
	TransactionsAdded     int    `json:"transactions_added"`
	TransactionsModified  int    `json:"transactions_modified"`
	TransactionsRemoved   int    `json:"transactions_removed"`
	RecurringStreamsSeen  int    `json:"recurring_streams_seen"`
	NextTransactionCursor string `json:"next_transaction_cursor,omitempty"`
	ErrorCode             string `json:"error_code,omitempty"`
	ErrorMessage          string `json:"error_message,omitempty"`
}

type Warning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type PartialFailure struct {
	Result Result
}

func (e PartialFailure) Error() string {
	return "one or more provider items failed to sync"
}

func Sync(ctx context.Context, target store.Store, registry Registry, options Options) (Result, error) {
	linkedItems, err := target.ListProviderItems(ctx, store.ProviderItemQuery{Provider: options.Provider, ProviderItemID: options.ProviderItemID})
	if err != nil {
		return Result{}, err
	}
	if len(linkedItems) == 0 {
		return Result{Warnings: []Warning{{Code: "NO_LINKED_PROVIDER_ITEMS", Message: "No linked Provider Items found."}}}, nil
	}

	itemResults := syncItemsParallel(ctx, target, registry, linkedItems, options.StartDate, options.EndDate)
	result := Result{Items: itemResults, Warnings: []Warning{}}
	var failed bool
	for i := range itemResults {
		if itemResults[i].Status == "error" {
			failed = true
		}
	}
	if failed {
		return result, PartialFailure{Result: result}
	}
	return result, nil
}

func syncOne(ctx context.Context, target store.Store, registry Registry, linked *store.LinkedItem, startDate, endDate string, order *securityWriteOrder, orderIndex int) ItemResult {
	if order != nil {
		defer order.finish(orderIndex)
	}
	started := time.Now().UTC().Format(time.RFC3339)
	itemResult := ItemResult{Provider: linked.Provider, ProviderItemID: linked.ID, Status: "ok"}
	provider, ok := registry.Get(linked.Provider)
	if !ok {
		return failItem(ctx, target, order, &itemResult, started, "PROVIDER_NOT_REGISTERED", fmt.Sprintf("provider %q is not registered", linked.Provider))
	}

	providerItem := toProviderItem(linked, linked.TransactionCursor)
	syncResult, err := provider.Sync(ctx, &providerItem, target)
	if err != nil {
		classified := providers.ClassifyProviderError(linked.Provider, err)
		return failItem(ctx, target, order, &itemResult, started, classified.Code, classified.Message)
	}
	itemResult.AccountsSeen = syncResult.AccountsSeen
	itemResult.TransactionsAdded = syncResult.TransactionsAdded
	itemResult.TransactionsModified = syncResult.TransactionsModified
	itemResult.TransactionsRemoved = syncResult.TransactionsRemoved
	itemResult.RecurringStreamsSeen = syncResult.RecurringStreamsSeen
	itemResult.NextTransactionCursor = syncResult.NextTransactionCursor

	// If a date range is specified and the provider supports TransactionQuerier, backfill transactions for that range.
	if startDate != "" && endDate != "" {
		if querier, ok := provider.(providers.TransactionQuerier); ok {
			backfillTxs, err := querier.QueryTransactions(ctx, &providerItem, startDate, endDate)
			if err != nil {
				classified := providers.ClassifyProviderError(linked.Provider, err)
				return failItem(ctx, target, order, &itemResult, started, classified.Code, "date-range backfill failed: "+classified.Message)
			}
			if err := providers.UpsertTransactions(ctx, target, backfillTxs); err != nil {
				return failItem(ctx, target, order, &itemResult, started, "BACKFILL_TRANSACTION_UPSERT_FAILED", err.Error())
			}
			itemResult.TransactionsAdded += len(backfillTxs)
		}
	}

	// Overlap independent holdings and liabilities product reads before serializing store writes.
	holder, wantsHoldings := provider.(providers.HoldingQuerier)
	wantsHoldings = wantsHoldings && hasProduct(linked.Products, "investments")
	liabilityQuerier, wantsLiabilities := provider.(providers.LiabilityQuerier)
	wantsLiabilities = wantsLiabilities && hasProduct(linked.Products, "liabilities")
	var holdings providers.InvestmentHoldings
	var holdingsErr error
	var liabilities providers.Liabilities
	var liabilitiesErr error
	switch {
	case wantsHoldings && wantsLiabilities:
		holdings, liabilities, holdingsErr, liabilitiesErr = queryHoldingsAndLiabilities(ctx, holder, liabilityQuerier, &providerItem)
	case wantsHoldings:
		holdings, holdingsErr = holder.QueryHoldings(ctx, &providerItem)
	case wantsLiabilities:
		liabilities, liabilitiesErr = liabilityQuerier.QueryLiabilities(ctx, providerItem)
	}

	if wantsHoldings {
		if holdingsErr != nil {
			classified := providers.ClassifyProviderError(linked.Provider, holdingsErr)
			return failItem(ctx, target, order, &itemResult, started, classified.Code, "holdings sync failed: "+classified.Message)
		}
		for i := range holdings.Accounts {
			if err := target.UpsertAccount(ctx, &holdings.Accounts[i]); err != nil {
				return failItem(ctx, target, order, &itemResult, started, "HOLDING_ACCOUNT_UPSERT_FAILED", err.Error())
			}
		}
		if err := target.ClearHoldings(ctx, linked.ID); err != nil {
			return failItem(ctx, target, order, &itemResult, started, "CLEAR_HOLDINGS_FAILED", err.Error())
		}
		if order != nil {
			order.waitTurn(orderIndex)
		}
		for i := range holdings.Securities {
			if err := target.UpsertSecurity(ctx, &holdings.Securities[i]); err != nil {
				return failItem(ctx, target, order, &itemResult, started, "SECURITY_UPSERT_FAILED", err.Error())
			}
		}
		for i := range holdings.Holdings {
			if err := target.UpsertHolding(ctx, linked.ID, &holdings.Holdings[i]); err != nil {
				return failItem(ctx, target, order, &itemResult, started, "HOLDING_UPSERT_FAILED", err.Error())
			}
		}
	}

	if wantsLiabilities {
		if liabilitiesErr != nil {
			classified := providers.ClassifyProviderError(linked.Provider, liabilitiesErr)
			return failItem(ctx, target, order, &itemResult, started, classified.Code, "liabilities sync failed: "+classified.Message)
		}
		if err := target.ClearLiabilities(ctx, linked.ID); err != nil {
			return failItem(ctx, target, order, &itemResult, started, "CLEAR_LIABILITIES_FAILED", err.Error())
		}
		for i := range liabilities.Liabilities {
			if err := target.UpsertLiability(ctx, linked.ID, &liabilities.Liabilities[i]); err != nil {
				return failItem(ctx, target, order, &itemResult, started, "LIABILITY_UPSERT_FAILED", err.Error())
			}
		}
	}

	if syncResult.NextTransactionCursor != "" {
		updatedItem := providerItem
		updatedItem.TransactionCursor = syncResult.NextTransactionCursor
		if err := target.UpsertProviderItem(ctx, &updatedItem); err != nil {
			return failItem(ctx, target, order, &itemResult, started, "CURSOR_UPDATE_FAILED", err.Error())
		}
	}
	recordSyncRun(ctx, target, order, &itemResult, started)
	return itemResult
}

func queryHoldingsAndLiabilities(ctx context.Context, holder providers.HoldingQuerier, liabilityQuerier providers.LiabilityQuerier, item *providers.ProviderItem) (providers.InvestmentHoldings, providers.Liabilities, error, error) {
	holdingsResult := &holdingsQueryResult{}
	liabilitiesResult := &liabilitiesQueryResult{}
	var wg sync.WaitGroup
	wg.Add(2)
	go queryHoldings(ctx, holder, item, holdingsResult, &wg)
	go queryLiabilities(ctx, liabilityQuerier, item, liabilitiesResult, &wg)
	wg.Wait()
	return holdingsResult.holdings, liabilitiesResult.liabilities, holdingsResult.err, liabilitiesResult.err
}

type holdingsQueryResult struct {
	holdings providers.InvestmentHoldings
	err      error
}

type liabilitiesQueryResult struct {
	liabilities providers.Liabilities
	err         error
}

func queryHoldings(ctx context.Context, querier providers.HoldingQuerier, item *providers.ProviderItem, result *holdingsQueryResult, wg *sync.WaitGroup) {
	defer wg.Done()
	result.holdings, result.err = querier.QueryHoldings(ctx, item)
}

func queryLiabilities(ctx context.Context, querier providers.LiabilityQuerier, item *providers.ProviderItem, result *liabilitiesQueryResult, wg *sync.WaitGroup) {
	defer wg.Done()
	result.liabilities, result.err = querier.QueryLiabilities(ctx, *item)
}

func toProviderItem(linked *store.LinkedItem, cursor string) providers.ProviderItem {
	return providers.ProviderItem{
		ID:                     linked.ID,
		Provider:               linked.Provider,
		InstitutionID:          linked.InstitutionID,
		ProviderExternalItemID: linked.ProviderExternalItemID,
		EncryptedAccessToken:   linked.EncryptedAccessToken,
		TransactionCursor:      cursor,
		ExternalUserID:         linked.ExternalUserID,
		Status:                 linked.Status,
		Products:               linked.Products,
	}
}

func failItem(ctx context.Context, target store.Store, order *securityWriteOrder, itemResult *ItemResult, started, code, message string) ItemResult {
	itemResult.Status = "error"
	itemResult.ErrorCode = code
	itemResult.ErrorMessage = message
	recordSyncRun(ctx, target, order, itemResult, started)
	return *itemResult
}

func hasProduct(products []string, target string) bool {
	return slices.Contains(products, target)
}

func recordSyncRun(ctx context.Context, target store.Store, order *securityWriteOrder, itemResult *ItemResult, started string) {
	if order != nil {
		order.runMu.Lock()
		defer order.runMu.Unlock()
	}
	if err := target.RecordSyncRun(ctx, &providers.SyncRun{
		Provider:             itemResult.Provider,
		ProviderItemID:       itemResult.ProviderItemID,
		StartedAt:            started,
		FinishedAt:           time.Now().UTC().Format(time.RFC3339),
		Status:               itemResult.Status,
		AccountsSeen:         itemResult.AccountsSeen,
		TransactionsAdded:    itemResult.TransactionsAdded,
		TransactionsModified: itemResult.TransactionsModified,
		TransactionsRemoved:  itemResult.TransactionsRemoved,
		RecurringStreamsSeen: itemResult.RecurringStreamsSeen,
		ErrorCode:            itemResult.ErrorCode,
		ErrorMessage:         itemResult.ErrorMessage,
	}); err != nil {
		fmt.Fprintf(os.Stderr, "warning: failed to record sync run: %v\n", err)
	}
}
