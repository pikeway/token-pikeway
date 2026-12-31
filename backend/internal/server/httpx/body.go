package httpx

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/klauspost/compress/zstd"
)

// body.go reads and decompresses request bodies and binds strictly validated
// JSON input.
// Compressed request headers describe transmitted bytes, while JSON consumers
// need decoded bytes. Successful decoding clears Content-Encoding and the
// transmitted Content-Length header, then records the returned byte count on
// the request. The original body is consumed but stays installed, so owners
// that need replay replace that reader with their returned data.
//
// Decoding fails with http.MaxBytesError beyond a fixed sixty-four-MiB limit.
// Raw-body size remains a caller decision; the initial allocation hint bounds
// preallocation rather than total reading.
// Strict binding separately decodes one JSON value, rejects unknown struct
// fields, requires the trailing stream to end, and invokes Gin validation while
// leaving dynamic map-key validation to its handlers.

const (
	// These capacities bound the initial buffer chosen from ContentLength.
	// Actual copied bytes may grow the buffer, so neither value is a body-size limit.
	requestBodyReadInitCap    = 512
	requestBodyReadMaxInitCap = 1 << 20

	// requestBodyReadMaxChunk bounds every later chunk of a longer body.
	requestBodyReadMaxChunk = 1 << 20

	// maxDecompressedBodySize bounds decoded bytes from compression readers.
	maxDecompressedBodySize = 64 << 20

	// maxZstdWindowSize bounds the history buffer that a zstd frame header can
	// make the decoder allocate. RFC 8878 recommends supporting 8 MiB.
	maxZstdWindowSize = 8 << 20
)

// ReadRequestBodyWithMaxPrealloc reads and decompresses the request body using
// maxInitCap as the upper bound on ContentLength-guided buffer preallocation,
// reporting whether transport decompression ran. Nonpositive maxInitCap values
// fall back to the one-MiB public default. Nil requests or bodies return nil
// without error; empty and identity encodings return raw bytes, while zstd,
// gzip, x-gzip, and zlib-wrapped deflate are decoded.
//
// Authenticated gateway routes pass a larger bounded hint for multi-megabyte
// JSON uploads while public routes keep the conservative default. Decoded
// output beyond sixty-four MiB fails with http.MaxBytesError. After successful
// decoding, Content-Encoding and Content-Length headers are cleared and ContentLength describes decoded bytes.
func ReadRequestBodyWithMaxPrealloc(req *http.Request, maxInitCap int) ([]byte, bool, error) {
	if req == nil || req.Body == nil {
		return nil, false, nil
	}
	if maxInitCap <= 0 {
		maxInitCap = requestBodyReadMaxInitCap
	}
	if maxInitCap < requestBodyReadInitCap {
		maxInitCap = requestBodyReadInitCap
	}

	raw, err := readBodyChunks(req.Body, req.ContentLength, maxInitCap)
	if err != nil {
		return nil, false, err
	}

	enc := strings.ToLower(strings.TrimSpace(req.Header.Get("Content-Encoding")))
	if enc == "" || enc == "identity" {
		return raw, false, nil
	}

	decoded, err := decompressRequestBody(enc, raw)
	if err != nil {
		return nil, true, fmt.Errorf("decode Content-Encoding %q: %w", enc, err)
	}

	// Metadata now describes returned decoded bytes. Clear the transmitted
	// encoding and length so a replay owner does not decompress or size them again.
	req.Header.Del("Content-Encoding")
	req.Header.Del("Content-Length")
	req.ContentLength = int64(len(decoded))

	return decoded, true, nil
}

// readBodyChunks reads all of body without growing a buffer by copying it. A
// declared length up to maxInitCap is read into one allocation of that size; the
// spare byte lets the read reach EOF without another allocation. Longer or
// undeclared bodies are read into chunks and joined once, so a declared length
// never allocates more than maxInitCap before its bytes arrive. An empty body
// returns a non-nil empty slice.
func readBodyChunks(body io.Reader, declared int64, maxInitCap int) ([]byte, error) {
	capacity := requestBodyReadInitCap
	if declared >= int64(capacity) {
		capacity = int(min(declared+1, int64(maxInitCap)))
	}

	var chunks [][]byte
	total := 0
	for {
		chunk := make([]byte, capacity)
		n := 0
		var err error
		for n < len(chunk) && err == nil {
			var read int
			read, err = body.Read(chunk[n:])
			n += read
		}
		chunks = append(chunks, chunk[:n])
		total += n
		// io.ReadFull would report a normal end as io.ErrUnexpectedEOF, which
		// net/http also returns for a body its client cut short.
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		capacity = min(max(capacity, total), requestBodyReadMaxChunk)
		if remaining := declared - int64(total); remaining >= 0 {
			capacity = int(min(remaining+1, int64(capacity)))
		}
	}
	if len(chunks) == 1 {
		return chunks[0], nil
	}
	joined := make([]byte, 0, total)
	for _, chunk := range chunks {
		joined = append(joined, chunk...)
	}
	return joined, nil
}

// decompressRequestBody decodes buffered bytes in the named supported compression
// format. Its readers are owned and closed here; gzip and zlib close errors are
// discarded after the read result is chosen. Unsupported names return an error,
// and output beyond maxDecompressedBodySize returns http.MaxBytesError.
func decompressRequestBody(encoding string, raw []byte) ([]byte, error) {
	var reader io.Reader
	switch encoding {
	case "zstd":
		dec, err := zstd.NewReader(bytes.NewReader(raw),
			zstd.WithDecoderConcurrency(1),
			zstd.WithDecoderMaxWindow(maxZstdWindowSize))
		if err != nil {
			return nil, err
		}
		defer dec.Close()
		reader = dec
	case "gzip", "x-gzip":
		gr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, err
		}
		defer func() { _ = gr.Close() }()
		reader = gr
	case "deflate":
		zr, err := zlib.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, err
		}
		defer func() { _ = zr.Close() }()
		reader = zr
	default:
		return nil, errors.New("unsupported Content-Encoding")
	}
	// One byte beyond the limit tells an oversized body from one that fits exactly.
	decoded, err := io.ReadAll(io.LimitReader(reader, maxDecompressedBodySize+1))
	if err != nil {
		return nil, err
	}
	if len(decoded) > maxDecompressedBodySize {
		return nil, &http.MaxBytesError{Limit: maxDecompressedBodySize}
	}
	return decoded, nil
}

// BindJSONStrict decodes one JSON value and applies Gin validation to its target.
// Supply a populated request body and a writable target accepted by encoding/json.
// Unknown struct fields and trailing input are rejected; the target determines
// the value's shape, while handlers validate dynamic maps such as credentials.
func BindJSONStrict(c *gin.Context, target any) error {
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	// A second decode must reach EOF, so another value or malformed suffix
	// cannot be silently accepted after the target's first successful JSON decode.
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return fmt.Errorf("request must contain one JSON object")
	}
	return binding.Validator.ValidateStruct(target)
}
