package store

import (
	"context"
	"testing"
)

func TestListTransactionsRemovedModes(t *testing.T) {
	ctx := context.Background()
	db, err := OpenDemo(ctx)
	if err != nil {
		t.Fatalf("open demo: %v", err)
	}
	defer func() { _ = db.Close() }()

	// RemovedOnly: only the removed transaction.
	removed, err := db.ListTransactions(ctx, &TransactionListQuery{RemovedMode: RemovedOnly, Limit: 100})
	if err != nil {
		t.Fatalf("removed only: %v", err)
	}
	if len(removed) != 1 || removed[0].ID != "tx_demo_removed" {
		t.Fatalf("removed = %v, want [tx_demo_removed]", removed)
	}

	// RemovedInclude: all 5 transactions.
	all, err := db.ListTransactions(ctx, &TransactionListQuery{RemovedMode: RemovedInclude, Limit: 100})
	if err != nil {
		t.Fatalf("removed include: %v", err)
	}
	if len(all) != 5 {
		t.Fatalf("all = %d, want 5", len(all))
	}
}

func TestListTransactionsFilterByAccountAndCategory(t *testing.T) {
	ctx := context.Background()
	db, err := OpenDemo(ctx)
	if err != nil {
		t.Fatalf("open demo: %v", err)
	}
	defer func() { _ = db.Close() }()

	// Filter by checking account — has coffee, rent (removed excluded by default).
	checking, err := db.ListTransactions(ctx, &TransactionListQuery{AccountID: "acc_demo_checking", Limit: 100})
	if err != nil {
		t.Fatalf("checking: %v", err)
	}
	if len(checking) != 2 {
		t.Fatalf("checking count = %d, want 2", len(checking))
	}
	for _, tx := range checking {
		if tx.AccountID != "acc_demo_checking" {
			t.Fatalf("tx %s account = %s, want acc_demo_checking", tx.ID, tx.AccountID)
		}
	}

	// Filter by cash account — only the manual adjustment.
	cash, err := db.ListTransactions(ctx, &TransactionListQuery{AccountID: "acc_demo_cash", Limit: 100})
	if err != nil {
		t.Fatalf("cash: %v", err)
	}
	if len(cash) != 1 || cash[0].ID != "tx_demo_cash_adjustment" {
		t.Fatalf("cash = %v, want [tx_demo_cash_adjustment]", cash)
	}

	// Filter by category — cat_demo_food is used by tx_demo_import_grocery.
	food, err := db.ListTransactions(ctx, &TransactionListQuery{CategoryID: "cat_demo_food", Limit: 100})
	if err != nil {
		t.Fatalf("food: %v", err)
	}
	if len(food) != 1 || food[0].ID != "tx_demo_import_grocery" {
		t.Fatalf("food = %v, want [tx_demo_import_grocery]", food)
	}
}

func TestListTransactionsFilterByPendingAndNeedsReview(t *testing.T) {
	ctx := context.Background()
	db, err := OpenDemo(ctx)
	if err != nil {
		t.Fatalf("open demo: %v", err)
	}
	defer func() { _ = db.Close() }()

	pendingTrue := true
	pending, err := db.ListTransactions(ctx, &TransactionListQuery{Pending: &pendingTrue, Limit: 100})
	if err != nil {
		t.Fatalf("pending: %v", err)
	}
	if len(pending) != 1 || pending[0].ID != "tx_demo_coffee" {
		t.Fatalf("pending = %v, want [tx_demo_coffee]", pending)
	}

	reviewTrue := true
	review, err := db.ListTransactions(ctx, &TransactionListQuery{NeedsReview: &reviewTrue, Limit: 100})
	if err != nil {
		t.Fatalf("review: %v", err)
	}
	if len(review) != 1 || review[0].ID != "tx_demo_coffee" {
		t.Fatalf("review = %v, want [tx_demo_coffee]", review)
	}

	pendingFalse := false
	notPending, err := db.ListTransactions(ctx, &TransactionListQuery{Pending: &pendingFalse, Limit: 100})
	if err != nil {
		t.Fatalf("not pending: %v", err)
	}
	if len(notPending) != 3 {
		t.Fatalf("not pending count = %d, want 3", len(notPending))
	}
}

