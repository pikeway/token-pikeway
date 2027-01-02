package httpapi

import (
	"bytes"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/gateway/traffichook"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/pikewaycalls"
)

// pikeway_text_calls.go is a Pikeway addition: it restores tool calls that a model
// wrote into its text, in Chat Completions and Messages replies. Converted routes
// were already read by the conversion; here are the native ones, whose bytes pass
// from the upstream to the client. Package pikewaycalls has the rules.

// heldHeartbeat is how long a client hears nothing while a call is held back.
const heldHeartbeat = 10 * time.Second

// pikewayTextCalls rewrites one reply. Its zero value changes nothing.
type pikewayTextCalls struct {
	native   pikewaycalls.Native
	source   protocol.ProtocolID
	stream   bool      // events are rewritten; otherwise one complete reply
	decided  bool      // the reply's format is known
	pending  []byte    // incomplete stream frame
	withheld int       // bytes taken from the handler that the client did not get
	heard    time.Time // last bytes sent to the client
}

// arm prepares the rewriting for a request that offers functions.
func (t *pikewayTextCalls) arm(in HookedRequest) {
	newID := func(prefix string) string { return prefix + strings.ReplaceAll(uuid.NewString(), "-", "")[:24] }
	*t = pikewayTextCalls{source: in.Protocol}
	switch in.Protocol {
	case protocol.ProtocolAnthropicMessages:
		t.native = pikewaycalls.NewMessages(in.Body, newID)
	case protocol.ProtocolOpenAIChatCompletions:
		t.native = pikewaycalls.NewChat(in.Body, newID)
	}
}

// active reports whether the next bytes can contain a written call. The first body
// bytes decide it for the whole reply.
func (t *pikewayTextCalls) active(w gin.ResponseWriter) bool {
	if t.native == nil {
		return false
	}
	if t.decided {
		return true
	}
	kind := strings.ToLower(w.Header().Get("Content-Type"))
	t.decided, t.stream = true, strings.Contains(kind, "text/event-stream")
	if status := w.Status(); status < http.StatusOK || status >= http.StatusMultipleChoices || !t.stream && !strings.Contains(kind, "json") {
		t.native = nil
	}
	return t.native != nil
}

// rewrite returns the bytes to send in place of p.
func (t *pikewayTextCalls) rewrite(w gin.ResponseWriter, p []byte) []byte {
	if !t.stream {
		return t.reply(w, p)
	}
	t.pending = append(t.pending, p...)
	var out []byte
	for {
		frame, rest := traffichook.NextFrame(t.pending)
		if frame == nil {
			break
		}
		t.pending = rest
		out = append(out, t.frame(frame)...)
	}
	if len(t.pending) > traffichook.MaxBody {
		out = append(append(out, t.encode(t.native.Flush())...), t.pending...)
		t.pending, t.native = nil, nil
	}
	now := time.Now()
	if len(out) == 0 {
		// The handler must not change headers or switch providers any more.
		w.WriteHeaderNow()
		t.withheld += len(p)
		if t.heard.IsZero() {
			t.heard = now
		}
		if now.Sub(t.heard) < heldHeartbeat || len(t.pending) > 0 {
			return nil
		}
		if out = []byte(": keepalive\n\n"); t.source == protocol.ProtocolAnthropicMessages {
			out = t.encode([][]byte{[]byte(`{"type":"ping"}`)})
		}
	}
	t.heard = now
	return out
}

// frame returns the frames to send in place of one frame.
func (t *pikewayTextCalls) frame(frame []byte) []byte {
	_, body, ok := traffichook.ReadFrame(frame)
	if !ok {
		if bytes.Contains(frame, []byte("[DONE]")) || bytes.Contains(frame, []byte(`"error"`)) {
			return append(t.encode(t.native.Flush()), frame...)
		}
		return frame // a heartbeat
	}
	events := t.native.Event(body)
	if n := len(events); n > 0 && &events[n-1][0] == &body[0] {
		return append(t.encode(events[:n-1]), frame...) // unchanged bytes
	}
	return t.encode(events)
}

// encode writes events as stream frames.
func (t *pikewayTextCalls) encode(events [][]byte) []byte {
	var out []byte
	for _, body := range events {
		if t.source == protocol.ProtocolAnthropicMessages {
			out = append(append(append(out, "event: "...), gjson.GetBytes(body, "type").String()...), '\n')
		}
		out = append(append(append(out, "data: "...), body...), "\n\n"...)
	}
	return out
}

// reply rewrites a complete reply that arrives in one piece, as every handler sends it.
func (t *pikewayTextCalls) reply(w gin.ResponseWriter, p []byte) []byte {
	if len(bytes.TrimSpace(p)) == 0 {
		return p // keeps a waiting client connected
	}
	native := t.native
	t.native = nil
	if !isJSONObject(p) {
		return p
	}
	changed := native.Reply(p)
	if len(changed) != len(p) && w.Header().Get("Content-Length") != "" {
		if w.Written() {
			return p // the announced length is already sent
		}
		w.Header().Del("Content-Length")
	}
	return changed
}

// flush returns everything that is still held back.
func (t *pikewayTextCalls) flush() []byte {
	if t.native == nil || !t.stream {
		return nil
	}
	rest := append(t.encode(t.native.Flush()), t.pending...)
	t.native, t.pending = nil, nil
	return rest
}
