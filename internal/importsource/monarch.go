package importsource

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/thedavidweng/money/internal/core"
)

// MonarchImporter reads Monarch JSON exports and maps them to canonical records.
// Expected JSON shape:
//
//	{
//	  "accounts": [...],
//	  "transactions": [...]
//	}
//
// Each account has: id, name, type, subtype, balance, currency.
// Each transaction has: id, account_id, date, amount, name, merchant_name, category, pending.
type MonarchImporter struct{}

func (m *MonarchImporter) Name() string {
	return "monarch"
}

func (m *MonarchImporter) Import(ctx context.Context, store ImportStore, batchID string, r io.Reader) (Result, error) {
	payload, err := parseMonarchPayload(r)
	if err != nil {
		return Result{}, ImportError{Code: "INVALID_JSON", Message: err.Error()}
	}

	result := Result{}
	writer := newTxBatchWriter(ctx, store, &result, monarchTxBatchWriter)
	state := monarchImportState{
		ctx:    ctx,
		store:  store,
		result: &result,
		writer: &writer,
		now:    time.Now().UTC().Format(time.RFC3339),
		source: importProvenance("monarch", batchID),
	}
	if err := state.importAccounts(payload.accounts); err != nil {
		return result, err
	}
	for i := 0; i < payload.transactions.rowCount(); i++ {
		if err := state.processTransaction(payload.transactions.at(i)); err != nil {
			return result, err
		}
	}
	if err := writer.flush(); err != nil {
		return result, err
	}

	return result, nil
}

type monarchImportState struct {
	ctx          context.Context
	store        ImportStore
	result       *Result
	writer       *txBatchWriter
	now          string
	source       core.Source
	accountIDMap map[string]string
}

func (s *monarchImportState) importAccounts(accounts []monarchAccount) error {
	s.accountIDMap = make(map[string]string, len(accounts))
	for _, ma := range accounts {
		localID, err := core.NewLocalID("acc_")
		if err != nil {
			return ImportError{Code: "ID_GENERATION_FAILED", Message: err.Error()}
		}
		s.accountIDMap[ma.ID] = localID

		acc := core.Account{
			ID:                       localID,
			Name:                     ma.Name,
			Type:                     mapMonarchType(ma.Type),
			Subtype:                  ma.Subtype,
			CurrentBalanceMinorUnits: int64(ma.Balance * 100),
			Currency:                 ma.Currency,
			Source:                   s.source,
			UpdatedAt:                s.now,
		}
		if err := s.store.UpsertImportedAccount(s.ctx, &acc); err != nil {
			return ImportError{Code: "ACCOUNT_WRITE_FAILED", Message: err.Error()}
		}
		s.result.AccountsImported++
	}
	return nil
}

func (s *monarchImportState) processTransaction(mt *monarchParsedTransaction) error {
	accountID, ok := s.accountIDMap[mt.AccountID]
	if !ok {
		return ImportError{Code: "UNKNOWN_ACCOUNT", Message: fmt.Sprintf("transaction references unknown account %q", mt.AccountID)}
	}

	txID, err := core.NewLocalID("tx_")
	if err != nil {
		return ImportError{Code: "ID_GENERATION_FAILED", Message: err.Error()}
	}
	tx := core.Transaction{
		ID:               txID,
		AccountID:        accountID,
		Date:             mt.Date,
		AmountMinorUnits: mt.AmountMinor,
		Currency:         mt.Currency,
		Name:             mt.Name,
		MerchantName:     mt.MerchantName,
		Pending:          mt.Pending,
		CategorySource:   "import",
		Source:           s.source,
		LastChangedAt:    s.now,
	}
	if mt.Category != "" {
		tx.CategoryName = &mt.Category
	}
	return s.writer.add(&tx, mt.RowHash, 0)
}

type monarchAccount struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Type     string  `json:"type"`
	Subtype  string  `json:"subtype"`
	Balance  float64 `json:"balance"`
	Currency string  `json:"currency"`
}

type monarchTransaction struct {
	ID           string  `json:"id"`
	AccountID    string  `json:"account_id"`
	Date         string  `json:"date"`
	Amount       float64 `json:"amount"`
	Currency     string  `json:"currency"`
	Name         string  `json:"name"`
	MerchantName string  `json:"merchant_name"`
	Category     string  `json:"category"`
	Pending      bool    `json:"pending"`
}

