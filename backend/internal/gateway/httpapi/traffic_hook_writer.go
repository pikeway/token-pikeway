package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/TokenFlux/TokenRouter/internal/gateway/traffichook"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/gemini"
	"github.com/TokenFlux/TokenRouter/internal/server/httpx"
)

// traffic_hook_writer.go applies extension hooks to successful replies. The
// mode is chosen when the response commits: event streams are split into
// frames and delivered one by one, and complete JSON replies are held until the
// handler finishes. Errors and other content types pass through.
//
// Accepted bytes count as written for the handlers above, because a provider
// retry after the first accepted byte would repeat output. A failure after that
// point can therefore only end the reply. The handler then sees a failed client
// write and uses its ordinary disconnect path, which drains the upstream and
// settles the usage it reported.

const (
	hookUndecided hookDelivery = iota // no body byte seen yet
	hookPass                          // bytes go straight to the client
	hookReply                         // a JSON reply is being collected
	hookEvents                        // stream events are checked one by one
	hookEnded                         // an extension ended the reply
)

// hookDelivery is the way one response reaches the client.
type hookDelivery int

// hookWriter delivers one response through the extensions of its request. Its
// callers serialize writes, including heartbeats.
type hookWriter struct {
	gin.ResponseWriter
	c        *gin.Context         // request, for failure observations
	registry traffichook.Registry // extension lookup of the request hook
	chain    traffichook.Chain    // extensions of this request, nil until its request hook ran
	call     traffichook.Call     // request identity, for error formats
	ctx      context.Context      // client lifetime at the time of the request hook
	mode     hookDelivery         // chosen at the first body byte
	pending  []byte               // collected reply or incomplete stream frame
	dropped  int                  // bytes of events that an extension omitted
	err      error                // result of every write after the reply ended
}

// arm enables reply hooks for the request. The chain is closed by finish.
func (w *hookWriter) arm(ctx context.Context, call traffichook.Call, chain traffichook.Chain) {
	w.ctx, w.call, w.chain = ctx, call, chain
}

// decide chooses the delivery from the status and content type being committed.
func (w *hookWriter) decide() {
	if w.mode != hookUndecided || w.chain == nil {
		return
	}
	status, contentType := w.Status(), strings.ToLower(w.Header().Get("Content-Type"))
	switch {
	case status < http.StatusOK || status >= http.StatusMultipleChoices:
		w.mode = hookPass
	case strings.Contains(contentType, "text/event-stream") && w.chain.HandlesEvents():
		w.mode = hookEvents
	case strings.Contains(contentType, "json") && w.chain.HandlesResponses():
		w.mode = hookReply
	default:
		w.mode = hookPass
	}
	if w.mode != hookPass {
		// The delivered length can differ from the length the handler announced.
		w.Header().Del("Content-Length")
	}
}

// Write accepts response bytes in the chosen delivery mode.
func (w *hookWriter) Write(p []byte) (int, error) {
	w.decide()
	switch w.mode {
	case hookReply:
		if len(w.pending) == 0 && len(bytes.TrimSpace(p)) == 0 {
			// Whitespace before the reply keeps a waiting client connected.
			return w.ResponseWriter.Write(p)
		}
		w.pending = append(w.pending, p...)
		if len(w.pending) > traffichook.MaxBody {
			// The chain applies each extension's failure policy to the oversized reply.
			w.mode = hookPass
			if err := w.deliverReply(); err != nil {
				return 0, err
			}
		}
		return len(p), nil
	case hookEvents:
		w.pending = append(w.pending, p...)
		if err := w.deliverFrames(); err != nil {
			return 0, err
		}
		return len(p), nil
	case hookEnded:
		return 0, w.err
	}
	return w.ResponseWriter.Write(p)
}

// WriteString accepts string output like Write.
func (w *hookWriter) WriteString(s string) (int, error) { return w.Write([]byte(s)) }

// WriteHeaderNow commits headers unless a collected reply can still change them.
func (w *hookWriter) WriteHeaderNow() {
	if w.decide(); w.mode != hookReply {
		w.ResponseWriter.WriteHeaderNow()
	}
}

// Flush sends delivered bytes, which for a collected reply are heartbeats only.
func (w *hookWriter) Flush() {
	if w.decide(); w.mode != hookReply || w.ResponseWriter.Written() {
		w.ResponseWriter.Flush()
	}
}

// Written reports whether the handler can no longer replace its response.
func (w *hookWriter) Written() bool { return w.Size() >= 0 }

// Size counts delivered bytes and bytes that the client has not received. A
// reply that an extension ended counts as started even without any byte.
func (w *hookWriter) Size() int {
	size := w.ResponseWriter.Size()
	if held := len(w.pending) + w.dropped; held > 0 || w.mode == hookEnded {
		return max(size, 0) + held
	}
	return size
}

