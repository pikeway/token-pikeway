package convert

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// tool_call_ids.go rewrites tool call IDs that the upstream would refuse.
// Clients return the IDs of whichever model answered earlier, and the formats
// differ: Kimi issues "functions.search:0", which Anthropic rejects, and some
// gateways issue IDs longer than OpenAI allows. A call and its result get the
// same replacement, and the same ID gets the same one in every turn, so pairs
// stay intact and the upstream prompt cache keeps matching.

const (
	// maxOpenAICallIDLength is OpenAI's limit for call_id and tool_call_id.
	maxOpenAICallIDLength = 64
	// callIDDigestLength is the length of the digest that keeps two different
	// IDs apart after their invalid characters were replaced.
	callIDDigestLength = 16
)

// legalizeToolCallIDs replaces the call IDs in req that route's upstream does
// not accept and records LossIDRewritten for each changed part. Requests that
// stay in their protocol are left alone; empty IDs belong to the encoders,
// which pair unnamed calls by position.
func legalizeToolCallIDs(req *ir.Request, coords *sourceCoords, route Route) []ir.Loss {
	if route.Client == route.Upstream {
		return nil
	}
	var losses []ir.Loss
	for m := range req.Messages {
		for p := range req.Messages[m].Parts {
			part := &req.Messages[m].Parts[p]
			var id *string
			switch {
			case part.Kind == ir.PartToolCall && part.Call != nil:
				id = &part.Call.CallID
			case part.Kind == ir.PartToolResult && part.Result != nil:
				id = &part.Result.CallID
			default:
				continue
			}
			legal := legalToolCallID(*id, route.Upstream)
			if legal == *id {
				continue
			}
			*id = legal
			if path := coords.origPartPath(m, p); path != "" {
				losses = append(losses, ir.Loss{Kind: ir.LossIDRewritten, Path: path + ".call_id"})
			}
		}
	}
	return losses
}

// legalToolCallID returns id if upstream accepts it, otherwise a readable
// replacement with a digest of the original.
func legalToolCallID(id string, upstream protocol.ProtocolID) string {
	if id == "" {
		return id
	}
	switch upstream {
	case protocol.ProtocolAnthropicMessages:
		if !strings.ContainsFunc(id, invalidCallIDRune) {
			return id
		}
	case protocol.ProtocolOpenAIResponses, protocol.ProtocolOpenAIChatCompletions:
		if len(id) <= maxOpenAICallIDLength {
			return id
		}
	default:
		return id
	}
	sum := sha256.Sum256([]byte(id))
	readable := strings.Map(func(r rune) rune {
		if invalidCallIDRune(r) {
			return '_'
		}
		return r
	}, id)
	return readable[:min(len(readable), maxOpenAICallIDLength-callIDDigestLength-1)] + "_" + hex.EncodeToString(sum[:])[:callIDDigestLength]
}

// invalidCallIDRune reports characters outside Anthropic's tool_use ID set.
func invalidCallIDRune(r rune) bool {
	return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' && r != '-'
}