func TestListTransactionsFilterByTagAndDateRange(t *testing.T) {
	ctx := context.Background()
	db, err := OpenDemo(ctx)
	if err != nil {
		t.Fatalf("open demo: %v", err)
	}
	defer func() { _ = db.Close() }()

	// Tag filter — tag_demo_travel is attached to tx_demo_coffee only.
	tagged, err := db.ListTransactions(ctx, &TransactionListQuery{TagID: "tag_demo_travel", Limit: 100})
	if err != nil {
		t.Fatalf("tagged: %v", err)
	}
	if len(tagged) != 1 || tagged[0].ID != "tx_demo_coffee" {
		t.Fatalf("tagged = %v, want [tx_demo_coffee]", tagged)
	}
	// Verify tags are hydrated.
	if len(tagged[0].Tags) != 2 {
		t.Fatalf("coffee tags = %d, want 2", len(tagged[0].Tags))
	}

	// Date range — May only (3 non-removed: coffee 05-10, rent 05-01, cash_adjustment 04-15 excluded).
	may, err := db.ListTransactions(ctx, &TransactionListQuery{DateFrom: "2026-05-01", DateTo: "2026-05-31", Limit: 100})
	if err != nil {
		t.Fatalf("may: %v", err)
	}
	if len(may) != 2 {
		t.Fatalf("may count = %d, want 2 (coffee + rent)", len(may))
	}

	// Date from only — everything from April 29 onward.
	fromApril, err := db.ListTransactions(ctx, &TransactionListQuery{DateFrom: "2026-04-29", Limit: 100})
	if err != nil {
		t.Fatalf("from april: %v", err)
	}
	if len(fromApril) != 3 {
		t.Fatalf("from april count = %d, want 3 (grocery + coffee + rent)", len(fromApril))
	}
}

func TestListTransactionsFilterByMerchantAndRecurring(t *testing.T) {
	ctx := context.Background()
	db, err := OpenDemo(ctx)
	if err != nil {
		t.Fatalf("open demo: %v", err)
	}
	defer func() { _ = db.Close() }()

	// Merchant LIKE filter — partial match on merchant_name or name.
	coffee, err := db.ListTransactions(ctx, &TransactionListQuery{Merchant: "Blue Bottle", Limit: 100})
	if err != nil {
		t.Fatalf("merchant: %v", err)
	}
	if len(coffee) != 1 || coffee[0].ID != "tx_demo_coffee" {
		t.Fatalf("merchant = %v, want [tx_demo_coffee]", coffee)
	}

	// Case-insensitive partial match on name.
	rent, err := db.ListTransactions(ctx, &TransactionListQuery{Merchant: "rent", Limit: 100})
	if err != nil {
		t.Fatalf("rent: %v", err)
	}
	if len(rent) != 1 || rent[0].ID != "tx_demo_rent" {
		t.Fatalf("rent = %v, want [tx_demo_rent]", rent)
	}

	// Recurring filter — tx_demo_rent has recurring_id set.
	recurringTrue := true
	recurring, err := db.ListTransactions(ctx, &TransactionListQuery{Recurring: &recurringTrue, Limit: 100})
	if err != nil {
		t.Fatalf("recurring: %v", err)
	}
	if len(recurring) != 1 || recurring[0].ID != "tx_demo_rent" {
		t.Fatalf("recurring = %v, want [tx_demo_rent]", recurring)
	}

	recurringFalse := false
	nonRecurring, err := db.ListTransactions(ctx, &TransactionListQuery{Recurring: &recurringFalse, Limit: 100})
	if err != nil {
		t.Fatalf("non-recurring: %v", err)
	}
	if len(nonRecurring) != 3 {
		t.Fatalf("non-recurring count = %d, want 3", len(nonRecurring))
	}
}

func TestListTransactionsPagination(t *testing.T) {
	ctx := context.Background()
	db, err := OpenDemo(ctx)
	if err != nil {
		t.Fatalf("open demo: %v", err)
	}
	defer func() { _ = db.Close() }()

	// Get all 4 non-removed transactions.
	all, err := db.ListTransactions(ctx, &TransactionListQuery{Limit: 100})
	if err != nil {
		t.Fatalf("all: %v", err)
	}
	if len(all) != 4 {
		t.Fatalf("all = %d, want 4", len(all))
	}

	// Page 1: limit 2.
	page1, err := db.ListTransactions(ctx, &TransactionListQuery{Limit: 2})
	if err != nil {
		t.Fatalf("page1: %v", err)
	}
	if len(page1) != 2 {
		t.Fatalf("page1 = %d, want 2", len(page1))
	}

	// Page 2: limit 2, offset 2.
	page2, err := db.ListTransactions(ctx, &TransactionListQuery{Limit: 2, Offset: 2})
	if err != nil {
		t.Fatalf("page2: %v", err)
	}
	if len(page2) != 2 {
		t.Fatalf("page2 = %d, want 2", len(page2))
	}

	// Pages should not overlap.
	if page1[0].ID == page2[0].ID {
		t.Fatal("page1 and page2 should not overlap")
	}

	// Page 3: beyond data.
	page3, err := db.ListTransactions(ctx, &TransactionListQuery{Limit: 2, Offset: 4})
	if err != nil {
		t.Fatalf("page3: %v", err)
	}
	if len(page3) != 0 {
		t.Fatalf("page3 = %d, want 0", len(page3))
	}
}

