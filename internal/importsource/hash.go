package importsource

import (
	"crypto/sha256"
	"encoding/hex"
	"hash"
	"strconv"
)

type rowHasher struct {
	h       hash.Hash
	sum     [sha256.Size]byte
	encoded [sha256.Size * 2]byte
	scratch []byte
}

func newRowHasher() rowHasher {
	return rowHasher{h: sha256.New(), scratch: make([]byte, 0, 256)}
}

func (h *rowHasher) finish(length int) string {
	_, _ = h.h.Write(h.scratch)
	digest := h.h.Sum(h.sum[:0])
	hex.Encode(h.encoded[:], digest)
	return string(h.encoded[:length])
}

func (h *rowHasher) writeString(value string) {
	h.scratch = append(h.scratch, value...)
}

func (h *rowHasher) writeInt(value int64) {
	h.scratch = strconv.AppendInt(h.scratch, value, 10)
}

func (h *rowHasher) writeBool(value bool) {
	h.scratch = strconv.AppendBool(h.scratch, value)
}

func (h *rowHasher) reset() {
	h.h.Reset()
	h.scratch = h.scratch[:0]
}

func (h *rowHasher) csvRow(row []string) string {
	h.reset()
	for _, cell := range row {
		h.writeString(cell)
		h.writeString("\n")
	}
	return h.finish(16)
}

func (h *rowHasher) monarchRow(mt *monarchTransaction) string {
	h.reset()
	h.writeString(mt.ID)
	h.writeString("|")
	h.writeString(mt.AccountID)
	h.writeString("|")
	h.writeString(mt.Date)
	h.writeString("|")
	h.writeInt(int64(mt.Amount * 100))
	h.writeString("|")
	h.writeString(mt.Currency)
	h.writeString("|")
	h.writeString(mt.Name)
	h.writeString("|")
	h.writeBool(mt.Pending)
	return h.finish(sha256.Size * 2)
}

func hashCSVRow(row []string) string {
	hasher := newRowHasher()
	return hasher.csvRow(row)
}

func hashMonarchRow(mt *monarchTransaction) string {
	hasher := newRowHasher()
	return hasher.monarchRow(mt)
}
