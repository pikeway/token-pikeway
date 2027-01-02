package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	"github.com/TokenFlux/TokenRouter/internal/gateway/traffichook"
	gatewayws "github.com/TokenFlux/TokenRouter/internal/gateway/ws"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
)

// traffic_hook_ws.go places extension hooks on the client side of a Responses
// WebSocket. Every response.create frame is one client request: its hook runs
// while the frame is read, before the gateway parses it, and its stream events
// pass the same extensions while they are written. Frames reach the hooks only
// through WSClientFrames, so all transports behind the entry behave alike.
//
// A refused frame or a failed required extension ends the connection with one
// error event, like other local denials of this entry. An outbound failure is
// reported to the session as a closed client socket, which drains the
// upstream and settles the usage it reported.

// hookErrorWriteTimeout bounds the last error event of a connection.
const hookErrorWriteTimeout = 2 * time.Second

// clientTurns owns the extension chains of one client connection. Reads and
// writes may overlap; a chain itself is used by one of them at a time.
type clientTurns struct {
	ctx      context.Context      // connection lifetime
	c        *gin.Context         // upgrade request, for failure observations
	registry traffichook.Registry // extension lookup, repeated for every turn
	groupID  int64                // serving group identifier
	userID   int64                // authenticated caller
	model    string               // model of the latest response.create frame, owned by the reader
	// mu protects the fields below.
	mu      sync.Mutex
	waiting []traffichook.Chain // chains of unfinished turns, oldest first; nil entries have no extension
	ended   bool                // the oldest turn has reported its outcome
	err     error               // result of every write after the connection ended
}

// HookClientTurns prepares extension hooks for the frames of one connection.
// It must run before the first frame is read. The returned function releases
// the extensions when the session ends.
func HookClientTurns(ctx context.Context, c *gin.Context, key *apikey.APIKey, userID int64) (release func()) {
	value, _ := c.Get(trafficHookRegistryKey)
	registry, _ := value.(traffichook.Registry)
	if registry == nil || key == nil || key.GroupID == nil {
		return func() {}
	}
	turns := &clientTurns{ctx: ctx, c: c, registry: registry, groupID: *key.GroupID, userID: userID}
	c.Set(trafficHookTurnsKey, turns)
	return turns.close
}

// ClientFrames adapts a client connection together with the extension hooks
// that HookClientTurns prepared for it.
func ClientFrames(c *gin.Context, conn *coderws.Conn) WSClientFrames {
	value, _ := c.Get(trafficHookTurnsKey)
	turns, _ := value.(*clientTurns)
	return WSClientFrames{Conn: conn, turns: turns, loops: pikewayLoopFramesOf(c)} // Pikeway: loops
}

// receive passes one client frame through the request hooks. Frames that are
// not JSON objects stay unchanged for the gateway's own rejection.
func (t *clientTurns) receive(conn *coderws.Conn, frame []byte) ([]byte, error) {
	if !t.registry.Active() {
		t.begin(frame, nil)
		return frame, nil
	}
	if !isJSONObject(frame) || onlyCancels(frame) {
		return frame, nil
	}
	starts := startsTurn(frame)
	if model := gjson.GetBytes(frame, "model").String(); starts && model != "" {
		t.model = model
	}
	chain := t.registry.Open(traffichook.Call{
		Protocol: protocol.ProtocolOpenAIResponses, Operation: traffichook.OperationGenerate,
		Model: t.model, Stream: true, GroupID: t.groupID, UserID: t.userID,
	})
	if chain != nil && chain.HandlesRequests() {
		changed, err := chain.Request(t.ctx, frame, traffichook.CheckRequest)
		if err != nil {
			chain.Close()
			return nil, t.refuse(conn, err)
		}
		frame = changed
	}
	if starts {
		t.begin(frame, chain)
	} else if chain != nil {
		chain.Close()
	}
	return frame, nil
}

