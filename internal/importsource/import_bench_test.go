package importsource

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/thedavidweng/money/internal/store"
)

const importBenchRows = 10000

func BenchmarkCSVImport10KRealStore(b *testing.B) {
	ctx := context.Background()
	var input strings.Builder
	input.WriteString("date,amount,name,currency,account_name\n")
	for i := 0; i < importBenchRows; i++ {
		fmt.Fprintf(&input, "2024-01-%02d,-%d.%02d,CSV benchmark merchant %05d,USD,Checking\n", i%28+1, i%900+10, i%100, i)
	}
	data := input.String()

	db, err := store.OpenDemo(ctx)
	if err != nil {
		b.Fatalf("open demo store: %v", err)
	}
	defer func() { _ = db.Close() }()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := (&CSVImporter{}).Import(ctx, db, "csv-bench", strings.NewReader(data)); err != nil {
			b.Fatalf("import csv: %v", err)
		}
	}
}

func BenchmarkMonarchImport10KRealStore(b *testing.B) {
	ctx := context.Background()
	var input strings.Builder
	input.WriteString(`{"accounts":[{"id":"m_bench","name":"Benchmark Checking","type":"CHECKING","subtype":"checking","balance":1000,"currency":"USD"}],"transactions":[`)
	for i := 0; i < importBenchRows; i++ {
		if i > 0 {
			input.WriteByte(',')
		}
		fmt.Fprintf(&input, `{"id":"m_tx_%05d","account_id":"m_bench","date":"2024-01-%02d","amount":-%d.%02d,"currency":"USD","name":"Monarch benchmark merchant %05d","merchant_name":"Merchant %05d","category":"Benchmark","pending":false}`, i, i%28+1, i%900+10, i%100, i, i)
	}
	input.WriteString(`]}`)
	data := input.String()

	db, err := store.OpenDemo(ctx)
	if err != nil {
		b.Fatalf("open demo store: %v", err)
	}
	defer func() { _ = db.Close() }()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := (&MonarchImporter{}).Import(ctx, db, "monarch-bench", strings.NewReader(data)); err != nil {
			b.Fatalf("import monarch: %v", err)
		}
	}
}
