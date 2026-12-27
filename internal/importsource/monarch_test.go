package importsource

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"testing"
)

func monarchBenchInput(count int) string {
	var input strings.Builder
	input.WriteString(`{"accounts":[{"id":"m_acc","name":"Bank","type":"CHECKING","subtype":"","balance":100,"currency":"USD"}],"transactions":[`)
	for i := 0; i < count; i++ {
		if i > 0 {
			input.WriteByte(',')
		}
		fmt.Fprintf(&input, `{"id":"m_tx_%d","account_id":"m_acc","date":"2026-05-01","amount":-%d.00,"currency":"USD","name":"Test %d","merchant_name":"Test","category":"","pending":false}`, i, i+1, i)
	}
	input.WriteString(`]}`)
	return input.String()
}

func TestMonarchImporter_Import_UsesBatchStoreIn500RowChunks(t *testing.T) {
	store := &mockBatchImportStore{inserted: true}

	result, err := (&MonarchImporter{}).Import(context.Background(), store, "batch1", strings.NewReader(monarchBenchInput(501)))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.TransactionsImported != 501 {
		t.Fatalf("TransactionsImported = %d, want 501", result.TransactionsImported)
	}
	if len(store.batchSizes) != 2 || store.batchSizes[0] != 500 || store.batchSizes[1] != 1 {
		t.Fatalf("batch sizes = %v, want [500 1]", store.batchSizes)
	}
	if store.singularCalls != 0 {
		t.Fatalf("singular calls = %d, want 0", store.singularCalls)
	}
}

func TestMonarchImporter_Import_UsesSingularFallbackWithoutBatchStore(t *testing.T) {
	store := &countingSingularStore{mockImportStore: mockImportStore{inserted: true}}

	result, err := (&MonarchImporter{}).Import(context.Background(), store, "batch1", strings.NewReader(monarchBenchInput(2)))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.TransactionsImported != 2 {
		t.Fatalf("TransactionsImported = %d, want 2", result.TransactionsImported)
	}
	if store.singularCalls != 2 {
		t.Fatalf("singular calls = %d, want 2", store.singularCalls)
	}
}

func TestMonarchImporter_Import_CaseInsensitiveTopLevelKeys(t *testing.T) {
	input := `{"Accounts":[{"id":"m_acc","name":"Bank","type":"CHECKING","subtype":"","balance":100,"currency":"USD"}],"Transactions":[{"id":"m_tx","account_id":"m_acc","date":"2026-05-01","amount":-1,"currency":"USD","name":"Test","merchant_name":"Test","category":"","pending":false}]}`
	store := &mockImportStore{inserted: true}

	result, err := (&MonarchImporter{}).Import(context.Background(), store, "batch1", strings.NewReader(input))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.AccountsImported != 1 || result.TransactionsImported != 1 {
		t.Fatalf("imported %d accounts and %d transactions, want 1 and 1", result.AccountsImported, result.TransactionsImported)
	}
}

func TestMonarchImporter_Import_BuffersTransactionsWhenAccountsComeLater(t *testing.T) {
	input := `{"transactions":[{"id":"m_tx","account_id":"m_acc","date":"2026-05-01","amount":-1,"currency":"USD","name":"Test","merchant_name":"Test","category":"Coffee","pending":false}],"accounts":[{"id":"m_acc","name":"Bank","type":"CHECKING","subtype":"","balance":100,"currency":"USD"}]}`
	store := &mockImportStore{inserted: true}

	result, err := (&MonarchImporter{}).Import(context.Background(), store, "batch1", strings.NewReader(input))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.AccountsImported != 1 || result.TransactionsImported != 1 {
		t.Fatalf("imported %d accounts and %d transactions, want 1 and 1", result.AccountsImported, result.TransactionsImported)
	}
	if len(store.transactions) != 1 || store.transactions[0].AccountID != store.accounts[0].ID {
		t.Fatalf("transaction account mismatch: %#v", store.transactions)
	}
	if store.transactions[0].CategoryName == nil || *store.transactions[0].CategoryName != "Coffee" {
		t.Fatalf("category = %v, want Coffee", store.transactions[0].CategoryName)
	}
}

