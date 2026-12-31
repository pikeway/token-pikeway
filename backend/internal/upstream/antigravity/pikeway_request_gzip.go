package antigravity

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"strings"

	googlewire "github.com/TokenFlux/TokenRouter/internal/protocol/google"
)

// pikeway_request_gzip.go compresses official streaming JSON requests with replayable bodies.
// This platform-specific path permits its required alt=sse query while keeping
// custom endpoints and other operations unencoded. CPU admission and body size
// are bounded; a busy encoder or unprofitable compression retains the request.

var pikewayRequestGzipSlots = make(chan struct{}, 2)

func pikewayCompressStreamingRequest(req *http.Request, action string, body []byte) *http.Request {
	if action != "streamGenerateContent" || req == nil || req.URL == nil || req.URL.User != nil || req.URL.Scheme != "https" || req.Context().Err() != nil || len(body) == 0 || len(body) > 64<<20 {
		return req
	}
	base := req.URL.Scheme + "://" + strings.ToLower(req.URL.Host)
	if base != googlewire.CodeAssistBaseURL && base != antigravityDailyBaseURL {
		return req
	}
	select {
	case pikewayRequestGzipSlots <- struct{}{}:
		defer func() { <-pikewayRequestGzipSlots }()
	default:
		return req
	}
	var compressed bytes.Buffer
	writer, err := gzip.NewWriterLevel(&compressed, gzip.BestSpeed)
	if err != nil {
		return req
	}
	_, writeErr := writer.Write(body)
	closeErr := writer.Close()
	if writeErr != nil || closeErr != nil || compressed.Len() >= len(body) || req.Context().Err() != nil {
		return req
	}
	encoded := compressed.Bytes()
	_ = req.Body.Close()
	req.Body = io.NopCloser(bytes.NewReader(encoded))
	req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(encoded)), nil }
	req.ContentLength = int64(len(encoded))
	req.Header.Set("Content-Encoding", "gzip")
	return req
}
