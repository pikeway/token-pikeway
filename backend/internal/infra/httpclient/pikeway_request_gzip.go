package httpclient

import (
	"bytes"
	"compress/gzip"
	"io"
	"mime"
	"net/http"
	"strings"
)

// pikeway_request_gzip.go compresses explicitly allowed replayable JSON uploads
// within bounded size and CPU admission, leaving signed and already encoded bodies intact.

var pikewayGzipSlots = make(chan struct{}, 2)

func PikewayGzipRequest(req *http.Request, hosts []string) *http.Request {
	if req == nil || req.URL == nil || req.URL.Scheme != "https" || req.URL.User != nil || len(req.Trailer) != 0 || len(req.TransferEncoding) != 0 || req.Method != http.MethodPost || req.GetBody == nil || req.Body == nil || req.ContentLength < 16<<10 || req.ContentLength > 64<<20 || req.Context().Err() != nil {
		return req
	}
	allowed := false
	for _, host := range hosts {
		if strings.EqualFold(req.URL.Hostname(), strings.TrimSpace(host)) {
			allowed = true
			break
		}
	}
	mediaType, _, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
	if !allowed || err != nil || mediaType != "application/json" || pikewayGzipProtected(req) {
		return req
	}
	select {
	case pikewayGzipSlots <- struct{}{}:
		defer func() { <-pikewayGzipSlots }()
	default:
		return req
	}
	reader, err := req.GetBody()
	if err != nil {
		return req
	}
	body, err := io.ReadAll(io.LimitReader(reader, req.ContentLength+1))
	_ = reader.Close()
	if err != nil || int64(len(body)) != req.ContentLength || req.Context().Err() != nil {
		return req
	}
	var compressed bytes.Buffer
	writer, err := gzip.NewWriterLevel(&compressed, gzip.BestSpeed)
	if err != nil {
		return req
	}
	_, writeErr := writer.Write(body)
	closeErr := writer.Close()
	if writeErr != nil || closeErr != nil || compressed.Len()*10 > len(body)*9 || req.Context().Err() != nil {
		return req
	}
	encoded := compressed.Bytes()
	clone := req.Clone(req.Context())
	clone.Body = io.NopCloser(bytes.NewReader(encoded))
	clone.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(encoded)), nil }
	clone.ContentLength = int64(len(encoded))
	for name := range clone.Header {
		if strings.EqualFold(name, "Content-Length") {
			delete(clone.Header, name)
		}
	}
	clone.Header.Set("Content-Encoding", "gzip")
	_ = req.Body.Close()
	return clone
}

func pikewayGzipProtected(req *http.Request) bool {
	for name, values := range req.Header {
		lower := strings.ToLower(name)
		if lower == "content-encoding" || lower == "content-md5" || lower == "digest" || lower == "content-digest" || lower == "signature" || lower == "signature-input" || strings.HasPrefix(lower, "x-amz-") || strings.HasPrefix(lower, "x-goog-") {
			return true
		}
		if lower == "authorization" {
			for _, value := range values {
				if strings.Contains(strings.ToLower(value), "signature") || strings.HasPrefix(value, "AWS4-") {
					return true
				}
			}
		}
	}
	return req.URL.RawQuery != ""
}