func TestMonarchImporter_Import_InvalidLateJSONWritesNothing(t *testing.T) {
	var input strings.Builder
	input.WriteString(`{"accounts":[{"id":"m_acc","name":"Bank","type":"CHECKING","subtype":"","balance":100,"currency":"USD"}],"transactions":[`)
	for i := 0; i < 501; i++ {
		if i > 0 {
			input.WriteByte(',')
		}
		fmt.Fprintf(&input, `{"id":"m_tx_%d","account_id":"m_acc","date":"2026-05-01","amount":-1,"currency":"USD","name":"Test","merchant_name":"Test","category":"Coffee","pending":false}`, i)
	}
	input.WriteString(`],}`)
	store := &mockBatchImportStore{inserted: true}

	_, err := (&MonarchImporter{}).Import(context.Background(), store, "batch1", strings.NewReader(input.String()))
	importErr, ok := err.(ImportError)
	if !ok || importErr.Code != "INVALID_JSON" {
		t.Fatalf("err = %v, want INVALID_JSON", err)
	}
	if len(store.accounts) != 0 || len(store.transactions) != 0 {
		t.Fatalf("invalid import wrote %d accounts, %d transactions; want zero", len(store.accounts), len(store.transactions))
	}
}

func TestMonarchImporter_Import_RepeatedTransactionsUsesLastSection(t *testing.T) {
	input := `{"accounts":[{"id":"m_acc","name":"Bank","type":"CHECKING","subtype":"","balance":100,"currency":"USD"}],"transactions":[{"id":"m_tx","account_id":"m_acc","date":"2026-05-01","amount":-1,"currency":"USD","name":"Test","merchant_name":"Test","category":"Coffee","pending":false}],"Transactions":[]}`
	store := &mockImportStore{inserted: true}

	result, err := (&MonarchImporter{}).Import(context.Background(), store, "batch1", strings.NewReader(input))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.AccountsImported != 1 || result.TransactionsImported != 0 {
		t.Fatalf("imported %d accounts and %d transactions, want 1 and 0", result.AccountsImported, result.TransactionsImported)
	}
	if len(store.transactions) != 0 {
		t.Fatalf("transactions written = %d, want 0", len(store.transactions))
	}
}

func TestParseMonarchPayload_RepeatedAccountsNullDoesNotReuseStaleRow(t *testing.T) {
	input := `{"accounts":[{"id":"m_acc","name":"Bank","type":"CHECKING","subtype":"","balance":100,"currency":"USD"}],"accounts":[null],"transactions":[]}`

	payload, err := parseMonarchPayload(strings.NewReader(input))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(payload.accounts) != 1 {
		t.Fatalf("accounts decoded = %d, want 1", len(payload.accounts))
	}
	if payload.accounts[0].ID != "" || payload.accounts[0].Name != "" {
		t.Fatalf("null account reused stale row: %#v", payload.accounts[0])
	}
}

func TestMonarchImporter_Import_CategoryPointersRemainStableAcrossBatches(t *testing.T) {
	var input strings.Builder
	input.WriteString(`{"accounts":[{"id":"m_acc","name":"Bank","type":"CHECKING","subtype":"","balance":100,"currency":"USD"}],"transactions":[`)
	for i := 0; i < 1100; i++ {
		if i > 0 {
			input.WriteByte(',')
		}
		fmt.Fprintf(&input, `{"id":"m_tx_%d","account_id":"m_acc","date":"2026-05-01","amount":-1,"currency":"USD","name":"Test","merchant_name":"Test","category":"Category %d","pending":false}`, i, i)
	}
	input.WriteString(`]}`)
	store := &mockBatchImportStore{inserted: true}

	if _, err := (&MonarchImporter{}).Import(context.Background(), store, "batch1", strings.NewReader(input.String())); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := *store.transactions[0].CategoryName; got != "Category 0" {
		t.Fatalf("first category = %q, want Category 0", got)
	}
	if got := *store.transactions[1099].CategoryName; got != "Category 1099" {
		t.Fatalf("last category = %q, want Category 1099", got)
	}
}

