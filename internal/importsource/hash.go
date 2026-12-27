package importsource

import (
	"crypto/sha256"
	"encoding/hex"
	"hash"
	"strconv"
)

type rowHasher struct {
	h          hash.Hash
	sum        [sha256.Size]byte
	encoded    [sha256.Size * 2]byte
	scratch    [256]byte
	scratchLen int
	streamed   bool
}

func newRowHasher() rowHasher {
	return rowHasher{h: sha256.New()}
}

func (h *rowHasher) finish(length int) string {
	if !h.streamed {
		digest := sha256.Sum256(h.scratch[:h.scratchLen])
		hex.Encode(h.encoded[:length], digest[:length/2])
		return string(h.encoded[:length])
	}
	h.flushScratch()
	digest := h.h.Sum(h.sum[:0])
	hex.Encode(h.encoded[:length], digest[:length/2])
	return string(h.encoded[:length])
}

func (h *rowHasher) flushScratch() {
	if h.scratchLen == 0 {
		return
	}
	_, _ = h.h.Write(h.scratch[:h.scratchLen])
	h.scratchLen = 0
	h.streamed = true
}

func (h *rowHasher) writeString(value string) {
	for value != "" {
		n := copy(h.scratch[h.scratchLen:], value)
		h.scratchLen += n
		value = value[n:]
		if h.scratchLen == len(h.scratch) {
			h.flushScratch()
		}
	}
}

func (h *rowHasher) writeInt(value int64) {
	if len(h.scratch)-h.scratchLen < 32 {
		h.flushScratch()
	}
	end := len(strconv.AppendInt(h.scratch[:h.scratchLen], value, 10))
	h.scratchLen = end
}

func (h *rowHasher) writeBool(value bool) {
	if len(h.scratch)-h.scratchLen < 8 {
		h.flushScratch()
	}
	end := len(strconv.AppendBool(h.scratch[:h.scratchLen], value))
	h.scratchLen = end
}

func (h *rowHasher) reset() {
	if h.streamed {
		h.h.Reset()
	}
	h.scratchLen = 0
	h.streamed = false
}

func (h *rowHasher) csvRow(row []string) string {
	h.reset()
	for _, cell := range row {
		h.writeString(cell)
		h.writeString("\n")
	}
	return h.finish(16)
}

func (h *rowHasher) monarchRow(mt *monarchTransaction, amountMinor int64) string {
	h.reset()
	h.writeString(mt.ID)
	h.writeString("|")
	h.writeString(mt.AccountID)
	h.writeString("|")
	h.writeString(mt.Date)
	h.writeString("|")
	h.writeInt(amountMinor)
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
	return hasher.monarchRow(mt, int64(mt.Amount*100))
}
