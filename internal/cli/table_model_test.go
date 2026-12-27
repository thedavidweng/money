package cli

import (
	"bytes"
	"strings"
	"sync"
	"testing"
)

func TestRenderTableModelANSIEscapesPreserveVisibleLayout(t *testing.T) {
	plain := tableModel{
		headers: []string{"DATE", "AMOUNT", "STATUS"},
		rows: [][]string{
			{"2026-05-10", "-12.50", "pending"},
			{"2026-05-11", "1200.00", "review"},
		},
	}
	colored := tableModel{
		headers: []string{"DATE", "\x1b[1mAMOUNT\x1b[0m", "STATUS"},
		rows: [][]string{
			{"2026-05-10", "\x1b[31m-12.50\x1b[0m", "pending"},
			{"2026-05-11", "\x1b[32m1200.00\x1b[0m", "\x1b[33mreview\x1b[0m"},
		},
	}

	var plainOut, coloredOut bytes.Buffer
	renderTableModel(&plainOut, plain)
	renderTableModel(&coloredOut, colored)
	if !bytes.Contains(coloredOut.Bytes(), []byte{0x1b}) {
		t.Fatalf("colored output lost ANSI escapes: %q", coloredOut.String())
	}
	if got, want := stripANSIEscapes(coloredOut.String()), plainOut.String(); got != want {
		t.Fatalf("visible layout mismatch\ngot:  %q\nwant: %q", got, want)
	}
}

func TestRenderTableModelUnicodeWidthsPreserveColumns(t *testing.T) {
	model := tableModel{
		headers: []string{"SCRIPT", "TEXT"},
		rows: [][]string{
			{"表", "e\u0301"},
			{"ab", "z"},
		},
	}
	var out bytes.Buffer
	renderTableModel(&out, model)
	want := " SCRIPT | TEXT \n" +
		"--------+------\n" +
		" 表     | e\u0301    \n" +
		" ab     | z    \n"
	if out.String() != want {
		t.Fatalf("unicode table mismatch\ngot:  %q\nwant: %q", out.String(), want)
	}
	for _, line := range strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n") {
		if got, want := cellDisplayWidth(line), cellDisplayWidth("--------+------"); got != want {
			t.Fatalf("line display width = %d, want %d: %q", got, want, line)
		}
	}
}

func TestRenderTableModelMatchesReferenceForParityCases(t *testing.T) {
	models := map[string]tableModel{
		"ascii": {
			headers: []string{"A", "B"},
			rows:    [][]string{{"alpha", "x"}, {"b", "longer"}},
		},
		"ansi": {
			headers: []string{"A", "\x1b[1mB\x1b[0m"},
			rows:    [][]string{{"\x1b[31mred\x1b[0m", "x"}, {"b", "\x1b[32mgreen\x1b[0m"}},
		},
		"unicode": {
			headers: []string{"名前", "combining"},
			rows:    [][]string{{"表", "e\u0301"}, {"🙂", "z"}},
		},
		"ragged": {
			headers: []string{"A", "B", "C"},
			rows:    [][]string{{"one"}, {"two", "2", "3", "ignored"}, {}},
		},
	}
	for name, model := range models {
		t.Run(name, func(t *testing.T) {
			var got, want bytes.Buffer
			renderTableModel(&got, model)
			renderReferenceTableModel(&want, model)
			if got.String() != want.String() {
				t.Fatalf("renderer mismatch\ngot:  %q\nwant: %q", got.String(), want.String())
			}
		})
	}
}

func TestRenderTableModelConcurrentPooledScratch(t *testing.T) {
	model := tableModel{
		headers: []string{"SCRIPT", "AMOUNT", "TEXT"},
		rows: [][]string{
			{"表", "\x1b[31m-12.50\x1b[0m", "e\u0301"},
			{"plain", "\x1b[32m1200.00\x1b[0m", "z"},
		},
	}
	var reference bytes.Buffer
	renderTableModel(&reference, model)
	want := reference.String()

	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				var got bytes.Buffer
				renderTableModel(&got, model)
				if got.String() != want {
					t.Errorf("concurrent table output mismatch\ngot:  %q\nwant: %q", got.String(), want)
					return
				}
			}
		}()
	}
	wg.Wait()
}

func stripANSIEscapes(s string) string {
	var out strings.Builder
	for i := 0; i < len(s); {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) {
				if s[j] >= 0x40 && s[j] <= 0x7e {
					break
				}
				j++
			}
			i = j + 1
			continue
		}
		out.WriteByte(s[i])
		i++
	}
	return out.String()
}

func renderReferenceTableModel(w *bytes.Buffer, model tableModel) {
	cols := len(model.headers)
	if cols == 0 {
		return
	}
	widths := make([]int, cols)
	for i, h := range model.headers {
		widths[i] = cellDisplayWidth(h)
	}
	for _, row := range model.rows {
		for i := 0; i < cols && i < len(row); i++ {
			if cw := cellDisplayWidth(row[i]); cw > widths[i] {
				widths[i] = cw
			}
		}
	}
	for i, h := range model.headers {
		if i > 0 {
			w.WriteByte('|')
		}
		w.WriteByte(' ')
		pad := widths[i] - cellDisplayWidth(h)
		left := pad / 2
		for j := 0; j < left; j++ {
			w.WriteByte(' ')
		}
		w.WriteString(h)
		for j := 0; j < pad-left; j++ {
			w.WriteByte(' ')
		}
		w.WriteByte(' ')
	}
	w.WriteByte('\n')
	for i := 0; i < cols; i++ {
		if i > 0 {
			w.WriteByte('+')
		}
		for j := 0; j < widths[i]+2; j++ {
			w.WriteByte('-')
		}
	}
	w.WriteByte('\n')
	for _, row := range model.rows {
		for i := 0; i < cols; i++ {
			if i > 0 {
				w.WriteByte('|')
			}
			w.WriteByte(' ')
			cell := ""
			if i < len(row) {
				cell = row[i]
			}
			w.WriteString(cell)
			for j := cellDisplayWidth(cell); j < widths[i]; j++ {
				w.WriteByte(' ')
			}
			w.WriteByte(' ')
		}
		w.WriteByte('\n')
	}
}
