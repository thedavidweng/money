package importsource

import (
	"context"
	"encoding/csv"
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
	reader.ReuseRecord = true

	headerRow, err := reader.Read()
	if err == io.EOF {
		return Result{}, ImportError{Code: "EMPTY_CSV", Message: "CSV has no data rows"}
	}
	if err != nil {
		return Result{}, ImportError{Code: "INVALID_CSV", Message: err.Error()}
	}

	headers := normalizeHeaders(headerRow)
	colIndex := make(map[string]int, len(headers))
	for i, h := range headers {
		colIndex[h] = i
	}
	columns := csvColumns{
		date:        columnIndex(colIndex, "date"),
		amount:      columnIndex(colIndex, "amount"),
		name:        columnIndex(colIndex, "name"),
		currency:    columnIndex(colIndex, "currency"),
		accountName: columnIndex(colIndex, "account_name"),
	}

	missingColumn := ""
	for _, col := range []string{"date", "amount", "name", "currency"} {
		if _, ok := colIndex[col]; !ok {
			missingColumn = col
			break
		}
	}

	records, err := parseCSVRecords(reader, columns)
	if err != nil {
		return Result{}, ImportError{Code: "INVALID_CSV", Message: err.Error()}
	}
	if records.rowCount() == 0 {
		return Result{}, ImportError{Code: "EMPTY_CSV", Message: "CSV has no data rows"}
	}
	if missingColumn != "" {
		return Result{}, ImportError{Code: "MISSING_COLUMN", Message: fmt.Sprintf("required column %q not found", missingColumn)}
	}

	var result Result
	accountIDsByName := make(map[string]string)
	source := importProvenance("csv", batchID)
	writer := newTxBatchWriter(ctx, store, &result, csvTxBatchWriter)

	for i := 0; i < records.rowCount(); i++ {
		record := records.at(i)
		if !record.amountValid {
			result.DuplicatesSkipped++
			continue
		}

		accountID, ok := accountIDsByName[record.accountName]
		if !ok {
			accID, err := core.NewLocalID("acc_")
			if err != nil {
				return result, err
			}
			newAcc := core.Account{
				ID:                       accID,
				Name:                     record.accountName,
				Type:                     "other_asset",
				CurrentBalanceMinorUnits: 0,
				Currency:                 record.currency,
				Source:                   source,
			}
			if err := store.UpsertImportedAccount(ctx, &newAcc); err != nil {
				return result, fmt.Errorf("upsert account %q: %w", record.accountName, err)
			}
			accountIDsByName[record.accountName] = newAcc.ID
			accountID = newAcc.ID
			result.AccountsImported++
		}

		txID, err := core.NewLocalID("tx_")
		if err != nil {
			return result, err
		}
		tx := core.Transaction{
			ID:               txID,
			AccountID:        accountID,
			Date:             record.date,
			AmountMinorUnits: record.amountMinor,
			Currency:         record.currency,
			Name:             record.name,
			CategorySource:   "none",
			Source:           source,
		}
		if err := writer.add(&tx, record.rowHash, record.rowNumber); err != nil {
			return result, err
		}
	}
	if err := writer.flush(); err != nil {
		return result, err
	}

	return result, nil
}

type csvColumns struct {
	date        int
	amount      int
	name        int
	currency    int
	accountName int
}

type csvParsedRecord struct {
	rowNumber   int
	date        string
	amountMinor int64
	amountValid bool
	name        string
	currency    string
	accountName string
	rowHash     string
}