func TestListTransactionsCombinedFilters(t *testing.T) {
	ctx := context.Background()
	db, err := OpenDemo(ctx)
	if err != nil {
		t.Fatalf("open demo: %v", err)
	}
	defer func() { _ = db.Close() }()

	// Combine: checking account + pending only → only tx_demo_coffee.
	pendingTrue := true
	combined, err := db.ListTransactions(ctx, &TransactionListQuery{
		AccountID: "acc_demo_checking",
		Pending:   &pendingTrue,
		Limit:     100,
	})
	if err != nil {
		t.Fatalf("combined: %v", err)
	}
	if len(combined) != 1 || combined[0].ID != "tx_demo_coffee" {
		t.Fatalf("combined = %v, want [tx_demo_coffee]", combined)
	}

	// Combine: date range + account → checking in May = coffee + rent.
	mayChecking, err := db.ListTransactions(ctx, &TransactionListQuery{
		AccountID: "acc_demo_checking",
		DateFrom:  "2026-05-01",
		DateTo:    "2026-05-31",
		Limit:     100,
	})
	if err != nil {
		t.Fatalf("may checking: %v", err)
	}
	if len(mayChecking) != 2 {
		t.Fatalf("may checking = %d, want 2", len(mayChecking))
	}
}

func TestListTransactionsDefaultLimit(t *testing.T) {
	ctx := context.Background()
	db, err := OpenDemo(ctx)
	if err != nil {
		t.Fatalf("open demo: %v", err)
	}
	defer func() { _ = db.Close() }()

	// Limit=0 should default to 50.
	txDefault, err := db.ListTransactions(ctx, &TransactionListQuery{})
	if err != nil {
		t.Fatalf("default: %v", err)
	}
	// We only have 4 non-removed transactions, so all should come back.
	if len(txDefault) != 4 {
		t.Fatalf("default limit = %d, want 4", len(txDefault))
	}
}

func TestListTransactionsHydratesAccountName(t *testing.T) {
	ctx := context.Background()
	db, err := OpenDemo(ctx)
	if err != nil {
		t.Fatalf("open demo: %v", err)
	}
	defer func() { _ = db.Close() }()

	txs, err := db.ListTransactions(ctx, &TransactionListQuery{AccountID: "acc_demo_checking", Limit: 100})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(txs) == 0 {
		t.Fatal("no transactions")
	}
	// acc_demo_checking has name "Chase Checking", no alias.
	if txs[0].AccountName != "Chase Checking" {
		t.Fatalf("account name = %q, want %q", txs[0].AccountName, "Chase Checking")
	}

	// acc_demo_cash has alias "Wallet" (takes precedence over name).
	cash, err := db.ListTransactions(ctx, &TransactionListQuery{AccountID: "acc_demo_cash", Limit: 100})
	if err != nil {
		t.Fatalf("cash: %v", err)
	}
	if len(cash) != 1 {
		t.Fatal("no cash transactions")
	}
	if cash[0].AccountName != "Wallet" {
		t.Fatalf("cash account name = %q, want %q (alias takes precedence)", cash[0].AccountName, "Wallet")
	}
}

func TestCashflowSummaryGroupsByPeriod(t *testing.T) {
	ctx := context.Background()
	db, err := OpenDemo(ctx)
	if err != nil {
		t.Fatalf("open demo: %v", err)
	}
	defer func() { _ = db.Close() }()

	// Cashflow for April–May 2026.
	periods, err := db.CashflowSummary(ctx, "2026-04-01", "2026-05-31", "monthly", "USD")
	if err != nil {
		t.Fatalf("cashflow: %v", err)
	}
	if len(periods) == 0 {
		t.Fatal("expected at least one period")
	}

	// Verify period labels are present.
	for _, p := range periods {
		if p.Period == "" {
			t.Fatal("period label should not be empty")
		}
		if p.Currency != "USD" {
			t.Fatalf("currency = %q, want USD", p.Currency)
		}
	}
}

