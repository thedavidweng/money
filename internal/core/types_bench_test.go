package core

import "testing"

func BenchmarkNewLocalID(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := NewLocalID("tx_"); err != nil {
			b.Fatalf("NewLocalID: %v", err)
		}
	}
}

func BenchmarkFormatMinorUnits(b *testing.B) {
	inputs := []struct {
		minorUnits int64
		currency   string
	}{
		{0, "USD"},
		{5, "USD"},
		{-625, "USD"},
		{123456789, "USD"},
		{-180000, "EUR"},
		{99, "JPY"},
		{9223372036854775799, "USD"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		in := inputs[i%len(inputs)]
		_ = FormatMinorUnits(in.minorUnits, in.currency)
	}
}