func parseCSVRecords(reader *csv.Reader, columns csvColumns) (importRows[csvParsedRecord], error) {
	hasher := newRowHasher()
	interner := newStringInterner()
	var records importRows[csvParsedRecord]
	rowNumber := 1
	for {
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return importRows[csvParsedRecord]{}, err
		}
		rowNumber++
		if len(row) == 0 {
			continue
		}

		accountName := interner.intern(cellAt(row, columns.accountName))
		if accountName == "" {
			accountName = "CSV Import"
		}
		amountMinor, amountErr := parseCSVAmount(cellAt(row, columns.amount))
		record := records.grow()
		record.rowNumber = rowNumber
		record.date = interner.intern(cellAt(row, columns.date))
		record.amountMinor = amountMinor
		record.amountValid = amountErr == nil
		record.name = cellAt(row, columns.name)
		record.currency = interner.intern(cellAt(row, columns.currency))
		record.accountName = accountName
		record.rowHash = hasher.csvRow(row)
	}
	return records, nil
}

func columnIndex(colIndex map[string]int, col string) int {
	idx, ok := colIndex[col]
	if !ok {
		return -1
	}
	return idx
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

func cellAt(row []string, idx int) string {
	if idx < 0 || idx >= len(row) {
		return ""
	}
	cell := row[idx]
	if cell == "" {
		return cell
	}
	first := cell[0]
	last := cell[len(cell)-1]
	if first > ' ' && last > ' ' && first < 0x80 && last < 0x80 {
		return cell
	}
	return strings.TrimSpace(cell)
}

func parseCSVAmount(amount string) (int64, error) {
	amount = strings.TrimSpace(amount)
	if amount == "" {
		return 0, fmt.Errorf("amount is empty")
	}
	if strings.ContainsAny(amount, "eE") {
		return parseExponentCSVAmount(amount)
	}
	minor, ok := scanFixedPointAmount(amount)
	if !ok {
		return 0, fmt.Errorf("invalid amount %q", amount)
	}
	return minor, nil
}

func scanFixedPointAmount(amount string) (int64, bool) {
	var whole uint64
	var fractionCents uint64
	var roundDigit uint64
	fractionDigits := 0
	negative := false
	signDone := false
	digitSeen := false
	decimalSeen := false

	for i := 0; i < len(amount); {
		c := amount[i]
		switch {
		case c >= '0' && c <= '9':
			digitSeen = true
			signDone = true
			if decimalSeen {
				fractionDigits++
				digit := uint64(c - '0')
				switch fractionDigits {
				case 1:
					fractionCents += digit * 10
				case 2:
					fractionCents += digit
				case 3:
					roundDigit = digit
				}
			} else {
				digit := uint64(c - '0')
				const maxWholeDollars = uint64(math.MaxInt64 / 100)
				if whole > (maxWholeDollars-digit)/10 {
					return 0, false
				}
				whole = whole*10 + digit
			}
			i++
		case c == '.':
			if decimalSeen {
				return 0, false
			}
			decimalSeen = true
			signDone = true
			i++
		case c == '+' || c == '-':
			if signDone {
				return 0, false
			}
			signDone = true
			negative = c == '-'
			i++
		case c == ',' || c == '$':
			i++
		case c == 0xc2 && i+1 < len(amount) && amount[i+1] == 0xa3:
			i += 2
		case c == 0xe2 && i+2 < len(amount) && amount[i+1] == 0x82 && amount[i+2] == 0xac:
			i += 3
		default:
			return 0, false
		}
	}
	if !digitSeen {
		return 0, false
	}
	cents := whole*100 + fractionCents
	if roundDigit >= 5 {
		cents++
	}
	limit := uint64(math.MaxInt64)
	if negative {
		limit++
	}
	if cents > limit {
		return 0, false
	}
	if negative {
		if cents == uint64(math.MaxInt64)+1 {
			return math.MinInt64, true
		}
		return -int64(cents), true
	}
	return int64(cents), true
}

func parseExponentCSVAmount(amount string) (int64, error) {
	var cleaned strings.Builder
	cleaned.Grow(len(amount))
	for _, r := range amount {
		switch r {
		case ',', '$', '£', '€':
		default:
			cleaned.WriteRune(r)
		}
	}
	f, err := strconv.ParseFloat(cleaned.String(), 64)
	if err != nil {
		return 0, fmt.Errorf("invalid amount %q", amount)
	}
	return int64(math.Round(f * 100)), nil
}
