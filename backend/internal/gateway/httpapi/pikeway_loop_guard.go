package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"

	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"

	"github.com/TokenFlux/TokenRouter/internal/gateway/pikewayloop"
	"github.com/TokenFlux/TokenRouter/internal/gateway/traffichook"
	"github.com/TokenFlux/TokenRouter/internal/infra/telemetry/logging"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/convert"
)

// pikeway_loop_guard.go is a Pikeway addition: it stops models that go round in
// circles. Package pikewayloop decides what a loop is; this file acts on it.
//
//   - A streamed reply that repeats itself ends with an error. The gateway then
//     behaves as if the client had left. Most upstreams report usage in their last
//     event, so they are read to the end and the whole reply is settled; Gemini
//     reports it in every event and is cancelled.
//   - A conversation that repeats one tool call gets a line for the model on the
//     newest result. When the next request repeats it again, the gateway answers
//     itself, and nothing is sent or charged.
//
// Logs carry counts and tool names, never content.

// Loop guard context key and client error code.
const (
	pikewayLoopKey  = "pikeway_loop_guard"
	replyLoopedCode = "reply_loop"
)

// errReplyLooped is the result of every write after a looping reply was ended.
var errReplyLooped = errors.New("reply ended because the model repeated itself")

// pikewayLoopState belongs to one HTTP request or one WebSocket connection.
type pikewayLoopState struct {
	enabled func(context.Context) bool // administrator's switch
	writer  *pikewayLoopWriter         // HTTP reply, nil for a WebSocket
	frames  *pikewayLoopFrames         // WebSocket turns, shared by every adapter of the connection
}

// pikewayLoopWriter watches a streamed reply on its way to the client.
type pikewayLoopWriter struct {
	gin.ResponseWriter
	calls   pikewayTextCalls // restores calls that the model wrote as text, before the reply is watched
	c       *gin.Context
	source  protocol.ProtocolID // client protocol; empty while the reply is not watched
	model   string              // model named by the client
	cancel  context.CancelFunc  // ends the request like a client that left
	reply   pikewayloop.Reply
	pending []byte            // incomplete stream frame
	trip    *pikewayloop.Trip // loop found inside an incomplete write
	err     error             // result of every write after the end
}

// pikewayLoopFrames checks the turns of one Responses WebSocket. Later frames
// carry only what is new, so the connection keeps the newest items. A nil value
// checks nothing. Reads and writes may overlap.
type pikewayLoopFrames struct {
	c       *gin.Context
	enabled func(context.Context) bool
	mu      sync.Mutex // protects the fields below
	recent  pikewayloop.Conversation
	reply   pikewayloop.Reply
	model   string
	err     error // result of every write after a looping reply was ended
}

// PikewayLoopGuard prepares every gateway request for the loop checks.
func PikewayLoopGuard(enabled func(context.Context) bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if enabled == nil {
			c.Next()
			return
		}
		state := &pikewayLoopState{enabled: enabled}
		c.Set(pikewayLoopKey, state)
		if IsResponsesWSUpgrade(c.Request) {
			c.Next()
			return
		}
		ctx, cancel := context.WithCancel(c.Request.Context())
		defer cancel()
		c.Request = c.Request.WithContext(ctx)
		original := c.Writer
		state.writer = &pikewayLoopWriter{ResponseWriter: original, c: c, cancel: cancel}
		c.Writer = state.writer
		defer func() {
			if c.Writer == state.writer {
				c.Writer = original
			}
		}()
		c.Next()
		state.writer.finish()
	}
}

