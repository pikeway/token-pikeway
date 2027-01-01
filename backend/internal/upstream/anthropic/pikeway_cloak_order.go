package anthropic

import (
	"bytes"
	"cmp"
	"slices"
	"strings"

	"github.com/tidwall/gjson"
)

const (
	pikewayClaudeCloakRankOther    = 100
	pikewayClaudeCloakRankTail     = 200
	pikewayClaudeCloakSDKCLIEPName = "sdk-cli"
)

// pikeway_cloak_order.go reorders and inserts top-level Claude Messages JSON
// members with byte-verbatim keys and values. It ports CLIProxyAPI commits
// 18107b36f7 (claude_payload_order.go) and 4264d35a81 (sdk-cli empty tools).
// Untouched values, key escape spellings, numeric literals, and HTML characters
// are never round-tripped through decoded maps.

type pikewayClaudeCloakTopMember struct {
	name   string
	keyRaw string
	valRaw string
	rank   int
}

// OrderClaudeCloakTopLevelKeys reorders top-level keys on a serialized Anthropic
// Messages body into native Claude Code order:
// model, messages, system, tools, metadata, max_tokens, thinking,
// context_management, output_config, [unknown keys in original relative order],
// diagnostics, stream.
// It is identical for stream and non-stream bodies; CPA applies it on both
// Execute and ExecuteStream when the request is cloaked. Passthrough callers
// should instead use MoveClaudeCloakTopLevelKeyBefore for synthesized
// diagnostics. Already-ordered, non-object, malformed, empty-key, or
// duplicate-key objects are returned unchanged as the input slice.
func OrderClaudeCloakTopLevelKeys(body []byte) []byte {
	if len(body) == 0 {
		return body
	}
	members, reorderSafe, valid := pikewayClaudeCloakParseTopMembers(body)
	if !valid || !reorderSafe || len(members) <= 1 {
		return body
	}
	alreadyOrdered := true
	prevRank := 0
	for i := range members {
		rank := pikewayClaudeCloakTopKeyRank(members[i].name)
		members[i].rank = rank
		if rank < prevRank {
			alreadyOrdered = false
		}
		prevRank = rank
	}
	if alreadyOrdered {
		return body
	}
	slices.SortStableFunc(members, func(a, b pikewayClaudeCloakTopMember) int {
		return cmp.Compare(a.rank, b.rank)
	})
	return pikewayClaudeCloakSpliceMembers(members)
}

// MoveClaudeCloakTopLevelKeyBefore moves top-level member key immediately before
// beforeKey when key currently appears after beforeKey on a valid JSON object
// without empty or duplicate top-level keys. All other member positions and raw
// key/value bytes are preserved verbatim. If either key is absent, key already
// precedes beforeKey, or the payload is unsafe or malformed, body is returned
// unchanged as the input slice.
func MoveClaudeCloakTopLevelKeyBefore(body []byte, key, beforeKey string) []byte {
	if len(body) == 0 || key == "" || beforeKey == "" || key == beforeKey {
		return body
	}
	members, reorderSafe, valid := pikewayClaudeCloakParseTopMembers(body)
	if !valid || !reorderSafe || len(members) <= 1 {
		return body
	}
	keyIdx := -1
	beforeIdx := -1
	for i, m := range members {
		if m.name == key {
			keyIdx = i
		}
		if m.name == beforeKey {
			beforeIdx = i
		}
	}
	if keyIdx < 0 || beforeIdx < 0 || keyIdx <= beforeIdx {
		return body
	}
	moved := make([]pikewayClaudeCloakTopMember, 0, len(members))
	moved = append(moved, members[:beforeIdx]...)
	moved = append(moved, members[keyIdx])
	moved = append(moved, members[beforeIdx:keyIdx]...)
	moved = append(moved, members[keyIdx+1:]...)
	return pikewayClaudeCloakSpliceMembers(moved)
}