type monarchParsedTransaction struct {
	AccountID    string
	Date         string
	AmountMinor  int64
	Currency     string
	Name         string
	MerchantName string
	Category     string
	Pending      bool
	RowHash      string
}

type monarchParsedPayload struct {
	accounts     []monarchAccount
	transactions importRows[monarchParsedTransaction]
}

func parseMonarchPayload(r io.Reader) (monarchParsedPayload, error) {
	decoder := json.NewDecoder(r)
	token, err := decoder.Token()
	if err != nil {
		return monarchParsedPayload{}, err
	}
	if token == nil {
		return monarchParsedPayload{}, nil
	}
	delim, ok := token.(json.Delim)
	if !ok || delim != '{' {
		return monarchParsedPayload{}, fmt.Errorf("expected Monarch export object")
	}

	payload := monarchParsedPayload{
		accounts: make([]monarchAccount, 0, initialImportAccountsCapacity),
	}
	hasher := newRowHasher()
	interner := newStringInterner()
	for decoder.More() {
		keyToken, err := decoder.Token()
		if err != nil {
			return monarchParsedPayload{}, err
		}
		key, ok := keyToken.(string)
		if !ok {
			return monarchParsedPayload{}, fmt.Errorf("expected Monarch export key")
		}
		switch {
		case strings.EqualFold(key, "accounts"):
			payload.accounts = payload.accounts[:0]
			if err := decodeMonarchAccounts(decoder, &payload.accounts, interner); err != nil {
				return monarchParsedPayload{}, err
			}
		case strings.EqualFold(key, "transactions"):
			payload.transactions.reset()
			if err := decodeMonarchTransactions(decoder, &payload.transactions, &hasher, interner); err != nil {
				return monarchParsedPayload{}, err
			}
		default:
			var ignored json.RawMessage
			if err := decoder.Decode(&ignored); err != nil {
				return monarchParsedPayload{}, err
			}
		}
	}
	if _, err := decoder.Token(); err != nil {
		return monarchParsedPayload{}, err
	}
	return payload, nil
}

func decodeMonarchAccounts(decoder *json.Decoder, accounts *[]monarchAccount, interner stringInterner) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	if token == nil {
		return nil
	}
	delim, ok := token.(json.Delim)
	if !ok || delim != '[' {
		return fmt.Errorf("expected Monarch accounts array")
	}
	for decoder.More() {
		rows, account := growImportRow(*accounts)
		*accounts = rows
		*account = monarchAccount{}
		if err := decoder.Decode(account); err != nil {
			return err
		}
		account.ID = interner.intern(account.ID)
		account.Name = interner.intern(account.Name)
		account.Currency = interner.intern(account.Currency)
	}
	_, err = decoder.Token()
	return err
}

func decodeMonarchTransactions(decoder *json.Decoder, transactions *importRows[monarchParsedTransaction], hasher *rowHasher, interner stringInterner) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	if token == nil {
		return nil
	}
	delim, ok := token.(json.Delim)
	if !ok || delim != '[' {
		return fmt.Errorf("expected Monarch transactions array")
	}
	var row monarchTransaction
	for decoder.More() {
		row = monarchTransaction{}
		if err := decoder.Decode(&row); err != nil {
			return err
		}
		amountMinor := int64(row.Amount * 100)
		parsed := transactions.grow()
		parsed.AccountID = interner.intern(row.AccountID)
		parsed.Date = interner.intern(row.Date)
		parsed.AmountMinor = amountMinor
		parsed.Currency = interner.intern(row.Currency)
		parsed.Name = row.Name
		parsed.MerchantName = row.MerchantName
		parsed.Category = interner.intern(row.Category)
		parsed.Pending = row.Pending
		parsed.RowHash = hasher.monarchRow(&row, amountMinor)
	}
	_, err = decoder.Token()
	return err
}

func mapMonarchType(monarchType string) string {
	switch monarchType {
	case "CHECKING", "SAVINGS":
		return "depository"
	case "CREDIT_CARD":
		return "credit"
	case "INVESTMENT":
		return "investment"
	case "LOAN", "MORTGAGE":
		return "loan"
	case "PROPERTY":
		return "property"
	case "VEHICLE":
		return "vehicle"
	default:
		return "other_asset"
	}
}
