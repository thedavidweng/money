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

	records, err := parseCSVRecords(reader, columns)
	if err != nil {
		return Result{}, ImportError{Code: "INVALID_CSV", Message: err.Error()}
	}
	if len(records) == 0 {
		return Result{}, ImportError{Code: "EMPTY_CSV", Message: "CSV has no data rows"}
	}

	for _, col := range []string{"date", "amount", "name", "currency"} {
		if _, ok := colIndex[col]; !ok {
			return Result{}, ImportError{Code: "MISSING_COLUMN", Message: fmt.Sprintf("required column %q not found", col)}
		}
	}

	var result Result
	accountsByName := make(map[string]core.Account)
	source := importProvenance("csv", batchID)
	batchStore, useBatchStore := store.(BatchImportStore)
	txs := make([]core.Transaction, 0, importStoreBatchSize)
	rowHashes := make([]string, 0, importStoreBatchSize)
	chunkFirstRow := 0

	recordOutcome := func(txID string, inserted bool, possibleDuplicates []string) {
		if !inserted {
			result.DuplicatesSkipped++
			return
		}
		result.TransactionsImported++
		if len(possibleDuplicates) > 0 {
			result.PossibleDuplicates = append(result.PossibleDuplicates, txID)
		}
	}

	flush := func() error {
		if len(txs) == 0 {
			return nil
		}
		inserted, possibleDuplicates, err := upsertImportedTransactionBatch(ctx, batchStore, txs, rowHashes)
		if err != nil {
			return fmt.Errorf("upsert transaction row %d: %w", chunkFirstRow, err)
		}
		for i, wasInserted := range inserted {
			recordOutcome(txs[i].ID, wasInserted, possibleDuplicates[i])
		}
		txs = txs[:0]
		rowHashes = rowHashes[:0]
		return nil
	}

	for _, record := range records {
		if !record.amountValid {
			result.DuplicatesSkipped++
			continue
		}

		acc, ok := accountsByName[record.accountName]
		if !ok {
			accID, err := core.NewLocalID("acc_")
			if err != nil {
				return result, err
			}
			acc = core.Account{
				ID:                       accID,
				Name:                     record.accountName,
				Type:                     "other_asset",
				CurrentBalanceMinorUnits: 0,
				Currency:                 record.currency,
				Source:                   source,
			}
			if err := store.UpsertImportedAccount(ctx, &acc); err != nil {
				return result, fmt.Errorf("upsert account %q: %w", record.accountName, err)
			}
			accountsByName[record.accountName] = acc
			result.AccountsImported++
		}

		txID, err := core.NewLocalID("tx_")
		if err != nil {
			return result, err
		}
		if len(txs) == 0 {
			chunkFirstRow = record.rowNumber
		}
		tx := core.Transaction{
			ID:               txID,
			AccountID:        acc.ID,
			Date:             record.date,
			AmountMinorUnits: record.amountMinor,
			Currency:         record.currency,
			Name:             record.name,
			CategorySource:   "none",
			Source:           source,
		}
		if !useBatchStore {
			inserted, possibleDuplicates, err := store.UpsertImportedTransaction(ctx, &tx, record.rowHash)
			if err != nil {
				return result, fmt.Errorf("upsert transaction row %d: %w", record.rowNumber, err)
			}
			recordOutcome(tx.ID, inserted, possibleDuplicates)
			continue
		}
		txs = append(txs, tx)
		rowHashes = append(rowHashes, record.rowHash)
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

func parseCSVRecords(reader *csv.Reader, columns csvColumns) ([]csvParsedRecord, error) {
	hasher := newRowHasher()
	amountParser := csvAmountParser{}
	records := make([]csvParsedRecord, 0, 1024)
	rowNumber := 1
	for {
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		rowNumber++
		if len(row) == 0 {
			continue
		}

		accountName := cellAt(row, columns.accountName)
		if accountName == "" {
			accountName = "CSV Import"
		}
		amountMinor, amountErr := amountParser.parse(cellAt(row, columns.amount))
		records = append(records, csvParsedRecord{
			rowNumber:   rowNumber,
			date:        cellAt(row, columns.date),
			amountMinor: amountMinor,
			amountValid: amountErr == nil,
			name:        cellAt(row, columns.name),
			currency:    cellAt(row, columns.currency),
			accountName: accountName,
			rowHash:     hasher.csvRow(row),
		})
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
	return strings.TrimSpace(row[idx])
}

type csvAmountParser struct {
	b strings.Builder
}

func (p *csvAmountParser) parse(amount string) (int64, error) {
	amount = strings.TrimSpace(amount)
	if amount == "" {
		return 0, fmt.Errorf("amount is empty")
	}
	p.b.Reset()
	p.b.Grow(len(amount))
	for _, r := range amount {
		switch r {
		case ',', '$', '£', '€':
		default:
			p.b.WriteRune(r)
		}
	}
	f, err := strconv.ParseFloat(p.b.String(), 64)
	if err != nil {
		return 0, fmt.Errorf("invalid amount %q", amount)
	}
	return int64(math.Round(f * 100)), nil
}

func parseCSVAmount(amount string) (int64, error) {
	parser := csvAmountParser{}
	return parser.parse(amount)
}
