package importsource

import (
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/thedavidweng/money/internal/core"
)

// CSVImporter reads CSV files and maps them to canonical records.
// Expected columns: date, amount, name, currency, account_name (optional).
// Amount should use negative for outflow, positive for inflow.
type CSVImporter struct{}

func (c *CSVImporter) Name() string {
	return "csv"
}

func (c *CSVImporter) Import(ctx context.Context, store ImportStore, batchID string, r io.Reader) (Result, error) {
	reader := csv.NewReader(r)
	reader.TrimLeadingSpace = true

	headerRow, err := reader.Read()
	if err == io.EOF {
		return Result{}, ImportError{Code: "EMPTY_CSV", Message: "CSV has no data rows"}
	}
	if err != nil {
		return Result{}, ImportError{Code: "INVALID_CSV", Message: err.Error()}
	}

	// Parse every row before touching the store: a malformed record later in
	// the file must reject the import without leaving earlier rows written.
	var rows [][]string
	for {
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return Result{}, ImportError{Code: "INVALID_CSV", Message: err.Error()}
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return Result{}, ImportError{Code: "EMPTY_CSV", Message: "CSV has no data rows"}
	}

	headers := normalizeHeaders(headerRow)
	colIndex := make(map[string]int)
	for i, h := range headers {
		colIndex[h] = i
	}

	required := []string{"date", "amount", "name", "currency"}
	for _, col := range required {
		if _, ok := colIndex[col]; !ok {
			return Result{}, ImportError{Code: "MISSING_COLUMN", Message: fmt.Sprintf("required column %q not found", col)}
		}
	}
	dateIdx := colIndex["date"]
	amountIdx := colIndex["amount"]
	nameIdx := colIndex["name"]
	currencyIdx := colIndex["currency"]
	accountNameIdx, hasAccountName := colIndex["account_name"]

	var result Result
	accountsByName := make(map[string]core.Account)
	rowNum := 1

	cellAt := func(row []string, idx int) string {
		if idx >= len(row) {
			return ""
		}
		return strings.TrimSpace(row[idx])
	}

	for _, row := range rows {
		rowNum++
		if len(row) == 0 {
			continue
		}

		date := cellAt(row, dateIdx)
		amountStr := cellAt(row, amountIdx)
		name := cellAt(row, nameIdx)
		currency := cellAt(row, currencyIdx)
		accountName := ""
		if hasAccountName {
			accountName = cellAt(row, accountNameIdx)
		}
		if accountName == "" {
			accountName = "CSV Import"
		}

		amountMinor, err := parseCSVAmount(amountStr)
		if err != nil {
			result.DuplicatesSkipped++
			continue
		}

		acc, ok := accountsByName[accountName]
		if !ok {
			accID, err := core.NewLocalID("acc_")
			if err != nil {
				return result, err
			}
			acc = core.Account{
				ID:                       accID,
				Name:                     accountName,
				Type:                     "other_asset",
				CurrentBalanceMinorUnits: 0,
				Currency:                 currency,
				Source:                   core.Source{Kind: "import", ImportSourceID: new("csv"), ImportBatchID: new(batchID)},
			}
			if err := store.UpsertImportedAccount(ctx, &acc); err != nil {
				return result, fmt.Errorf("upsert account %q: %w", accountName, err)
			}
			accountsByName[accountName] = acc
			result.AccountsImported++
		}

		txID, err := core.NewLocalID("tx_")
		if err != nil {
			return result, err
		}

		rowHash := hashCSVRow(row)
		tx := core.Transaction{
			ID:               txID,
			AccountID:        acc.ID,
			Date:             date,
			AmountMinorUnits: amountMinor,
			Currency:         currency,
			Name:             name,
			CategorySource:   "none",
			Source:           core.Source{Kind: "import", ImportSourceID: new("csv"), ImportBatchID: new(batchID)},
		}

		inserted, possibleDups, err := store.UpsertImportedTransaction(ctx, &tx, rowHash)
		if err != nil {
			return result, fmt.Errorf("upsert transaction row %d: %w", rowNum, err)
		}
		if !inserted {
			result.DuplicatesSkipped++
			continue
		}
		result.TransactionsImported++
		if len(possibleDups) > 0 {
			result.PossibleDuplicates = append(result.PossibleDuplicates, txID)
		}
	}

	return result, nil
}

func normalizeHeaders(headers []string) []string {
	out := make([]string, len(headers))
	for i, h := range headers {
		h = strings.TrimSpace(strings.ToLower(h))
		h = strings.ReplaceAll(h, " ", "_")
		out[i] = h
	}
	return out
}

func getCell(row []string, colIndex map[string]int, col string) string {
	idx, ok := colIndex[col]
	if !ok || idx >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[idx])
}

func parseCSVAmount(amount string) (int64, error) {
	amount = strings.TrimSpace(amount)
	if amount == "" {
		return 0, fmt.Errorf("amount is empty")
	}
	var b strings.Builder
	b.Grow(len(amount))
	for _, r := range amount {
		switch r {
		case ',', '$', '\u00a3', '\u20ac':
		default:
			b.WriteRune(r)
		}
	}
	f, err := strconv.ParseFloat(b.String(), 64)
	if err != nil {
		return 0, fmt.Errorf("invalid amount %q", amount)
	}
	return int64(math.Round(f * 100)), nil
}

func hashCSVRow(row []string) string {
	h := sha256.New()
	for _, cell := range row {
		_, _ = h.Write([]byte(cell))
		_, _ = h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}
