package session

import (
	"encoding/binary"
	"encoding/json/jsontext"
	"io"
	"strconv"
	"strings"

	"github.com/cespare/xxhash/v2"

	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// content_affinity.go identifies a conversation by its content when the client
// sends no session ID. Every turn gets a digest of its canonical IR form, so
// the same conversation has the same digests in every client protocol, and a
// request that continues an earlier one shares its leading digests.
//
// A digest covers what the turn says: text, tool calls, tool results, and
// media. It leaves out what clients change or drop between two turns of one
// conversation: cache breakpoints, item IDs, replay tokens, and earlier
// thinking.
//
// Digests are affinity hints. They choose a prompt cache key or a provider
// among those the caller may use anyway. Other callers can send equal content,
// so a digest never proves ownership; response access is decided by
// ValidateHTTPResponseOwner.

// contentTurnRoles are the single-letter labels of turns in a digest chain.
var contentTurnRoles = map[ir.Role]string{
	ir.RoleSystem:    "s",
	ir.RoleDeveloper: "s",
	ir.RoleUser:      "u",
	ir.RoleAssistant: "a",
	ir.RoleTool:      "t",
}

// ContentDigest returns a stable digest of a whole message sequence, or empty
// when no message has digestible content.
func ContentDigest(messages []ir.Message) string {
	turns := contentTurns(messages)
	if len(turns) == 0 {
		return ""
	}
	return HashContent(strings.Join(turns, "-"))
}

// ContentDigestChain returns "<role>:<digest>" components joined by hyphens,
// one per turn, with the leading instructions first. AnthropicPromptCache.Find
// shortens such a chain component by component to find the longest stored
// prefix. Instructions alone do not identify a conversation, so a request
// without digestible messages returns empty.
func ContentDigestChain(system []ir.Part, messages []ir.Message) string {
	turns := contentTurns(messages)
	if len(turns) == 0 {
		return ""
	}
	if instructions := contentTurns([]ir.Message{{Role: ir.RoleSystem, Parts: system}}); len(instructions) > 0 {
		turns = append(instructions, turns...)
	}
	return strings.Join(turns, "-")
}

// contentTurns returns one labelled digest per message with digestible content.
func contentTurns(messages []ir.Message) []string {
	turns := make([]string, 0, len(messages))
	for _, message := range messages {
		digest := xxhash.New()
		if writeContentParts(digest, message.Parts) == 0 {
			continue
		}
		role, ok := contentTurnRoles[message.Role]
		if !ok {
			role = "u"
		}
		turns = append(turns, role+":"+strconv.FormatUint(digest.Sum64(), 36))
	}
	return turns
}

// writeContentParts writes the canonical form of parts and returns how many
// contributed. Every field carries its length, so adjacent fields cannot run
// into each other.
func writeContentParts(w io.Writer, parts []ir.Part) int {
	written := 0
	for _, part := range parts {
		fields := contentPartFields(part)
		if fields == nil {
			continue
		}
		written++
		writeContentField(w, string(part.Kind))
		for _, field := range fields {
			writeContentField(w, field)
		}
		if part.Kind == ir.PartToolResult {
			writeContentParts(w, part.Result.Content)
		}
	}
	return written
}

// contentPartFields returns the fields of part that identify it, or nil for a
// part that does not count.
func contentPartFields(part ir.Part) []string {
	switch {
	case part.Kind == ir.PartText || part.Kind == ir.PartRefusal:
		if part.Text == "" {
			return nil
		}
		return []string{part.Text}
	case part.Kind == ir.PartToolCall && part.Call != nil:
		return []string{part.Call.CallID, part.Call.Tool.Namespace, part.Call.Tool.Name, canonicalContentJSON(part.Call.Arguments)}
	case part.Kind == ir.PartToolResult && part.Result != nil:
		return []string{part.Result.CallID, strconv.FormatBool(part.Result.IsError)}
	case part.Kind == ir.PartToolReference && part.ToolRef != nil:
		return []string{part.ToolRef.Name}
	case part.Kind == ir.PartMedia && part.Media != nil:
		return []string{string(part.Media.Type), part.Media.Source, part.Media.Data, string(part.Media.Bytes)}
	case part.Kind == ir.PartOpaque && part.Opaque != nil:
		return []string{part.Opaque.Type, canonicalContentJSON(string(part.Opaque.Raw))}
	}
	return nil
}

// canonicalContentJSON removes member order and spacing from JSON text. Other
// text, such as the input of a custom tool, is returned unchanged.
func canonicalContentJSON(text string) string {
	value := jsontext.Value(text)
	if value.Canonicalize() != nil {
		return text
	}
	return string(value)
}

// writeContentField writes one length-prefixed field. Hash writers never fail.
func writeContentField(w io.Writer, field string) {
	var size [8]byte
	binary.LittleEndian.PutUint64(size[:], uint64(len(field)))
	_, _ = w.Write(size[:])
	_, _ = io.WriteString(w, field)
}