// pikewayLoopRequest checks the conversation of a generation request and turns
// on the check of its reply. It returns the body to send, or nil after it has
// answered the client itself.
func pikewayLoopRequest(c *gin.Context, in HookedRequest) []byte {
	value, _ := c.Get(pikewayLoopKey)
	state, _ := value.(*pikewayLoopState)
	if state == nil || state.writer == nil || in.Operation != traffichook.OperationGenerate ||
		IsOpenAIResponsesCompactPath(c) || !isJSONObject(in.Body) {
		return in.Body
	}
	state.writer.calls.arm(in)
	if !state.enabled(c.Request.Context()) {
		return in.Body
	}
	if in.Model == "" {
		in.Model = gjson.GetBytes(in.Body, "model").String()
		in.Stream = gjson.GetBytes(in.Body, "stream").Bool()
	}
	state.writer.source, state.writer.model = in.Protocol, in.Model
	loop, found := pikewayloop.FindLoop(in.Protocol, in.Body)
	if !found {
		return in.Body
	}
	log := logging.FromContext(c.Request.Context()).With(zap.String("model", in.Model), zap.Int("turns", loop.Turns), zap.Strings("tools", loop.Tools), zap.Int64("user_id", in.UserID))
	if loop.Turns == pikewayloop.RemindTurns {
		if body, ok := pikewayloop.Remind(in.Protocol, in.Body, loop.Turns); ok {
			log.Info("gateway.tool_loop_reminded")
			return body
		}
	}
	if err := pikewayLocalReply(c, in.Protocol, in.Model, in.Stream, loop.Notice(in.Protocol, in.Body)); err != nil {
		log.Warn("gateway.tool_loop_notice_failed", zap.Error(err))
		return in.Body
	}
	log.Info("gateway.tool_loop_stopped")
	return nil
}

// pikewayLocalReply answers with a finished assistant turn in the client's
// protocol. It fails only before anything was written.
func pikewayLocalReply(c *gin.Context, source protocol.ProtocolID, model string, stream bool, text string) error {
	body, err := convert.PikewayTextReply(source, model, stream, text)
	if err != nil {
		return err
	}
	if !stream {
		c.Data(http.StatusOK, "application/json; charset=utf-8", body)
		return nil
	}
	c.Header("Cache-Control", "no-cache")
	c.Header("X-Accel-Buffering", "no")
	c.Data(http.StatusOK, "text/event-stream; charset=utf-8", body)
	c.Writer.Flush()
	return nil
}

// Write delivers reply bytes and ends the reply after the frame that completes a loop.
func (w *pikewayLoopWriter) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	if w.calls.active(w.ResponseWriter) {
		out := w.calls.rewrite(w.ResponseWriter, p)
		if len(out) == 0 {
			return len(p), nil
		}
		if _, err := w.deliver(out); err != nil {
			return 0, err
		}
		return len(p), nil
	}
	return w.deliver(p)
}

// deliver sends bytes to the client and watches them.
func (w *pikewayLoopWriter) deliver(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	if err != nil || w.source == "" || !strings.Contains(strings.ToLower(w.Header().Get("Content-Type")), "text/event-stream") {
		return n, err
	}
	w.pending = append(w.pending, p...)
	for {
		frame, rest := traffichook.NextFrame(w.pending)
		if frame == nil {
			break
		}
		w.pending = rest
		if _, body, ok := traffichook.ReadFrame(frame); ok {
			// EndsStream also names the first event of a Messages stream.
			if traffichook.EndsStream(body) && gjson.GetBytes(body, "type").String() != "message_start" {
				w.source = "" // the reply is complete
				break
			}
			if w.trip == nil {
				if trip, looped := w.reply.Event(body); looped {
					w.trip = &trip
				}
			}
		}
	}
	switch {
	case w.source == "" || len(w.pending) > traffichook.MaxBody:
		w.source, w.pending = "", nil
	case len(w.pending) == 0 && w.trip != nil:
		return n, w.end()
	case len(w.pending) == 0:
		w.pending = w.pending[:0:0] // the rest of a frame can be large
	}
	return n, nil
}

// WriteString delivers string output like Write.
func (w *pikewayLoopWriter) WriteString(s string) (int, error) { return w.Write([]byte(s)) }

