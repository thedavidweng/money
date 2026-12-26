package cli

import (
	"fmt"
	"io"
	"testing"

	"github.com/thedavidweng/money/internal/core"
)

func BenchmarkRenderTable500Rows(b *testing.B) {
	headers := []string{"DATE", "ACCOUNT", "MERCHANT", "AMOUNT", "CATEGORY", "STATUS"}
	rows := make([][]string, 500)
	for i := range rows {
		rows[i] = []string{
			"2026-05-10",
			fmt.Sprintf("Checking Account %d", i%7),
			fmt.Sprintf("Merchant Number %d With A Longish Name", i),
			fmt.Sprintf("-%d.%02d", i%2000, i%100),
			"Restaurants",
			"pending,review",
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		renderTable(io.Discard, headers, rows)
	}
}

func BenchmarkWriteTransactionsPage500Rows(b *testing.B) {
	category := "Restaurants"
	transactions := make([]core.Transaction, 500)
	for i := range transactions {
		transactions[i] = core.Transaction{
			ID:           fmt.Sprintf("tx_%d", i),
			AccountID:    fmt.Sprintf("acct_%d", i%7),
			AccountName:  fmt.Sprintf("Checking Account %d", i%7),
			Date:         "2026-05-10",
			Amount:       fmt.Sprintf("-%d.%02d", i%2000, i%100),
			Name:         fmt.Sprintf("Merchant Number %d With A Longish Name", i),
			CategoryName: &category,
			Pending:      true,
			NeedsReview:  true,
		}
	}
	state := &runtimeState{}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := writeTransactionsPage(io.Discard, state, "transactions.list", transactions, len(transactions), 0, false); err != nil {
			b.Fatal(err)
		}
	}
}
