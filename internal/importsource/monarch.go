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
	decoder := json.NewDecoder(r)
	token, err := decoder.Token()
	if err != nil {
		return Result{}, ImportError{Code: "INVALID_JSON", Message: err.Error()}
	}
	if token == nil {
		return Result{}, nil
	}
	delim, ok := token.(json.Delim)
	if !ok || delim != '{' {
		return Result{}, ImportError{Code: "INVALID_JSON", Message: "expected Monarch export object"}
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
		hasher: newRowHasher(),
	}
	var pendingAccounts []monarchAccount
	hasPendingAccounts := false

	for decoder.More() {
		keyToken, err := decoder.Token()
		if err != nil {
			return result, ImportError{Code: "INVALID_JSON", Message: err.Error()}
		}
		key, ok := keyToken.(string)
		if !ok {
			return result, ImportError{Code: "INVALID_JSON", Message: "expected Monarch export key"}
		}
		switch {
		case strings.EqualFold(key, "accounts"):
			accounts, err := decodeMonarchAccounts(decoder)
			if err != nil {
				return result, ImportError{Code: "INVALID_JSON", Message: err.Error()}
			}
			pendingAccounts = accounts
			hasPendingAccounts = true
		case strings.EqualFold(key, "transactions"):
			if hasPendingAccounts {
				if err := state.importAccounts(pendingAccounts); err != nil {
					return result, err
				}
				pendingAccounts = nil
				hasPendingAccounts = false
			}
			if state.accountsReady {
				err = decodeMonarchTransactions(decoder, &state.hasher, state.processTransaction)
			} else {
				state.bufferedTransactions = state.bufferedTransactions[:0]
				err = decodeMonarchTransactions(decoder, &state.hasher, state.bufferTransaction)
			}
			if err != nil {
				if importErr, ok := err.(ImportError); ok {
					return result, importErr
				}
				return result, ImportError{Code: "INVALID_JSON", Message: err.Error()}
			}
		default:
			var ignored json.RawMessage
			if err := decoder.Decode(&ignored); err != nil {
				return result, ImportError{Code: "INVALID_JSON", Message: err.Error()}
			}
		}
	}
	if _, err := decoder.Token(); err != nil {
		return result, ImportError{Code: "INVALID_JSON", Message: err.Error()}
	}

	if hasPendingAccounts {
		if err := state.importAccounts(pendingAccounts); err != nil {
			return result, err
		}
	}
	for i := range state.bufferedTransactions {
		if err := state.processTransaction(&state.bufferedTransactions[i]); err != nil {
			return result, err
		}
	}
	if err := writer.flush(); err != nil {
		return result, err
	}

	return result, nil
}

// Intern category headers without letting distinct categories make streaming memory unbounded.
const monarchCategoryCacheSize = 1024

type monarchImportState struct {
	ctx                  context.Context
	store                ImportStore
	result               *Result
	writer               *txBatchWriter
	now                  string
	source               core.Source
	hasher               rowHasher
	accountIDMap         map[string]string
	accountsReady        bool
	bufferedTransactions []monarchParsedTransaction
	categories           map[string]*string
	lastCategory         string
	lastCategoryPointer  *string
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
	s.accountsReady = true
	return nil
}

func (s *monarchImportState) bufferTransaction(mt *monarchParsedTransaction) error {
	s.bufferedTransactions = append(s.bufferedTransactions, *mt)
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
		tx.CategoryName = s.categoryPointer(mt.Category)
	}
	if s.writer.useBatchStore() {
		return s.writer.addBatch(&tx, mt.RowHash, 0)
	}
	return s.writer.addSingular(tx, mt.RowHash, 0)
}

func (s *monarchImportState) categoryPointer(value string) *string {
	if value == s.lastCategory {
		return s.lastCategoryPointer
	}
	if pointer, ok := s.categories[value]; ok {
		s.lastCategory = value
		s.lastCategoryPointer = pointer
		return pointer
	}
	if s.categories == nil {
		s.categories = make(map[string]*string)
	}
	if len(s.categories) >= monarchCategoryCacheSize {
		clear(s.categories)
	}
	pointer := new(string)
	*pointer = value
	s.categories[value] = pointer
	s.lastCategory = value
	s.lastCategoryPointer = pointer
	return pointer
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

func decodeMonarchAccounts(decoder *json.Decoder) ([]monarchAccount, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	if token == nil {
		return nil, nil
	}
	delim, ok := token.(json.Delim)
	if !ok || delim != '[' {
		return nil, fmt.Errorf("expected Monarch accounts array")
	}
	var accounts []monarchAccount
	for decoder.More() {
		var account monarchAccount
		if err := decoder.Decode(&account); err != nil {
			return nil, err
		}
		accounts = append(accounts, account)
	}
	if _, err := decoder.Token(); err != nil {
		return nil, err
	}
	return accounts, nil
}

func decodeMonarchTransactions(decoder *json.Decoder, hasher *rowHasher, accept func(*monarchParsedTransaction) error) error {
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
	var parsed monarchParsedTransaction
	for decoder.More() {
		row = monarchTransaction{}
		if err := decoder.Decode(&row); err != nil {
			return err
		}
		parsed = monarchParsedTransaction{
			AccountID:    row.AccountID,
			Date:         row.Date,
			AmountMinor:  int64(row.Amount * 100),
			Currency:     row.Currency,
			Name:         row.Name,
			MerchantName: row.MerchantName,
			Category:     row.Category,
			Pending:      row.Pending,
			RowHash:      hasher.monarchRow(&row),
		}
		if err := accept(&parsed); err != nil {
			return err
		}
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