// EnsureClaudeCloakSDKCLIEmptyTools emits `"tools":[]` on a cloaked sdk-cli
// Messages body when the caller omitted `tools`, positioned immediately after
// `system` and before `metadata` to match native Claude Code.
// entrypoint is the effective cloak entrypoint (configured cloak entrypoint,
// defaulting to "cli"), matched case-insensitively against "sdk-cli"; it is not
// derived from the caller User-Agent. Callers must only invoke this on cloaked
// Messages bodies: count_tokens and confirmed native passthrough never call it.
// Explicit `tools` (including [] or null) are preserved. All other member raw
// bytes are preserved verbatim; malformed or non-object bodies are returned
// unchanged.
func EnsureClaudeCloakSDKCLIEmptyTools(body []byte, entrypoint string) []byte {
	if !strings.EqualFold(strings.TrimSpace(entrypoint), pikewayClaudeCloakSDKCLIEPName) || len(body) == 0 {
		return body
	}
	if gjson.GetBytes(body, "tools").Exists() {
		return body
	}
	members, reorderSafe, valid := pikewayClaudeCloakParseTopMembers(body)
	if !valid {
		return body
	}

	systemIdx := -1
	metadataIdx := -1
	for i, m := range members {
		switch m.name {
		case "system":
			if systemIdx < 0 {
				systemIdx = i
			}
		case "metadata":
			if metadataIdx < 0 {
				metadataIdx = i
			}
		}
	}

	// Fast path mirrors source doc.SetRawBytes: append tools at the object end
	// without touching any existing bytes, even when duplicate or empty keys
	// prevent reordering (so duplicate metadata remains rejected upstream).
	if !reorderSafe || systemIdx < 0 || (systemIdx == len(members)-1 && metadataIdx < 0) {
		return pikewayClaudeCloakAppendRawMember(body, `"tools"`, "[]")
	}

	out := make([]pikewayClaudeCloakTopMember, 0, len(members)+1)
	metadataBeforeSystem := metadataIdx >= 0 && metadataIdx < systemIdx
	for i := 0; i <= systemIdx; i++ {
		if metadataBeforeSystem && i == metadataIdx {
			continue
		}
		out = append(out, members[i])
	}
	out = append(out, pikewayClaudeCloakTopMember{keyRaw: `"tools"`, valRaw: "[]"})
	if metadataBeforeSystem {
		out = append(out, members[metadataIdx])
	}
	out = append(out, members[systemIdx+1:]...)
	return pikewayClaudeCloakSpliceMembers(out)
}

// pikewayClaudeCloakParseTopMembers extracts verbatim key and value spans from a
// JSON object. valid is true only for a syntactically valid JSON object with
// non-empty raw member spans; reorderSafe additionally requires no empty or
// duplicate decoded member names.
func pikewayClaudeCloakParseTopMembers(body []byte) (members []pikewayClaudeCloakTopMember, reorderSafe, valid bool) {
	if !gjson.ValidBytes(body) {
		return nil, false, false
	}
	root := gjson.ParseBytes(body)
	if !root.IsObject() {
		return nil, false, false
	}
	members = make([]pikewayClaudeCloakTopMember, 0, 12)
	seen := make(map[string]struct{}, 12)
	reorderSafe = true
	root.ForEach(func(key, val gjson.Result) bool {
		k := key.String()
		if k == "" || key.Raw == "" || val.Raw == "" {
			reorderSafe = false
		}
		if _, dup := seen[k]; dup {
			reorderSafe = false
		}
		seen[k] = struct{}{}
		members = append(members, pikewayClaudeCloakTopMember{name: k, keyRaw: key.Raw, valRaw: val.Raw})
		return true
	})
	return members, reorderSafe, true
}

func pikewayClaudeCloakTopKeyRank(name string) int {
	switch name {
	case "model":
		return 1
	case "messages":
		return 2
	case "system":
		return 3
	case "tools":
		return 4
	case "metadata":
		return 5
	case "max_tokens":
		return 6
	case "thinking":
		return 7
	case "context_management":
		return 8
	case "output_config":
		return 9
	case "diagnostics":
		return pikewayClaudeCloakRankTail
	case "stream":
		return pikewayClaudeCloakRankTail + 1
	default:
		return pikewayClaudeCloakRankOther
	}
}

func pikewayClaudeCloakSpliceMembers(members []pikewayClaudeCloakTopMember) []byte {
	size := 2
	for _, m := range members {
		size += len(m.keyRaw) + 1 + len(m.valRaw) + 1
	}
	out := make([]byte, 0, size)
	out = append(out, '{')
	for i, m := range members {
		if i > 0 {
			out = append(out, ',')
		}
		out = append(out, m.keyRaw...)
		out = append(out, ':')
		out = append(out, m.valRaw...)
	}
	out = append(out, '}')
	return out
}

func pikewayClaudeCloakAppendRawMember(body []byte, keyRaw, valRaw string) []byte {
	end := bytes.LastIndexByte(body, '}')
	if end < 0 {
		return body
	}
	memberLen := len(keyRaw) + 1 + len(valRaw)
	out := make([]byte, 0, len(body)+memberLen+1)
	out = append(out, body[:end]...)
	trimmed := bytes.TrimSpace(out)
	if len(trimmed) > 1 {
		out = append(out, ',')
	}
	out = append(out, keyRaw...)
	out = append(out, ':')
	out = append(out, valRaw...)
	out = append(out, body[end:]...)
	return out
}
