package httpapi

import (
	"bytes"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/TokenFlux/TokenRouter/internal/gateway/requeststate"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	protocolopenai "github.com/TokenFlux/TokenRouter/internal/protocol/openai"
)

// text_completions.go serves legacy Completions through the Chat path.
// The entry has its own group permission. Once that is checked and the body is
// converted, the request is an ordinary Chat request: moderation, sessions,
// selection, billing and errors need no second implementation. Only the
// response writer knows that the client expects legacy results.

// Body formats a response can have.
const (
	completionsUnknown completionsFormat = iota
	completionsPlain                     // errors and other content, unchanged
	completionsJSON
	completionsSSE
)

// completionsWriter converts Chat output on its way to the client. It forwards
// stream output line by line and a JSON result as soon as it is complete, so
// commitment and written size stay correct for retry decisions.
type completionsWriter struct {
	gin.ResponseWriter
	format  completionsFormat
	pending []byte // incomplete line or JSON document
}

// completionsFormat is how the body is written, known at the first byte.
type completionsFormat int

// Completions admits a legacy Completions request and runs it as Chat.
// @project-doc docs/interfaces/protocol_capabilities.md#legacy_completions
func (h *TextHandler) Completions(c *gin.Context) {
	h.serveText(c, protocol.ProtocolOpenAICompletions)
}

// serveCompletions converts the request, then hands it to the Chat path with a
// converting writer. Recovery from a panic writes to the original writer.
func (h *TextHandler) serveCompletions(c *gin.Context, in *textIngress) {
	if err := requeststate.ValidateRequestObject(c.Request.Context(), in.body); err == nil {
		// Chat reports malformed JSON itself with the same message for both entries.
		converted, err := protocolopenai.ConvertCompletionsRequest(in.body)
		if err != nil {
			h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", err.Error())
			return
		}
		in.body = converted
	}
	in.source = protocol.ProtocolOpenAIChatCompletions
	c.Request = c.Request.WithContext(requeststate.WithClientProtocol(c.Request.Context(), in.source))

	original := c.Writer
	w := &completionsWriter{ResponseWriter: original}
	c.Writer = w
	defer func() { c.Writer = original }()
	h.prepareChat(c, in)
	w.finish()
}

// Write converts complete lines or documents and keeps the rest for the next call.
func (w *completionsWriter) Write(p []byte) (int, error) {
	w.prepare()
	switch w.format {
	case completionsSSE:
		w.pending = append(w.pending, p...)
		end := bytes.LastIndexByte(w.pending, '\n') + 1
		if end == 0 {
			return len(p), nil
		}
		out := convertCompletionsLines(w.pending[:end])
		w.pending = append(w.pending[:0], w.pending[end:]...)
		_, err := w.ResponseWriter.Write(out)
		return len(p), err
	case completionsJSON:
		w.pending = append(w.pending, p...)
		out, ok := protocolopenai.ConvertChatToCompletions(w.pending)
		if !ok {
			return len(p), nil
		}
		w.pending = nil
		_, err := w.ResponseWriter.Write(out)
		return len(p), err
	default:
		return w.ResponseWriter.Write(p)
	}
}

// WriteString converts string output like Write.
func (w *completionsWriter) WriteString(s string) (int, error) { return w.Write([]byte(s)) }

// WriteHeaderNow commits headers that no longer describe the Chat body length.
func (w *completionsWriter) WriteHeaderNow() {
	w.prepare()
	w.ResponseWriter.WriteHeaderNow()
}

// Flush commits headers when needed and sends the converted output.
func (w *completionsWriter) Flush() {
	w.prepare()
	w.ResponseWriter.Flush()
}

// Written includes withheld output, so a retry never appends to a partial one.
func (w *completionsWriter) Written() bool { return len(w.pending) > 0 || w.ResponseWriter.Written() }

// Unwrap lets http.ResponseController reach the connection.
func (w *completionsWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// prepare picks the format once, from the headers of the response being sent.
func (w *completionsWriter) prepare() {
	if w.format != completionsUnknown {
		return
	}
	header := w.Header()
	contentType := strings.ToLower(header.Get("Content-Type"))
	switch {
	case w.Status() >= http.StatusBadRequest:
		w.format = completionsPlain
		return
	case strings.Contains(contentType, "text/event-stream"):
		w.format = completionsSSE
	case strings.Contains(contentType, "json"):
		w.format = completionsJSON
	default:
		w.format = completionsPlain
		return
	}
	header.Del("Content-Length")
}

// finish forwards what an interrupted or unterminated response left behind.
func (w *completionsWriter) finish() {
	if len(w.pending) == 0 {
		return
	}
	out := w.pending
	if w.format == completionsSSE {
		out = convertCompletionsLines(out)
	}
	w.pending = nil
	_, _ = w.ResponseWriter.Write(out) // the request already ended; there is nobody to report to
}

// convertCompletionsLines rewrites the Chat chunks among complete SSE lines and
// keeps comments, separators, errors and the done sentinel unchanged.
func convertCompletionsLines(lines []byte) []byte {
	out := make([]byte, 0, len(lines))
	for line := range bytes.Lines(lines) {
		if data, ok := bytes.CutPrefix(line, []byte("data:")); ok {
			payload := bytes.TrimSpace(data)
			if converted, ok := protocolopenai.ConvertChatToCompletions(payload); ok {
				out = append(out, "data: "...)
				out = append(out, converted...)
				out = append(out, line[len(bytes.TrimRight(line, "\r\n")):]...)
				continue
			}
		}
		out = append(out, line...)
	}
	return out
}