func TestMonarchImporter_Import_SingularFallbackWritesRowsBeforeUnknownAccount(t *testing.T) {
	input := `{"accounts":[{"id":"m_acc","name":"Bank","type":"CHECKING","subtype":"","balance":100,"currency":"USD"}],"transactions":[{"id":"m_tx1","account_id":"m_acc","date":"2026-05-01","amount":-1,"currency":"USD","name":"Test","merchant_name":"Test","category":"","pending":false},{"id":"m_tx2","account_id":"missing","date":"2026-05-01","amount":-2,"currency":"USD","name":"Test 2","merchant_name":"Test","category":"","pending":false}]}`
	store := &countingSingularStore{mockImportStore: mockImportStore{inserted: true}}

	result, err := (&MonarchImporter{}).Import(context.Background(), store, "batch1", strings.NewReader(input))
	importErr, ok := err.(ImportError)
	if !ok || importErr.Code != "UNKNOWN_ACCOUNT" {
		t.Fatalf("err = %v, want UNKNOWN_ACCOUNT", err)
	}
	if result.TransactionsImported != 1 {
		t.Fatalf("TransactionsImported = %d, want 1", result.TransactionsImported)
	}
	if len(store.transactions) != 1 {
		t.Fatalf("transactions written = %d, want 1", len(store.transactions))
	}
}

func TestMonarchImporter_ImportFullFlowWithAccountsAndTransactions(t *testing.T) {
	json := `{
		"accounts": [
			{"id": "m_acc1", "name": "Chase Checking", "type": "CHECKING", "subtype": "checking", "balance": 5000.50, "currency": "USD"},
			{"id": "m_acc2", "name": "Amex Gold", "type": "CREDIT_CARD", "subtype": "credit", "balance": -1200.00, "currency": "USD"}
		],
		"transactions": [
			{"id": "m_tx1", "account_id": "m_acc1", "date": "2026-05-01", "amount": -4.50, "currency": "USD", "name": "STARBUCKS", "merchant_name": "Starbucks", "category": "Coffee", "pending": false},
			{"id": "m_tx2", "account_id": "m_acc1", "date": "2026-05-02", "amount": -120.00, "currency": "USD", "name": "AMAZON", "merchant_name": "Amazon", "category": "Shopping", "pending": false},
			{"id": "m_tx3", "account_id": "m_acc2", "date": "2026-05-03", "amount": -85.00, "currency": "USD", "name": "WHOLE FOODS", "merchant_name": "Whole Foods", "category": "Groceries", "pending": true}
		]
	}`
	store := &mockImportStore{inserted: true}
	m := &MonarchImporter{}

	result, err := m.Import(context.Background(), store, "batch_monarch", strings.NewReader(json))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.AccountsImported != 2 {
		t.Fatalf("AccountsImported = %d, want 2", result.AccountsImported)
	}
	if result.TransactionsImported != 3 {
		t.Fatalf("TransactionsImported = %d, want 3", result.TransactionsImported)
	}
	if result.DuplicatesSkipped != 0 {
		t.Fatalf("DuplicatesSkipped = %d, want 0", result.DuplicatesSkipped)
	}

	// Verify accounts were stored with correct types.
	if len(store.accounts) != 2 {
		t.Fatalf("accounts stored = %d, want 2", len(store.accounts))
	}
	// Monarch CHECKING → depository.
	if store.accounts[0].Type != "depository" {
		t.Fatalf("account 0 type = %q, want %q", store.accounts[0].Type, "depository")
	}
	// Monarch CREDIT_CARD → credit.
	if store.accounts[1].Type != "credit" {
		t.Fatalf("account 1 type = %q, want %q", store.accounts[1].Type, "credit")
	}

	// Verify account balance conversion.
	if store.accounts[0].CurrentBalanceMinorUnits != 500050 {
		t.Fatalf("account 0 balance = %d, want 500050", store.accounts[0].CurrentBalanceMinorUnits)
	}

	// Verify transactions have correct account IDs.
	if len(store.transactions) != 3 {
		t.Fatalf("transactions stored = %d, want 3", len(store.transactions))
	}
	acc1ID := store.accounts[0].ID
	acc2ID := store.accounts[1].ID
	if store.transactions[0].AccountID != acc1ID {
		t.Fatalf("tx 0 account = %q, want %q", store.transactions[0].AccountID, acc1ID)
	}
	if store.transactions[2].AccountID != acc2ID {
		t.Fatalf("tx 2 account = %q, want %q", store.transactions[2].AccountID, acc2ID)
	}

	// Verify transaction with category.
	if store.transactions[0].CategoryName == nil || *store.transactions[0].CategoryName != "Coffee" {
		t.Fatalf("tx 0 category = %v, want %q", store.transactions[0].CategoryName, "Coffee")
	}

	// Verify pending flag.
	if !store.transactions[2].Pending {
		t.Fatal("tx 3 should be pending")
	}

	// Verify source metadata.
	if store.accounts[0].Source.Kind != "import" {
		t.Fatalf("account source kind = %q, want %q", store.accounts[0].Source.Kind, "import")
	}
	if store.accounts[0].Source.ImportSourceID == nil || *store.accounts[0].Source.ImportSourceID != "monarch" {
		t.Fatalf("account import source = %v, want monarch", store.accounts[0].Source.ImportSourceID)
	}
}

