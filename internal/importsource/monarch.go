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
	accountIDMap := make(map[string]string, len(payload.accounts))
	now := time.Now().UTC().Format(time.RFC3339)
	source := importProvenance("monarch", batchID)

	for _, ma := range payload.accounts {
		localID, err := core.NewLocalID("acc_")
		if err != nil {
			return result, ImportError{Code: "ID_GENERATION_FAILED", Message: err.Error()}
		}
		accountIDMap[ma.ID] = localID

		acc := core.Account{
			ID:                       localID,
			Name:                     ma.Name,
			Type:                     mapMonarchType(ma.Type),
			Subtype:                  ma.Subtype,
			CurrentBalanceMinorUnits: int64(ma.Balance * 100),
			Currency:                 ma.Currency,
			Source:                   source,
			UpdatedAt:                now,
		}
		if err := store.UpsertImportedAccount(ctx, &acc); err != nil {
			return result, ImportError{Code: "ACCOUNT_WRITE_FAILED", Message: err.Error()}
		}
		result.AccountsImported++
	}

	batchStore, useBatchStore := store.(BatchImportStore)
	txs := make([]core.Transaction, 0, importStoreBatchSize)
	rowHashes := make([]string, 0, importStoreBatchSize)
	recordOutcome := func(inserted bool, possibleDuplicates []string) {
		if inserted {
			result.TransactionsImported++
		} else {
			result.DuplicatesSkipped++
		}
		result.PossibleDuplicates = append(result.PossibleDuplicates, possibleDuplicates...)
	}

	flush := func() error {
		if len(txs) == 0 {
			return nil
		}
		inserted, possibleDuplicates, err := upsertImportedTransactionBatch(ctx, batchStore, txs, rowHashes)
		if err != nil {
			return ImportError{Code: "TRANSACTION_WRITE_FAILED", Message: err.Error()}
		}
		for i, wasInserted := range inserted {
			recordOutcome(wasInserted, possibleDuplicates[i])
		}
		txs = txs[:0]
		rowHashes = rowHashes[:0]
		return nil
	}

	for i := range payload.transactions {
		mt := &payload.transactions[i]
		accountID, ok := accountIDMap[mt.AccountID]
		if !ok {
			return result, ImportError{Code: "UNKNOWN_ACCOUNT", Message: fmt.Sprintf("transaction references unknown account %q", mt.AccountID)}
		}

		txID, err := core.NewLocalID("tx_")
		if err != nil {
			return result, ImportError{Code: "ID_GENERATION_FAILED", Message: err.Error()}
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
			Source:           source,
			LastChangedAt:    now,
		}
		if mt.Category != "" {
			tx.CategoryName = &mt.Category
		}
		if !useBatchStore {
			inserted, possibleDuplicates, err := store.UpsertImportedTransaction(ctx, &tx, mt.RowHash)
			if err != nil {
				return result, ImportError{Code: "TRANSACTION_WRITE_FAILED", Message: err.Error()}
			}
			recordOutcome(inserted, possibleDuplicates)
			continue
		}
		txs = append(txs, tx)
		rowHashes = append(rowHashes, mt.RowHash)
		if len(txs) == importStoreBatchSize {
			if err := flush(); err != nil {
				return result, err
			}
		}
	}
	if err := flush(); err != nil {
		return result, err
	}

	return result, nil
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
	transactions []monarchParsedTransaction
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

	var payload monarchParsedPayload
	hasher := newRowHasher()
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
			payload.accounts = nil
			if err := decodeMonarchAccounts(decoder, &payload.accounts); err != nil {
				return monarchParsedPayload{}, err
			}
		case strings.EqualFold(key, "transactions"):
			payload.transactions = nil
			if err := decodeMonarchTransactions(decoder, &payload.transactions, &hasher); err != nil {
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

func decodeMonarchAccounts(decoder *json.Decoder, accounts *[]monarchAccount) error {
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
		var account monarchAccount
		if err := decoder.Decode(&account); err != nil {
			return err
		}
		*accounts = append(*accounts, account)
	}
	_, err = decoder.Token()
	return err
}

func decodeMonarchTransactions(decoder *json.Decoder, transactions *[]monarchParsedTransaction, hasher *rowHasher) error {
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
	for decoder.More() {
		var row monarchTransaction
		if err := decoder.Decode(&row); err != nil {
			return err
		}
		*transactions = append(*transactions, monarchParsedTransaction{
			AccountID:    row.AccountID,
			Date:         row.Date,
			AmountMinor:  int64(row.Amount * 100),
			Currency:     row.Currency,
			Name:         row.Name,
			MerchantName: row.MerchantName,
			Category:     row.Category,
			Pending:      row.Pending,
			RowHash:      hasher.monarchRow(&row),
		})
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