// begin queues the chain of a new turn. A client that waited for the previous
// outcome leaves no unfinished turn behind.
func (t *clientTurns) begin(frame []byte, chain traffichook.Chain) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if chain == nil && len(t.waiting) == 0 || !startsTurn(frame) {
		return
	}
	if t.ended {
		t.drop(len(t.waiting))
	}
	t.waiting = append(t.waiting, chain)
}

// refuse reports a refused client frame and returns the matching close instruction.
func (t *clientTurns) refuse(conn *coderws.Conn, cause error) error {
	failure := hookFailureOf(cause)
	if clientGone(t.ctx) {
		return gatewayws.NewClientCloseError(int(coderws.StatusGoingAway), "websocket request canceled", cause)
	}
	status := coderws.StatusTryAgainLater
	if failure.status != http.StatusServiceUnavailable {
		status = coderws.StatusPolicyViolation
		MarkOpsClientBusinessLimited(t.c, OpsClientBusinessLimitedReasonLocalPolicyDenied)
	}
	failure.writeFrame(t.ctx, conn)
	return gatewayws.NewClientCloseError(int(status), failure.message, cause)
}

// deliver passes one server frame through the chain of its turn. A nil frame
// is not sent. After a failure every later frame is refused.
func (t *clientTurns) deliver(conn *coderws.Conn, frame []byte) ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.err != nil || len(t.waiting) == 0 {
		return frame, t.err
	}
	name, readable := traffichook.ReadEvent(frame)
	ends := traffichook.EndsStream(frame)
	if t.ended && !ends && len(t.waiting) > 1 {
		t.drop(1)
		t.ended = false
	}
	t.ended = t.ended || ends
	chain := t.waiting[0]
	if chain == nil || !readable || !chain.HandlesEvents() {
		return frame, nil
	}
	result, err := chain.Event(t.ctx, name, frame, traffichook.CheckEvent)
	if err == nil {
		return result, nil
	}
	// The session treats a closed client socket as a disconnect and still settles usage.
	t.err = fmt.Errorf("connection ended by a gateway extension: %w (%w)", net.ErrClosed, err)
	if !clientGone(t.ctx) {
		failure := hookFailureOf(err)
		failure.observe(t.c)
		failure.writeFrame(t.ctx, conn)
		// The close handshake needs the session's reader and must not block its writer.
		go func() { _ = conn.Close(coderws.StatusTryAgainLater, "gateway extension ended the response") }()
	}
	return nil, t.err
}

// drop releases the oldest turns. The caller holds the lock.
func (t *clientTurns) drop(count int) {
	for _, chain := range t.waiting[:count] {
		if chain != nil {
			chain.Close()
		}
	}
	t.waiting, t.ended = t.waiting[count:], false
}

// close releases every remaining turn at the end of the connection.
func (t *clientTurns) close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.drop(len(t.waiting))
}

// writeFrame sends the failure as one error event.
func (f hookFailure) writeFrame(ctx context.Context, conn *coderws.Conn) {
	// The fields are strings and one integer, which always encode.
	payload, _ := json.Marshal(gin.H{"type": "error", "status": f.status, "error": gin.H{"type": f.kind, "code": f.code, "message": f.message}})
	ctx, cancel := context.WithTimeout(ctx, hookErrorWriteTimeout)
	defer cancel()
	_ = conn.Write(ctx, coderws.MessageText, payload)
}

// startsTurn reports whether a client frame asks for a response. The gateway
// reads a frame without a type as response.create.
func startsTurn(frame []byte) bool {
	kind := gjson.GetBytes(frame, "type").String()
	return kind == "" || kind == "response.create"
}

// onlyCancels reports a frame that stops a response and carries nothing else.
// Any other field sends the frame through the hooks.
func onlyCancels(frame []byte) bool {
	cancels := false
	plain := true
	gjson.ParseBytes(frame).ForEach(func(key, value gjson.Result) bool {
		switch key.String() {
		case "type":
			cancels = value.String() == "response.cancel"
			plain = plain && cancels
		case "event_id", "response_id":
		default:
			plain = false
		}
		return plain
	})
	return cancels && plain
}