// Unwrap exposes the inner writer to http.ResponseController deadlines.
func (w *pikewayLoopWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Size counts bytes that are still held back or were left out. The handler sees
// them as written, because a retry after them would repeat the reply.
func (w *pikewayLoopWriter) Size() int {
	if size := w.ResponseWriter.Size(); w.calls.withheld == 0 {
		return size
	} else {
		return max(size, 0) + w.calls.withheld
	}
}

// Written reports whether the handler can no longer replace its response.
func (w *pikewayLoopWriter) Written() bool { return w.Size() >= 0 }

// finish delivers what is held back when the handler is done.
func (w *pikewayLoopWriter) finish() {
	if rest := w.calls.flush(); len(rest) > 0 && w.err == nil {
		_, _ = w.ResponseWriter.Write(rest)
	}
}

// end sends the error and makes the handler treat the client as gone.
func (w *pikewayLoopWriter) end() error {
	w.err = errReplyLooped
	failure := pikewayLoopFailure(w.c, *w.trip, w.model)
	_, _ = w.ResponseWriter.Write(failure.event(w.source, ErrorRequestID(w.c), w.model))
	w.Flush()
	w.cancel()
	return w.err
}

// pikewayLoopFailure records a looping reply and returns the client error.
func pikewayLoopFailure(c *gin.Context, trip pikewayloop.Trip, model string) hookFailure {
	failure := hookFailure{status: http.StatusBadGateway, kind: "api_error", code: replyLoopedCode, message: trip.Message()}
	RecordOpsStreamError(c, OpsStreamError{ErrType: failure.kind, Code: failure.code, Message: failure.message, IntendedStatus: failure.status})
	logging.FromContext(c.Request.Context()).Info("gateway.reply_loop_stopped", zap.String("model", model), zap.String("channel", trip.Channel), zap.String("kind", trip.Kind), zap.Int("window", trip.Window))
	return failure
}

// pikewayLoopFramesOf returns the checks of one connection.
func pikewayLoopFramesOf(c *gin.Context) *pikewayLoopFrames {
	value, _ := c.Get(pikewayLoopKey)
	state, _ := value.(*pikewayLoopState)
	if state == nil {
		return nil
	}
	if state.frames == nil {
		state.frames = &pikewayLoopFrames{c: c, enabled: state.enabled}
	}
	return state.frames
}

// receive reminds the model on a client frame that repeats a tool call. It never
// answers the turn itself: the next frame would continue a response that the
// upstream does not know.
func (f *pikewayLoopFrames) receive(ctx context.Context, frame []byte) []byte {
	if f == nil || !isJSONObject(frame) || !startsTurn(frame) {
		return frame
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reply = pikewayloop.Reply{}
	if model := gjson.GetBytes(frame, "model").String(); model != "" {
		f.model = model
	}
	if !f.enabled(ctx) {
		f.recent = pikewayloop.Conversation{}
		return frame
	}
	loop, found := f.recent.Request(frame)
	if !found {
		return frame
	}
	changed, ok := pikewayloop.Remind(protocol.ProtocolOpenAIResponses, frame, loop.Turns)
	if ok {
		logging.FromContext(ctx).Info("gateway.tool_loop_reminded", zap.String("model", f.model), zap.Int("turns", loop.Turns), zap.Strings("tools", loop.Tools))
	}
	return changed
}

// sent reads a delivered server frame. After a loop it reports the error to the
// client and closes the connection, which the session treats as a client that
// left: it still settles the usage.
func (f *pikewayLoopFrames) sent(ctx context.Context, conn *coderws.Conn, frame []byte) error {
	if f == nil {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil || !f.enabled(ctx) {
		return f.err
	}
	f.recent.Event(frame)
	trip, looped := f.reply.Event(frame)
	if !looped {
		return nil
	}
	f.err = fmt.Errorf("%w: %w", errReplyLooped, net.ErrClosed)
	pikewayLoopFailure(f.c, trip, f.model).writeFrame(ctx, conn)
	// The close handshake needs the session's reader and must not block its writer.
	go func() { _ = conn.Close(coderws.StatusTryAgainLater, "model repeated itself") }()
	return f.err
}

// blocked reports the end of a looping reply before another frame is written.
func (f *pikewayLoopFrames) blocked() error {
	if f == nil {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.err
}
