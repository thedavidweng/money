package cli

import (
	"fmt"
	"io"
	"testing"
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
