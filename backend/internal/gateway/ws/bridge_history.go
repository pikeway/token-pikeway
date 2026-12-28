package ws

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"sync/atomic"

	"github.com/tidwall/gjson"

	gatewayexecution "github.com/TokenFlux/TokenRouter/internal/gateway/execution"
)

// bridge_history.go retains the conversation of an HTTP-bridged WebSocket.
// HTTP cannot resolve a previous response of this connection, so the bridge
// replays earlier input and output itself. Long sessions with images make that
// history large; it is bounded per connection and per process, and a turn that
// needs a dropped history asks the client to reconnect with full input.

const (
	bridgeHistoryConnectionLimit int64 = 64 << 20
	bridgeHistoryProcessLimit    int64 = 512 << 20
	bridgeHistoryItemOverhead    int64 = 64 // slice entry and allocation cost
)

// ErrBridgeHistoryUnavailable marks a turn that depends on replay history the
// gateway no longer holds. It is a local limit, never a provider failure.
var ErrBridgeHistoryUnavailable = errors.New("websocket bridge replay history unavailable")

// bridgeHistoryProcessBytes counts the history held by all connections.
var bridgeHistoryProcessBytes atomic.Int64

// bridgeHistory belongs to one connection; its caller serializes turns.
type bridgeHistory struct {
	codec    ReplayCodec
	platform string
	replay   replayInput // history sent to the current provider
	failover replayInput // full history for a replacement provider
	// parent is the response whose conversation the history holds. A turn may
	// continue only from it.
	parent string
	lost   bool  // an earlier turn could not be retained
	held   int64 // bytes reserved from the process budget
}

// replayInput keeps input presence apart from an explicitly empty sequence.
type replayInput struct {
	items  []json.RawMessage
	exists bool
}

// bridgeTurn is the input of one turn, before its output is known.
type bridgeTurn struct {
	replay, failover replayInput
	retained         bool
}

// begin combines payload with the history when the turn needs it. Without that
// need the payload is self-contained and starts a new history. A request too
// large to retain is still served and can still move to another provider.
func (h *bridgeHistory) begin(payload []byte, needsHistory bool) (bridgeTurn, error) {
	if needsHistory && h.lost {
		return bridgeTurn{}, bridgeHistoryClosed()
	}
	if !needsHistory {
		h.reset()
	}
	items, exists, err := h.codec.Extract(payload)
	if err != nil {
		return bridgeTurn{}, err
	}
	var turn bridgeTurn
	if h.resize(h.held + replayBytes(items)) {
		// Own the items, otherwise a single one keeps its whole frame alive.
		owned := make([]json.RawMessage, len(items))
		for i, item := range items {
			owned[i] = bytes.Clone(item)
		}
		turn.replay.items, turn.replay.exists = h.codec.BuildFromItems(h.replay.items, h.replay.exists, owned, exists, needsHistory)
		turn.failover.items, turn.failover.exists = h.codec.BuildFromItems(h.failover.items, h.failover.exists, owned, exists, needsHistory)
		turn.retained = h.resize(replayUnionBytes(turn.replay.items, turn.failover.items))
	}
	if turn.retained {
		return turn, nil
	}
	if needsHistory {
		return bridgeTurn{}, bridgeHistoryClosed()
	}
	h.reset()
	return bridgeTurn{failover: replayInput{items: items, exists: exists}}, nil
}

// finish stores the completed turn. Only a completed response can be continued.
func (h *bridgeHistory) finish(turn bridgeTurn, result *gatewayexecution.Observation) {
	h.parent = ""
	switch result.UpstreamTerminalEvent {
	case "response.completed", "response.done", "response.incomplete":
		h.parent = result.RequestID
	}
	if !turn.retained {
		h.drop()
		return
	}
	output, outputExists := result.WSReplayInput()
	fullOutput := result.WSProviderFailoverReplayInput()
	h.replay = replayInput{exists: turn.replay.exists || outputExists}
	h.failover = replayInput{exists: turn.failover.exists || len(fullOutput) > 0}
	if window := compactedWindow(h.platform, turn.replay.items, fullOutput); window != nil {
		h.replay.items, h.failover.items = window, window
	} else {
		input, failover := turn.replay.items, turn.failover.items
		if h.platform == "openai" {
			input, failover = withoutCompactionTrigger(input), withoutCompactionTrigger(failover)
		}
		h.replay.items = h.codec.Combine(input, output)
		h.failover.items = h.codec.Combine(failover, fullOutput)
	}
	if !h.resize(replayUnionBytes(h.replay.items, h.failover.items)) {
		h.drop()
		return
	}
	h.lost = false
}

// strip removes ciphertext the upstream already rejected in this session.
func (h *bridgeHistory) strip(digests map[string]struct{}) {
	for _, input := range []*replayInput{&h.replay, &h.failover} {
		if input.exists {
			input.items, _ = h.codec.StripItems(input.items, digests)
		}
	}
}

// reset starts an empty history and returns its budget.
func (h *bridgeHistory) reset() {
	h.replay, h.failover, h.parent, h.lost = replayInput{}, replayInput{}, "", false
	h.resize(0)
}

// drop forgets history that later turns may still refer to.
func (h *bridgeHistory) drop() {
	parent := h.parent
	h.reset()
	h.parent, h.lost = parent, true
}

func (h *bridgeHistory) resize(size int64) bool {
	delta := size - h.held
	if delta > 0 && (size > bridgeHistoryConnectionLimit || bridgeHistoryProcessBytes.Load()+delta > bridgeHistoryProcessLimit) {
		return false
	}
	bridgeHistoryProcessBytes.Add(delta)
	h.held = size
	return true
}

func bridgeHistoryClosed() error {
	return NewClientCloseError(1013, "bridge replay history unavailable; reconnect and send full input", ErrBridgeHistoryUnavailable)
}

func replayBytes(items []json.RawMessage) int64 {
	size := int64(len(items)) * bridgeHistoryItemOverhead
	for _, item := range items {
		size += int64(len(item))
	}
	return size
}

// replayUnionBytes counts a body referenced by both sequences once.
func replayUnionBytes(a, b []json.RawMessage) int64 {
	seen := make(map[*byte]struct{}, len(a))
	for _, item := range a {
		if len(item) > 0 {
			seen[&item[0]] = struct{}{}
		}
	}
	size := replayBytes(a) + int64(len(b))*bridgeHistoryItemOverhead
	for _, item := range b {
		if len(item) == 0 {
			continue
		}
		if _, shared := seen[&item[0]]; !shared {
			size += int64(len(item))
		}
	}
	return size
}

// compactedWindow returns the conversation that follows a compaction turn: the
// encrypted compaction item and everything after it replace the old history.
func compactedWindow(platform string, input, output []json.RawMessage) []json.RawMessage {
	if platform != "openai" || len(withoutCompactionTrigger(input)) == len(input) {
		return nil
	}
	for i, item := range slices.Backward(output) {
		fields := gjson.GetManyBytes(item, "type", "encrypted_content")
		if (fields[0].Str == "compaction" || fields[0].Str == "compaction_summary") && fields[1].Str != "" {
			return slices.Clone(output[i:])
		}
	}
	return nil
}

// withoutCompactionTrigger removes a final compaction_trigger, which commands
// one turn and is not part of the conversation.
func withoutCompactionTrigger(items []json.RawMessage) []json.RawMessage {
	if n := len(items); n > 0 && gjson.GetBytes(items[n-1], "type").Str == "compaction_trigger" {
		return items[:n-1]
	}
	return items
}