func TestMonarchImporter_ImportDuplicateTransactions(t *testing.T) {
	json := `{
		"accounts": [{"id": "m_dup_acc", "name": "Bank", "type": "CHECKING", "subtype": "", "balance": 100, "currency": "USD"}],
		"transactions": [
			{"id": "m_dup_tx", "account_id": "m_dup_acc", "date": "2026-05-01", "amount": -10.00, "currency": "USD", "name": "Test", "merchant_name": "Test", "category": "", "pending": false}
		]
	}`
	store := &mockImportStore{inserted: false} // simulate duplicate
	m := &MonarchImporter{}

	result, err := m.Import(context.Background(), store, "batch_dup", strings.NewReader(json))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.TransactionsImported != 0 {
		t.Fatalf("TransactionsImported = %d, want 0", result.TransactionsImported)
	}
	if result.DuplicatesSkipped != 1 {
		t.Fatalf("DuplicatesSkipped = %d, want 1", result.DuplicatesSkipped)
	}
}

func TestMonarchImporter_ImportTransactionReferencesUnknownAccount(t *testing.T) {
	json := `{
		"accounts": [{"id": "m_known", "name": "Bank", "type": "CHECKING", "subtype": "", "balance": 100, "currency": "USD"}],
		"transactions": [
			{"id": "m_orphan", "account_id": "m_unknown", "date": "2026-05-01", "amount": -10.00, "currency": "USD", "name": "Test", "merchant_name": "Test", "category": "", "pending": false}
		]
	}`
	store := &mockImportStore{inserted: true}
	m := &MonarchImporter{}

	_, err := m.Import(context.Background(), store, "batch_orphan", strings.NewReader(json))
	if err == nil {
		t.Fatal("expected error for unknown account reference")
	}
	importErr, ok := err.(ImportError)
	if !ok {
		t.Fatalf("err = %T, want ImportError", err)
	}
	if importErr.Code != "UNKNOWN_ACCOUNT" {
		t.Fatalf("code = %q, want %q", importErr.Code, "UNKNOWN_ACCOUNT")
	}
}

func TestMonarchImporter_ImportInvalidJSON(t *testing.T) {
	store := &mockImportStore{}
	m := &MonarchImporter{}

	_, err := m.Import(context.Background(), store, "batch_bad", strings.NewReader("{invalid"))
	if err == nil {
		t.Fatal("expected error for invalid JSON")
	}
	importErr, ok := err.(ImportError)
	if !ok {
		t.Fatalf("err = %T, want ImportError", err)
	}
	if importErr.Code != "INVALID_JSON" {
		t.Fatalf("code = %q, want %q", importErr.Code, "INVALID_JSON")
	}
}

func TestMonarchImporter_TypeMapping(t *testing.T) {
	tests := []struct {
		monarch string
		want    string
	}{
		{"CHECKING", "depository"},
		{"SAVINGS", "depository"},
		{"CREDIT_CARD", "credit"},
		{"INVESTMENT", "investment"},
		{"LOAN", "loan"},
		{"MORTGAGE", "loan"},
		{"PROPERTY", "property"},
		{"VEHICLE", "vehicle"},
		{"UNKNOWN_TYPE", "other_asset"},
	}
	for _, tt := range tests {
		got := mapMonarchType(tt.monarch)
		if got != tt.want {
			t.Errorf("mapMonarchType(%q) = %q, want %q", tt.monarch, got, tt.want)
		}
	}
}