func TestNetWorthSumsAllAccounts(t *testing.T) {
	ctx := context.Background()
	db, err := OpenDemo(ctx)
	if err != nil {
		t.Fatalf("open demo: %v", err)
	}
	defer func() { _ = db.Close() }()

	nw, err := db.NetWorth(ctx)
	if err != nil {
		t.Fatalf("net worth: %v", err)
	}

	// Demo accounts: checking 245678 + cash 12345 + import_card -45012 = 213011
	expected := int64(245678 + 12345 + (-45012))
	if nw.TotalMinor != expected {
		t.Fatalf("net worth = %d, want %d", nw.TotalMinor, expected)
	}
	if nw.Currency != "USD" {
		t.Fatalf("currency = %q, want USD", nw.Currency)
	}
}

func TestSearchTransactionsMatchesNameMerchantAndNote(t *testing.T) {
	ctx := context.Background()
	db, err := OpenDemo(ctx)
	if err != nil {
		t.Fatalf("open demo: %v", err)
	}
	defer func() { _ = db.Close() }()

	// Search by merchant name.
	coffee, err := db.SearchTransactions(ctx, "Blue Bottle", 10)
	if err != nil {
		t.Fatalf("search merchant: %v", err)
	}
	if len(coffee) != 1 || coffee[0].ID != "tx_demo_coffee" {
		t.Fatalf("merchant search = %v, want [tx_demo_coffee]", coffee)
	}

	// Search by transaction name (different from merchant).
	grocery, err := db.SearchTransactions(ctx, "Neighborhood", 10)
	if err != nil {
		t.Fatalf("search name: %v", err)
	}
	if len(grocery) != 1 || grocery[0].ID != "tx_demo_import_grocery" {
		t.Fatalf("name search = %v, want [tx_demo_import_grocery]", grocery)
	}

	// Search by note — tx_demo_coffee has note "Ask whether this should be categorized as work travel."
	note, err := db.SearchTransactions(ctx, "work travel", 10)
	if err != nil {
		t.Fatalf("search note: %v", err)
	}
	if len(note) != 1 || note[0].ID != "tx_demo_coffee" {
		t.Fatalf("note search = %v, want [tx_demo_coffee]", note)
	}

	// Search excludes removed transactions.
	removed, err := db.SearchTransactions(ctx, "Removed", 10)
	if err != nil {
		t.Fatalf("search removed: %v", err)
	}
	for _, tx := range removed {
		if tx.ID == "tx_demo_removed" {
			t.Fatal("search should not return removed transactions")
		}
	}
}

func TestListRecurringReturnsDemoStreams(t *testing.T) {
	ctx := context.Background()
	db, err := OpenDemo(ctx)
	if err != nil {
		t.Fatalf("open demo: %v", err)
	}
	defer func() { _ = db.Close() }()

	recurring, err := db.ListRecurring(ctx)
	if err != nil {
		t.Fatalf("list recurring: %v", err)
	}
	if len(recurring) == 0 {
		t.Fatal("expected at least one recurring stream from demo")
	}

	found := false
	for _, r := range recurring {
		if r.ID == "rec_demo_rent" {
			found = true
			if r.MerchantName != "Rent" {
				t.Fatalf("rent merchant = %q", r.MerchantName)
			}
			if r.Frequency != "monthly" {
				t.Fatalf("rent frequency = %q", r.Frequency)
			}
		}
	}
	if !found {
		t.Fatal("demo rent recurring stream not found")
	}
}

