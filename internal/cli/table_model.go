package cli

import (
	"io"
	"strconv"
	"sync"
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
		if c < 0x80 && c != 0x1b {
			start := i
			i++
			for i < len(cell) && cell[i] < 0x80 && cell[i] != 0x1b {
				i++
			}
			width += i - start
			continue
		}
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

const maxPooledTableScratchBytes = 512 * 1024

type tableScratch struct {
	widths []int
	out    []byte
}

var tableScratchPool sync.Pool

func acquireTableScratch(widthCount int) *tableScratch {
	scratch, ok := tableScratchPool.Get().(*tableScratch)
	if !ok {
		scratch = &tableScratch{}
	}
	if cap(scratch.widths) < widthCount {
		scratch.widths = make([]int, widthCount)
	} else {
		scratch.widths = scratch.widths[:widthCount]
	}
	return scratch
}

func releaseTableScratch(scratch *tableScratch) {
	widthBytes := cap(scratch.widths) * (strconv.IntSize / 8)
	if widthBytes+cap(scratch.out) > maxPooledTableScratchBytes {
		scratch.widths = nil
		scratch.out = nil
	}
	tableScratchPool.Put(scratch)
}

func renderTableModel(w io.Writer, model tableModel) {
	cols := len(model.headers)
	if cols == 0 {
		return
	}

	widthCount := 2*cols + len(model.rows)*cols
	scratch := acquireTableScratch(widthCount)
	widthCache := scratch.widths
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
	outBytes := (len(model.rows)+2)*lineBytes + extraBytes
	if cap(scratch.out) < outBytes {
		scratch.out = make([]byte, outBytes)
	} else {
		scratch.out = scratch.out[:outBytes]
	}
	out := scratch.out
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
	releaseTableScratch(scratch)
}
