package wirejson

import (
	"bytes"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
)

// request_document.go assembles whole request documents. A request can carry
// tens of megabytes of history, so its bytes are written once instead of being
// copied each time a buffer doubles.

const (
	minDocumentChunk = 4 << 10
	maxDocumentChunk = 1 << 20
)

// documentWriter collects encoder output in chunks that never move.
type documentWriter struct {
	chunks [][]byte // written bytes in order; only the last chunk has spare room
	total  int      // number of bytes in chunks
}

// Write appends p to the current chunk and opens a larger one when it is full.
func (w *documentWriter) Write(p []byte) (int, error) {
	written := len(p)
	for len(p) > 0 {
		last := len(w.chunks) - 1
		if last < 0 || len(w.chunks[last]) == cap(w.chunks[last]) {
			// The encoder hands over a small document in one call.
			size := len(p)
			if last >= 0 {
				size = min(max(w.total, minDocumentChunk), maxDocumentChunk)
			}
			w.chunks = append(w.chunks, make([]byte, 0, size))
			last++
		}
		n := min(len(p), cap(w.chunks[last])-len(w.chunks[last]))
		w.chunks[last] = append(w.chunks[last], p[:n]...)
		w.total += n
		p = p[n:]
	}
	return written, nil
}

// bytes returns the document, joining its chunks when there are several.
func (w *documentWriter) bytes() []byte {
	if len(w.chunks) == 1 {
		return w.chunks[0]
	}
	return bytes.Join(w.chunks, nil)
}

// MarshalRequest encodes a whole request with sorted map keys and invalid UTF-8
// tolerated. Use it for documents that hold a conversation; json.Marshal is
// cheaper for their parts.
func MarshalRequest(v any) ([]byte, error) {
	var w documentWriter
	if err := jsonv2.MarshalWrite(&w, v, jsonv2.Deterministic(true), jsontext.AllowInvalidUTF8(true)); err != nil {
		return nil, err
	}
	return w.bytes(), nil
}

// NewDocumentBuffer returns a buffer for a jsontext.Encoder that will write
// about size bytes. The encoder keeps a quarter of the written length free, so
// a buffer of exactly size bytes would be copied after the last token.
func NewDocumentBuffer(size int) *bytes.Buffer {
	return bytes.NewBuffer(make([]byte, 0, size+size/4+64))
}