// Unwrap exposes the inner writer to http.ResponseController deadlines.
func (w *hookWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// finish delivers what the handler left behind and closes the chain. After a
// panic the collected reply is dropped, and the recovery middleware answers.
func (w *hookWriter) finish(completed bool) {
	if w.chain == nil {
		return
	}
	defer w.chain.Close()
	if !completed || len(w.pending) == 0 {
		w.pending = nil
		return
	}
	switch w.mode {
	case hookReply:
		_ = w.deliverReply()
	case hookEvents:
		// The upstream ended without a blank line after its last event.
		frame := w.pending
		w.pending = nil
		_ = w.deliverFrame(frame)
	}
}

// deliverReply passes the collected reply through the chain and writes the
// result. A reply that is not one JSON object is the handler's own failure and
// stays unchanged.
func (w *hookWriter) deliverReply() error {
	body := w.pending
	w.pending = nil
	if len(body) <= traffichook.MaxBody && !isJSONObject(body) {
		_, err := w.ResponseWriter.Write(body)
		return err
	}
	result, err := w.chain.Response(w.ctx, body, traffichook.CheckResponse)
	if err != nil {
		return w.end(err)
	}
	_, err = w.ResponseWriter.Write(result)
	return err
}

// deliverFrames writes every complete frame and keeps the incomplete rest.
func (w *hookWriter) deliverFrames() error {
	buffer := w.pending
	for {
		frame, rest := traffichook.NextFrame(buffer)
		if frame == nil {
			break
		}
		if err := w.deliverFrame(frame); err != nil {
			return err
		}
		buffer = rest
	}
	w.pending = append(w.pending[:0], buffer...)
	if len(w.pending) > traffichook.MaxBody {
		// An event this large cannot reach an extension; the chain decides by policy.
		if _, err := w.chain.Event(w.ctx, "", w.pending, traffichook.CheckEvent); err != nil {
			return w.end(err)
		}
		rest := w.pending
		w.pending, w.mode = nil, hookPass
		_, err := w.ResponseWriter.Write(rest)
		return err
	}
	return nil
}

// deliverFrame passes one event through the chain. Heartbeats and error events
// reach the client unread.
func (w *hookWriter) deliverFrame(frame []byte) error {
	name, body, ok := traffichook.ReadFrame(frame)
	if ok {
		result, err := w.chain.Event(w.ctx, name, body, traffichook.CheckEvent)
		if err != nil {
			return w.end(err)
		}
		if result == nil {
			w.dropped += len(frame)
			return nil
		}
		if !bytes.Equal(result, body) {
			if frame, err = traffichook.WriteFrame(frame, result); err != nil {
				return w.end(err)
			}
		}
	}
	_, err := w.ResponseWriter.Write(frame)
	return err
}

// end replaces the rest of the reply by one error in the client's protocol.
// Every later write reports the same failure, so nothing follows that error.
func (w *hookWriter) end(cause error) error {
	w.mode, w.pending = hookEnded, nil
	w.err = fmt.Errorf("reply ended by a gateway extension: %w", cause)
	if clientGone(w.ctx) {
		return w.err
	}
	failure := hookFailureOf(cause)
	failure.observe(w.c)
	if strings.Contains(strings.ToLower(w.Header().Get("Content-Type")), "text/event-stream") {
		_, _ = w.ResponseWriter.Write(failure.event(w.call.Protocol, ErrorRequestID(w.c), w.call.Model))
		w.ResponseWriter.Flush()
		return w.err
	}
	if !w.ResponseWriter.Written() {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.ResponseWriter.WriteHeader(failure.status)
	}
	_, _ = w.ResponseWriter.Write(failure.body(w.call.Protocol))
	return w.err
}

// observe records a failure that reached the client after the handler had
// answered. Only a failed extension counts against the service objective.
func (f hookFailure) observe(c *gin.Context) {
	if f.code == hookUnavailableCode {
		MarkOpsStreamFailure(c, f.kind, f.code, f.message, f.status)
		return
	}
	MarkOpsStreamError(c, f.kind, f.message, f.status)
}

// body formats the failure as a complete JSON reply.
func (f hookFailure) body(source protocol.ProtocolID) []byte {
	switch source {
	case protocol.ProtocolAnthropicMessages:
		return marshalError(gin.H{"type": "error", "error": gin.H{"type": f.kind, "code": f.code, "message": f.message}})
	case protocol.ProtocolGeminiGenerateContent:
		return marshalError(gin.H{"error": gin.H{"code": f.status, "message": f.message, "status": httpx.HTTPStatusToGoogleStatus(f.status)}})
	case protocol.ProtocolGeminiInteractions:
		return gemini.EncodeInteractionsError(gemini.InteractionsErrorCode(f.status), f.message)
	}
	return marshalError(OpenAIErrorEnvelope(f.kind, f.code, f.message))
}

// event formats the failure as the last event of a stream.
func (f hookFailure) event(source protocol.ProtocolID, requestID, model string) []byte {
	switch source {
	case protocol.ProtocolGeminiGenerateContent:
		return fmt.Appendf(nil, "data: %s\n\n", f.body(source))
	case protocol.ProtocolGeminiInteractions:
		return fmt.Appendf(nil, "event: error\ndata: %s\n\n", gemini.EncodeInteractionsErrorEvent(gemini.InteractionsErrorCode(f.status), f.message))
	case protocol.ProtocolOpenAIResponses, protocol.ProtocolResponsesCompact:
		if payload, err := responsesFailedPayload(f.kind, f.code, f.message, requestID, model); err == nil {
			return fmt.Appendf(nil, "event: response.failed\ndata: %s\n\n", payload)
		}
	}
	return fmt.Appendf(nil, "event: error\ndata: %s\n\n", f.body(source))
}

// marshalError encodes an envelope of strings and numbers, which cannot fail.
func marshalError(envelope gin.H) []byte {
	body, _ := json.Marshal(envelope)
	return body
}