func TestMonarchImporter_HashConsistency(t *testing.T) {
	mt := monarchTransaction{
		ID: "tx1", AccountID: "acc1", Date: "2026-05-01",
		Amount: -10.50, Currency: "USD", Name: "Test", Pending: false,
	}
	h1 := hashMonarchRow(&mt)
	h2 := hashMonarchRow(&mt)
	if h1 != h2 {
		t.Errorf("same input produced different hashes: %s != %s", h1, h2)
	}
	if h1 != "5c2e5914063c8cc22073cc307673bfee2b9e35bc0be9f60aafc79df749ee0184" {
		t.Errorf("hash = %q, want compatibility hash", h1)
	}

	// Different amount should produce different hash.
	mt2 := mt
	mt2.Amount = -20.00
	h3 := hashMonarchRow(&mt2)
	if h1 == h3 {
		t.Errorf("different amounts produced same hash: %s", h1)
	}
}

func TestMonarchImporter_HashLongFieldsFlushScratch(t *testing.T) {
	hasher := newRowHasher()
	for _, size := range []int{255, 256, 257, 511, 512, 513, 1000} {
		mt := monarchTransaction{
			ID: strings.Repeat("i", size), AccountID: "acc", Date: "2026-05-01",
			Amount: -10.5, Currency: "USD", Name: strings.Repeat("n", size), Pending: true,
		}
		var input strings.Builder
		input.WriteString(mt.ID)
		input.WriteByte('|')
		input.WriteString(mt.AccountID)
		input.WriteByte('|')
		input.WriteString(mt.Date)
		input.WriteByte('|')
		input.WriteString(strconv.FormatInt(int64(mt.Amount*100), 10))
		input.WriteByte('|')
		input.WriteString(mt.Currency)
		input.WriteByte('|')
		input.WriteString(mt.Name)
		input.WriteByte('|')
		input.WriteString(strconv.FormatBool(mt.Pending))
		sum := sha256.Sum256([]byte(input.String()))
		want := hex.EncodeToString(sum[:])
		if got := hasher.monarchRow(&mt, int64(mt.Amount*100)); got != want {
			t.Errorf("size %d hash = %q, want %q", size, got, want)
		}
	}
}

func TestMonarchImporter_EmptyTransactions(t *testing.T) {
	json := `{
		"accounts": [{"id": "m_empty", "name": "Bank", "type": "CHECKING", "subtype": "", "balance": 100, "currency": "USD"}],
		"transactions": []
	}`
	store := &mockImportStore{inserted: true}
	m := &MonarchImporter{}

	result, err := m.Import(context.Background(), store, "batch_empty", strings.NewReader(json))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.AccountsImported != 1 {
		t.Fatalf("AccountsImported = %d, want 1", result.AccountsImported)
	}
	if result.TransactionsImported != 0 {
		t.Fatalf("TransactionsImported = %d, want 0", result.TransactionsImported)
	}
}

func TestMonarchImporter_TransactionAmountConversion(t *testing.T) {
	json := `{
		"accounts": [{"id": "m_amt", "name": "Bank", "type": "CHECKING", "subtype": "", "balance": 100, "currency": "USD"}],
		"transactions": [
			{"id": "m_amt_tx", "account_id": "m_amt", "date": "2026-05-01", "amount": -1234.56, "currency": "USD", "name": "Big Purchase", "merchant_name": "Store", "category": "", "pending": false}
		]
	}`
	store := &mockImportStore{inserted: true}
	m := &MonarchImporter{}

	result, err := m.Import(context.Background(), store, "batch_amt", strings.NewReader(json))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.TransactionsImported != 1 {
		t.Fatalf("TransactionsImported = %d, want 1", result.TransactionsImported)
	}
	if store.transactions[0].AmountMinorUnits != -123456 {
		t.Fatalf("amount = %d, want -123456", store.transactions[0].AmountMinorUnits)
	}
}
