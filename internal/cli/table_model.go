package cli

import (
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
	if plainASCII(cell) {
		return len(cell)
	}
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

func plainASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 || s[i] == 0x1b {
			return false
		}
	}
	return true
}

const (
	paddingSpaces = "        " + "        " + "        " + "        "
	paddingDashes = "--------" + "--------" + "--------" + "--------"
)

func copyRepeated(dst []byte, padding string, count int) int {
	if count <= 0 {
		return 0
	}
	written := count
	for count > 0 {
		chunk := count
		if chunk > len(padding) {
			chunk = len(padding)
		}
		copy(dst, padding[:chunk])
		dst = dst[chunk:]
		count -= chunk
	}
	return written
}

func copyPadded(dst []byte, content string, width, contentWidth int) int {
	written := copy(dst, content)
	return written + copyRepeated(dst[written:], paddingSpaces, width-contentWidth)
}

func copyCentered(dst []byte, content string, width, contentWidth int) int {
	pad := width - contentWidth
	left := pad / 2
	right := pad - left
	written := copyRepeated(dst, paddingSpaces, left)
	written += copy(dst[written:], content)
	written += copyRepeated(dst[written:], paddingSpaces, right)
	return written
}

func renderTableModel(w io.Writer, model tableModel) {
	cols := len(model.headers)
	if cols == 0 {
		return
	}

	widthCache := make([]int, 2*cols+len(model.rows)*cols)
	widths := widthCache[:cols]
	headerWidths := widthCache[cols : 2*cols]
	rowWidths := widthCache[2*cols:]
	extraBytes := 0
	for i, header := range model.headers {
		width := cellDisplayWidth(header)
		headerWidths[i] = width
		widths[i] = width
		extraBytes += len(header) - width
	}
	for rowIndex, row := range model.rows {
		for i := 0; i < cols && i < len(row); i++ {
			width := cellDisplayWidth(row[i])
			rowWidths[rowIndex*cols+i] = width
			extraBytes += len(row[i]) - width
			if width > widths[i] {
				widths[i] = width
			}
		}
	}

	widthSum := 0
	for _, width := range widths {
		widthSum += width
	}
	lineBytes := widthSum + 3*cols
	out := make([]byte, (len(model.rows)+2)*lineBytes+extraBytes)
	pos := 0
	for i, header := range model.headers {
		if i > 0 {
			out[pos] = '|'
			pos++
		}
		out[pos] = ' '
		pos++
		pos += copyCentered(out[pos:], header, widths[i], headerWidths[i])
		out[pos] = ' '
		pos++
	}
	out[pos] = '\n'
	pos++
	for i := 0; i < cols; i++ {
		if i > 0 {
			out[pos] = '+'
			pos++
		}
		pos += copyRepeated(out[pos:], paddingDashes, widths[i]+2)
	}
	out[pos] = '\n'
	pos++
	for rowIndex, row := range model.rows {
		for i := 0; i < cols; i++ {
			if i > 0 {
				out[pos] = '|'
				pos++
			}
			out[pos] = ' '
			pos++
			cell := ""
			cellWidth := 0
			if i < len(row) {
				cell = row[i]
				cellWidth = rowWidths[rowIndex*cols+i]
			}
			pos += copyPadded(out[pos:], cell, widths[i], cellWidth)
			out[pos] = ' '
			pos++
		}
		out[pos] = '\n'
		pos++
	}
	_, _ = w.Write(out[:pos])
}