func TestDemoSeedIsSelfConsistent(t *testing.T) {
	ctx := context.Background()
	db, err := OpenDemo(ctx)
	if err != nil {
		t.Fatalf("open demo: %v", err)
	}
	defer func() { _ = db.Close() }()

	// Every transaction's account_id should resolve to an account.
	accounts, err := db.ListAccounts(ctx)
	if err != nil {
		t.Fatalf("list accounts: %v", err)
	}
	accountIDs := make(map[string]bool)
	for _, a := range accounts {
		accountIDs[a.ID] = true
	}

	txs, err := db.ListTransactions(ctx, &TransactionListQuery{RemovedMode: RemovedInclude, Limit: 100})
	if err != nil {
		t.Fatalf("list all txs: %v", err)
	}
	for _, tx := range txs {
		if !accountIDs[tx.AccountID] {
			t.Fatalf("tx %s references unknown account %s", tx.ID, tx.AccountID)
		}
	}

	// Every transaction with a provider_item_id should resolve to a provider item.
	items, err := db.ListProviderItems(ctx, ProviderItemQuery{})
	if err != nil {
		t.Fatalf("list items: %v", err)
	}
	itemIDs := make(map[string]bool)
	for _, item := range items {
		itemIDs[item.ID] = true
	}
	for _, tx := range txs {
		if tx.Source.ProviderItemID != nil && *tx.Source.ProviderItemID != "" {
			if !itemIDs[*tx.Source.ProviderItemID] {
				t.Fatalf("tx %s references unknown provider item %s", tx.ID, *tx.Source.ProviderItemID)
			}
		}
	}

	// Categories referenced by transactions should exist.
	categories, err := db.ListCategories(ctx)
	if err != nil {
		t.Fatalf("list categories: %v", err)
	}
	catIDs := make(map[string]bool)
	for _, c := range categories {
		catIDs[c.ID] = true
	}
	for _, tx := range txs {
		if tx.CategoryID != nil && *tx.CategoryID != "" {
			if !catIDs[*tx.CategoryID] {
				t.Fatalf("tx %s references unknown category %s", tx.ID, *tx.CategoryID)
			}
		}
	}

	// Tags referenced by transactions should exist.
	tags, err := db.ListTags(ctx)
	if err != nil {
		t.Fatalf("list tags: %v", err)
	}
	tagIDs := make(map[string]bool)
	for _, tag := range tags {
		tagIDs[tag.ID] = true
	}
	for _, tx := range txs {
		for _, tag := range tx.Tags {
			if !tagIDs[tag.ID] {
				t.Fatalf("tx %s references unknown tag %s", tx.ID, tag.ID)
			}
		}
	}

	// Demo should have the expected number of accounts.
	if len(accounts) != 3 {
		t.Fatalf("demo accounts = %d, want 3", len(accounts))
	}
}

func TestListTransactionsExcludesRemovedByDefault(t *testing.T) {
	ctx := context.Background()
	db, err := OpenDemo(ctx)
	if err != nil {
		t.Fatalf("open demo: %v", err)
	}
	defer func() { _ = db.Close() }()

	txs, err := db.ListTransactions(ctx, &TransactionListQuery{Limit: 100})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, tx := range txs {
		if tx.Removed {
			t.Fatalf("removed transaction %s should be excluded by default", tx.ID)
		}
	}
	// Demo has 5 transactions total, 1 removed → should get 4.
	if len(txs) != 4 {
		t.Fatalf("count = %d, want 4 (demo has 5 txs, 1 removed)", len(txs))
	}
}

