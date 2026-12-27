package cli

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"

	"github.com/thedavidweng/money/internal/contracts"
	"github.com/thedavidweng/money/internal/core"
)

func renderTable(w io.Writer, headers []string, rows [][]string) {
	renderTableModel(w, tableModel{headers: headers, rows: rows})
}

func newTableRows(rowCount, colCount int) (rows [][]string, cells []string) {
	rows = make([][]string, rowCount)
	cells = make([]string, rowCount*colCount)
	for i := range rows {
		rows[i] = cells[i*colCount : (i+1)*colCount]
	}
	return rows, cells
}

func dashOr(ptr *string) string {
	if ptr == nil {
		return "-"
	}
	return *ptr
}

func dashOrString(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

const maxPooledTransactionGridBytes = 512 * 1024

type transactionTableGrid struct {
	rows  [][]string
	cells []string
}

var transactionTableGridPool sync.Pool

func acquireTransactionTableGrid(rowCount, colCount int) *transactionTableGrid {
	grid, ok := transactionTableGridPool.Get().(*transactionTableGrid)
	if !ok {
		grid = &transactionTableGrid{}
	}
	cellCount := rowCount * colCount
	if cap(grid.rows) < rowCount {
		grid.rows = make([][]string, rowCount)
	} else {
		grid.rows = grid.rows[:rowCount]
	}
	if cap(grid.cells) < cellCount {
		grid.cells = make([]string, cellCount)
	} else {
		grid.cells = grid.cells[:cellCount]
	}
	for i := range grid.rows {
		grid.rows[i] = grid.cells[i*colCount : (i+1)*colCount]
	}
	return grid
}

func releaseTransactionTableGrid(grid *transactionTableGrid) {
	wordBytes := strconv.IntSize / 8
	gridBytes := cap(grid.rows)*3*wordBytes + cap(grid.cells)*2*wordBytes
	if gridBytes > maxPooledTransactionGridBytes {
		grid.rows = nil
		grid.cells = nil
	} else {
		clear(grid.cells)
	}
	transactionTableGridPool.Put(grid)
}

type renderOpt func(*contracts.Envelope)

func withPagination(p *contracts.Pagination) renderOpt {
	return func(env *contracts.Envelope) { env.Meta.Pagination = p }
}

func render(stdout io.Writer, state *runtimeState, command string, data any, table func(), opts ...renderOpt) error {
	if !state.json {
		table()
		return nil
	}
	env := contracts.NewSuccess(command, data)
	env.Meta.Demo = state.demo
	for _, opt := range opts {
		opt(&env)
	}
	return state.writeEnvelope(stdout, &env)
}

func writeManualPlan(stdout io.Writer, state *runtimeState, plan *manualAccountPlan) error {
	return render(stdout, state, "accounts.create_manual", map[string]any{"plan": plan}, func() {
		_, _ = fmt.Fprintf(stdout, "Would create %s with balance %s %s\n", plan.AccountName, colorAmount(stdout, plan.SignedBalance), plan.Currency)
	})
}

func writeTransactionsPage(stdout io.Writer, state *runtimeState, command string, transactions []core.Transaction, limit, offset int, verbose bool) error {
	if !state.json {
		writeTransactionsTable(stdout, transactions, verbose)
		return nil
	}
	page := &contracts.Pagination{Limit: limit, Offset: offset, HasMore: len(transactions) == limit}
	return render(stdout, state, command, map[string]any{"transactions": transactions}, func() {
		writeTransactionsTable(stdout, transactions, verbose)
	}, withPagination(page))
}

func writeTransactionsTable(stdout io.Writer, transactions []core.Transaction, verbose bool) {
	useColor := supportsColor(stdout)
	grid := acquireTransactionTableGrid(len(transactions), 6)
	rows := grid.rows
	rowCells := grid.cells
	for i := range transactions {
		tx := &transactions[i]
		cat := ""
		if tx.CategoryName != nil {
			cat = *tx.CategoryName
		}
		status := ""
		if tx.Pending {
			status = "pending"
		}
		if tx.NeedsReview {
			if status != "" {
				status = "pending,review"
			} else {
				status = "review"
			}
		}
		if tx.Removed {
			status = "removed"
		}
		merchant := tx.MerchantName
		if merchant == "" {
			merchant = tx.Name
		}
		row := rowCells[i*6 : (i+1)*6]
		row[0] = tx.Date
		row[1] = dashOrString(tx.AccountName)
		row[2] = merchant
		row[3] = colorAmountIf(useColor, tx.Amount)
		row[4] = cat
		row[5] = status
	}
	renderTable(stdout, []string{"DATE", "ACCOUNT", "MERCHANT", "AMOUNT", "CATEGORY", "STATUS"}, rows)
	releaseTransactionTableGrid(grid)
	if !verbose {
		return
	}
	for i := range transactions {
		tx := &transactions[i]
		_, _ = fmt.Fprintln(stdout)
		_, _ = fmt.Fprintf(stdout, "  ID: %s\n", tx.ID)
		_, _ = fmt.Fprintf(stdout, "  Account ID: %s\n", tx.AccountID)
		if tx.AuthorizedDate != nil {
			_, _ = fmt.Fprintf(stdout, "  Authorized Date: %s\n", *tx.AuthorizedDate)
		}
		if tx.ProviderCategory != nil {
			_, _ = fmt.Fprintf(stdout, "  Provider Category: %s\n", *tx.ProviderCategory)
		}
		if tx.ProviderSubcategory != nil {
			_, _ = fmt.Fprintf(stdout, "  Provider Subcategory: %s\n", *tx.ProviderSubcategory)
		}
		if tx.Note != nil {
			_, _ = fmt.Fprintf(stdout, "  Note: %s\n", *tx.Note)
		}
		if len(tx.Tags) > 0 {
			tagNames := make([]string, 0, len(tx.Tags))
			for _, tag := range tx.Tags {
				tagNames = append(tagNames, tag.Name)
			}
			_, _ = fmt.Fprintf(stdout, "  Tags: %s\n", strings.Join(tagNames, ", "))
		}
		if tx.Source.Provider != nil {
			_, _ = fmt.Fprintf(stdout, "  Source Provider: %s\n", *tx.Source.Provider)
		}
		if tx.Source.ProviderItemID != nil {
			_, _ = fmt.Fprintf(stdout, "  Source Provider Item ID: %s\n", *tx.Source.ProviderItemID)
		}
		if tx.Source.ProviderAccountID != nil {
			_, _ = fmt.Fprintf(stdout, "  Source Provider Account ID: %s\n", *tx.Source.ProviderAccountID)
		}
		if tx.Source.ProviderTransactionID != nil {
			_, _ = fmt.Fprintf(stdout, "  Source Provider Transaction ID: %s\n", *tx.Source.ProviderTransactionID)
		}
		_, _ = fmt.Fprintf(stdout, "  Last Changed: %s\n", tx.LastChangedAt)
	}
}
