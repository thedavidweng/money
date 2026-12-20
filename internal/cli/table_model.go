package cli

import (
	"bytes"
	"io"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"
)

// tableModel is the boundary between command-layer row assembly and the
// borderless ASCII table rendering below: commands build headers and rows,
// and renderTable turns them into padded text.
type tableModel struct {
	headers []string
	rows    [][]string
}

func cellDisplayWidth(cell string) int {
	width := 0
	for i := 0; i < len(cell); {
		c := cell[i]
		if c == 0x1b && i+1 < len(cell) && cell[i+1] == '[' {
			j := i + 2
			for j < len(cell) {
				if cell[j] >= 0x40 && cell[j] <= 0x7e {
					break
				}
				j++
			}
			i = j + 1
			continue
		}
		if c < 0x80 {
			width++
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(cell[i:])
		width += runewidth.RuneWidth(r)
		i += size
	}
	return width
}

func appendPadded(buf *bytes.Buffer, content string, width int) {
	buf.WriteString(content)
	for i := cellDisplayWidth(content); i < width; i++ {
		buf.WriteByte(' ')
	}
}

func appendCentered(buf *bytes.Buffer, content string, width int) {
	pad := width - cellDisplayWidth(content)
	left := pad / 2
	right := pad - left
	for i := 0; i < left; i++ {
		buf.WriteByte(' ')
	}
	buf.WriteString(content)
	for i := 0; i < right; i++ {
		buf.WriteByte(' ')
	}
}

func renderTableModel(w io.Writer, model tableModel) {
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
	var buf bytes.Buffer
	buf.Grow((len(model.rows) + 2) * (cols*4 + 64))
	for i, h := range model.headers {
		if i > 0 {
			buf.WriteByte('|')
		}
		buf.WriteByte(' ')
		appendCentered(&buf, h, widths[i])
		buf.WriteByte(' ')
	}
	buf.WriteByte('\n')
	for i := 0; i < cols; i++ {
		if i > 0 {
			buf.WriteByte('+')
		}
		for j := 0; j < widths[i]+2; j++ {
			buf.WriteByte('-')
		}
	}
	buf.WriteByte('\n')
	for _, row := range model.rows {
		for i := 0; i < cols; i++ {
			if i > 0 {
				buf.WriteByte('|')
			}
			buf.WriteByte(' ')
			cell := ""
			if i < len(row) {
				cell = row[i]
			}
			appendPadded(&buf, cell, widths[i])
			buf.WriteByte(' ')
		}
		buf.WriteByte('\n')
	}
	_, _ = w.Write(buf.Bytes())
}
