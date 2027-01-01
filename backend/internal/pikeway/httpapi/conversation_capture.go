package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/TokenFlux/TokenRouter/internal/infra/telemetry"
	"github.com/TokenFlux/TokenRouter/internal/pikeway"
	"github.com/TokenFlux/TokenRouter/internal/server/clientip"
)

// conversation_capture.go copies a gateway request and the reply the client got
// into the conversation log.

const (
	conversationCaptureKey = "pikeway.conversation"
	conversationMaxReply   = 8 << 20
)

type conversationCapture struct {
	log        *pikeway.ConversationLog
	providerID func(*gin.Context) int64
	headers    string                     // taken before handlers can rewrite them
	entry      *pikeway.ConversationEntry // set once the body is known
}

// CapturedRequest is a decoded gateway request, before it is sent upstream.
type CapturedRequest struct {
	RequestID string
	UserID    int64
	APIKeyID  int64
	GroupID   int64
	Protocol  string
	Model     string
	Body      []byte
}

// ConversationMiddleware wraps next and records the reply while the log is on.
// providerID names the provider that served the request.
func ConversationMiddleware(log *pikeway.ConversationLog, providerID func(*gin.Context) int64, next gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !log.Recording() {
			next(c)
			return
		}
		outbound := telemetry.NewPikewayOutboundLog()
		c.Request = c.Request.WithContext(telemetry.WithPikewayOutboundLog(c.Request.Context(), outbound))
		telemetry.PikewayHeaderSources(c.Request, "inbound", "user-agent", "x-stainless-lang", "x-stainless-package-version", "x-stainless-os", "x-stainless-arch", "x-stainless-runtime", "x-stainless-runtime-version")
		capture := &conversationCapture{log: log, providerID: providerID, headers: conversationHeaders(c.Request)}
		c.Set(conversationCaptureKey, capture)
		original := c.Writer
		w := &conversationReplyWriter{ResponseWriter: original, capture: capture}
		c.Writer = w
		start := time.Now()
		defer func() {
			if c.Writer == gin.ResponseWriter(w) {
				c.Writer = original
			}
			snapshot := outbound.Seal()
			if capture.entry == nil {
				return
			}
			e := capture.entry
			e.OutboundAttempts, _ = json.Marshal(snapshot)
			e.At, e.Duration, e.Status = start, time.Since(start), original.Status()
			e.Response = w.reply.Bytes()
			e.ProviderID = providerID(c)
			log.Enqueue(e)
		}()
		next(c)
	}
}

// CaptureConversation is called where every gateway handler has the decoded
// body. A WebSocket carries many turns on one connection: each is recorded on
// its own, without the reply.
func CaptureConversation(c *gin.Context, r CapturedRequest) {
	v, _ := c.Get(conversationCaptureKey)
	capture, ok := v.(*conversationCapture)
	if !ok || capture.entry != nil || len(r.Body) == 0 {
		return
	}
	e := &pikeway.ConversationEntry{
		At:             time.Now(),
		UserID:         r.UserID,
		APIKeyID:       r.APIKeyID,
		GroupID:        r.GroupID,
		RequestID:      r.RequestID,
		Protocol:       r.Protocol,
		Path:           c.Request.URL.Path,
		Model:          r.Model,
		IP:             clientip.GetClientIP(c),
		UserAgent:      c.Request.UserAgent(),
		Request:        bytes.Clone(r.Body), // later stages may rewrite it in place
		RequestHeaders: capture.headers,
	}
	if c.IsWebsocket() {
		e.ProviderID = capture.providerID(c)
		capture.log.Enqueue(e)
		return
	}
	capture.entry = e
}

// conversationSecretHeaders carry credentials. The entry already names the key
// and the user, so the log keeps only enough to tell two values apart.
var conversationSecretHeaders = map[string]bool{
	"Authorization": true, "Proxy-Authorization": true, "Cookie": true, "X-Api-Key": true, "X-Goog-Api-Key": true, "Api-Key": true,
}

// conversationHeaders keeps every other header with all its values, as parsed:
// net/http normalizes names and promotes Host, Transfer-Encoding and Trailer.
func conversationHeaders(r *http.Request) string {
	headers := r.Header.Clone()
	if headers == nil {
		headers = make(http.Header)
	}
	for name, values := range headers {
		if conversationSecretHeaders[http.CanonicalHeaderKey(name)] {
			for i, v := range values {
				values[i] = maskConversationSecret(v)
			}
		}
	}
	if r.Host != "" {
		headers.Set("Host", r.Host)
	}
	if len(r.TransferEncoding) > 0 {
		headers.Set("Transfer-Encoding", strings.Join(r.TransferEncoding, ", "))
	}
	if len(r.Trailer) > 0 {
		names := make([]string, 0, len(r.Trailer))
		for name := range r.Trailer {
			names = append(names, name)
		}
		sort.Strings(names)
		headers.Set("Trailer", strings.Join(names, ", "))
	}
	raw, _ := json.Marshal(headers) // map[string][]string always marshals
	return string(raw)
}

func maskConversationSecret(v string) string {
	if len(v) < 24 {
		return "***"
	}
	return "***" + v[len(v)-4:]
}

type conversationReplyWriter struct {
	gin.ResponseWriter
	capture *conversationCapture
	reply   bytes.Buffer
}

// Unwrap lets http.ResponseController reach the connection.
func (w *conversationReplyWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *conversationReplyWriter) keep(n int) bool {
	return w.capture.entry != nil && w.reply.Len()+n <= conversationMaxReply
}

func (w *conversationReplyWriter) Write(b []byte) (int, error) {
	if w.keep(len(b)) {
		_, _ = w.reply.Write(b)
	}
	return w.ResponseWriter.Write(b)
}

func (w *conversationReplyWriter) WriteString(s string) (int, error) {
	if w.keep(len(s)) {
		_, _ = w.reply.WriteString(s)
	}
	return w.ResponseWriter.WriteString(s)
}