func TestListTransactionsPreservesNullableSourceFields(t *testing.T) {
	ctx := context.Background()
	db, err := OpenDemo(ctx)
	if err != nil {
		t.Fatalf("open demo: %v", err)
	}
	defer func() { _ = db.Close() }()

	txs, err := db.ListTransactions(ctx, &TransactionListQuery{RemovedMode: RemovedInclude, Limit: 100})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	byID := make(map[string]int, len(txs))
	for i := range txs {
		byID[txs[i].ID] = i
	}
	coffee := txs[byID["tx_demo_coffee"]]
	if coffee.AuthorizedDate == nil || *coffee.AuthorizedDate != "2026-05-10" {
		t.Fatalf("authorized date = %v, want 2026-05-10", coffee.AuthorizedDate)
	}
	if coffee.CategoryID != nil {
		t.Fatalf("category id = %v, want nil", *coffee.CategoryID)
	}
	if coffee.CategoryName == nil || *coffee.CategoryName != "Restaurants" {
		t.Fatalf("category name = %v, want Restaurants", coffee.CategoryName)
	}
	if coffee.ProviderCategory == nil || *coffee.ProviderCategory != "Food and Drink" {
		t.Fatalf("provider category = %v, want Food and Drink", coffee.ProviderCategory)
	}
	if coffee.Source.Provider == nil || *coffee.Source.Provider != "plaid" {
		t.Fatalf("provider = %v, want plaid", coffee.Source.Provider)
	}
	if coffee.Source.ProviderItemID == nil || *coffee.Source.ProviderItemID != "pi_demo_plaid" {
		t.Fatalf("provider item = %v, want pi_demo_plaid", coffee.Source.ProviderItemID)
	}
	if coffee.Source.ProviderExternalItemID == nil || *coffee.Source.ProviderExternalItemID != "item_demo_plaid" {
		t.Fatalf("external item = %v, want item_demo_plaid", coffee.Source.ProviderExternalItemID)
	}
	if coffee.Source.InstitutionID == nil || *coffee.Source.InstitutionID != "inst_demo_chase" {
		t.Fatalf("institution = %v, want inst_demo_chase", coffee.Source.InstitutionID)
	}
	if coffee.Source.ProviderAccountID == nil || *coffee.Source.ProviderAccountID != "plaid_checking_1" {
		t.Fatalf("provider account = %v, want plaid_checking_1", coffee.Source.ProviderAccountID)
	}
	if coffee.Source.ProviderTransactionID == nil || *coffee.Source.ProviderTransactionID != "plaid_tx_coffee" {
		t.Fatalf("provider transaction = %v, want plaid_tx_coffee", coffee.Source.ProviderTransactionID)
	}
	if coffee.Source.ImportSourceID != nil || coffee.Source.ImportBatchID != nil {
		t.Fatalf("import source fields = %v/%v, want nil", coffee.Source.ImportSourceID, coffee.Source.ImportBatchID)
	}
	if len(coffee.Tags) != 2 || coffee.Tags[0].Name != "review" || coffee.Tags[1].Name != "travel" {
		t.Fatalf("tags = %v, want review then travel", coffee.Tags)
	}
	if len(coffee.TagIDs) != 2 || coffee.TagIDs[0] != "tag_demo_review" || coffee.TagIDs[1] != "tag_demo_travel" {
		t.Fatalf("tag ids = %v", coffee.TagIDs)
	}

	cash := txs[byID["tx_demo_cash_adjustment"]]
	if cash.CategoryName != nil || cash.ProviderCategory != nil || cash.Note == nil || *cash.Note != "Manual balance correction." {
		t.Fatalf("cash nullable fields not preserved: %#v", cash)
	}
	if cash.Source.Provider != nil || cash.Source.ProviderItemID != nil || cash.Source.ProviderAccountID != nil {
		t.Fatalf("cash provider fields = %#v, want nil", cash.Source)
	}
	if len(cash.Tags) != 0 || len(cash.TagIDs) != 0 || cash.Tags == nil || cash.TagIDs == nil {
		t.Fatalf("cash tags = %#v/%#v, want non-nil empty slices", cash.Tags, cash.TagIDs)
	}
	if cash.AccountName != "Wallet" {
		t.Fatalf("cash account name = %q, want Wallet", cash.AccountName)
	}
}

func TestListTransactionsHydratesTagsAcrossChunks(t *testing.T) {
	ctx := context.Background()
	db, err := OpenDemo(ctx)
	if err != nil {
		t.Fatalf("open demo: %v", err)
	}
	defer func() { _ = db.Close() }()

	const batchID = "batch_tags_chunk"
	txs, hashes := batchImportFixture(batchID, 251)
	inserted, _, err := db.UpsertImportedTransactions(ctx, txs, hashes)
	if err != nil {
		t.Fatalf("upsert imported transactions: %v", err)
	}
	for i, ok := range inserted {
		if !ok {
			t.Fatalf("transaction %d was not inserted", i)
		}
	}
	if _, err := db.db.ExecContext(ctx, `
INSERT INTO transaction_tags (transaction_id, tag_id, created_at)
SELECT id, 'tag_demo_review', '2026-06-01T00:00:00Z'
FROM transactions
WHERE import_batch_id = ?`, batchID); err != nil {
		t.Fatalf("tag imported transactions: %v", err)
	}

	listed, err := db.ListTransactions(ctx, &TransactionListQuery{RemovedMode: RemovedInclude, Limit: 300})
	if err != nil {
		t.Fatalf("list transactions: %v", err)
	}
	tagged := 0
	for _, tx := range listed {
		if tx.Source.ImportBatchID == nil || *tx.Source.ImportBatchID != batchID {
			continue
		}
		tagged++
		if len(tx.Tags) != 1 || tx.Tags[0].ID != "tag_demo_review" {
			t.Fatalf("tags for %s = %#v, want review tag", tx.ID, tx.Tags)
		}
		if len(tx.TagIDs) != 1 || tx.TagIDs[0] != "tag_demo_review" {
			t.Fatalf("tag ids for %s = %#v, want review tag", tx.ID, tx.TagIDs)
		}
	}
	if tagged != 251 {
		t.Fatalf("tagged imported transactions = %d, want 251", tagged)
	}
}
