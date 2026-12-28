package pikeway

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// conversation_format.go turns a request body and a reply into what the
// conversation log stores.

const (
	conversationInlineData   = 4096 // longer base64 strings are replaced by a note
	conversationPreviewRunes = 200
)

// ConversationParts lists the blobs of one request body, by field.
type ConversationParts struct {
	Fields map[string]string `json:"fields,omitempty"` // system, tools, ...
	List   string            `json:"list,omitempty"`   // messages | input | contents
	Items  []string          `json:"items,omitempty"`
}

// StoredRequest is a request body split for storage: every turn of a conversation
// resends the whole history, so each message is kept once and referred to by hash.
type StoredRequest struct {
	Envelope string            // the body without its large fields
	Parts    ConversationParts // hashes of those fields
	Blobs    map[string]string // hash to JSON text
	Preview  string            // the last thing the user typed
	Key      string            // same for every turn of one conversation
}

var conversationListFields = []string{"messages", "input", "contents"}

// SplitConversationRequest splits a body for storage. A body that is not a JSON
// object is kept whole in Envelope.
func SplitConversationRequest(raw []byte) StoredRequest {
	out := StoredRequest{Blobs: map[string]string{}}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var body map[string]any
	if err := dec.Decode(&body); err != nil {
		out.Envelope = ConversationText(raw)
		return out
	}
	put := func(v any) string {
		text := ConversationJSON(cleanConversationValue(v))
		sum := sha256.Sum256([]byte(text))
		hash := base64.RawURLEncoding.EncodeToString(sum[:16])
		out.Blobs[hash] = text
		return hash
	}
	out.Parts.Fields = map[string]string{}
	for _, f := range []string{"system", "tools", "instructions", "systemInstruction"} {
		if v, ok := body[f]; ok && v != nil {
			out.Parts.Fields[f] = put(v)
			delete(body, f)
		}
	}
	for _, f := range conversationListFields {
		list, ok := body[f].([]any)
		if !ok {
			continue
		}
		out.Parts.List = f
		out.Parts.Items = make([]string, 0, len(list))
		for _, item := range list {
			out.Parts.Items = append(out.Parts.Items, put(item))
			if text := conversationUserText(item); text != "" {
				out.Preview = text
			}
		}
		if len(out.Parts.Items) > 0 {
			out.Key = out.Parts.Items[0]
		}
		delete(body, f)
		break
	}
	if s, ok := body["input"].(string); ok && out.Preview == "" {
		out.Preview = s
	}
	if r := []rune(out.Preview); len(r) > conversationPreviewRunes {
		out.Preview = string(r[:conversationPreviewRunes]) + "…"
	}
	out.Preview = ConversationText([]byte(out.Preview))
	out.Envelope = ConversationJSON(cleanConversationValue(body))
	return out
}

// cleanConversationValue drops cache_control (it moves between messages every
// turn, which would defeat the deduplication) and replaces inline file data.
func cleanConversationValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, item := range t {
			if k == "cache_control" {
				continue
			}
			if s, ok := item.(string); ok && len(s) > conversationInlineData &&
				(k == "data" || strings.HasPrefix(s, "data:")) && looksBase64(s) {
				sum := sha256.Sum256([]byte(s))
				out[k] = fmt.Sprintf("[file data not stored: %d base64 chars, sha256 %x]", len(s), sum)
				continue
			}
			out[k] = cleanConversationValue(item)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i := range t {
			out[i] = cleanConversationValue(t[i])
		}
		return out
	default:
		return v
	}
}

func looksBase64(s string) bool {
	if i := strings.Index(s, ";base64,"); strings.HasPrefix(s, "data:") && i >= 0 && i < 200 {
		return true
	}
	for _, c := range []byte(s[:512]) {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("+/=-_\r\n", c) >= 0) {
			return false
		}
	}
	return true
}

// conversationUserText is the text a person typed in this item, "" when it is
// a tool result, a client-injected reminder or another role.
func conversationUserText(item any) string {
	m, ok := item.(map[string]any)
	if !ok || m["role"] != "user" {
		return ""
	}
	usable := func(s string) string {
		s = strings.TrimSpace(s)
		if strings.HasPrefix(s, "<system-reminder>") {
			return ""
		}
		return s
	}
	content := m["content"]
	if content == nil {
		content = m["parts"] // Gemini
	}
	if s, ok := content.(string); ok {
		return usable(s)
	}
	blocks, _ := content.([]any)
	found := ""
	for _, b := range blocks {
		if bm, ok := b.(map[string]any); ok {
			if s, ok := bm["text"].(string); ok {
				if u := usable(s); u != "" {
					found = u
				}
			}
		}
	}
	return found
}

// ConversationJSON encodes v the way blobs are stored, "" on failure.
func ConversationJSON(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return ""
	}
	return ConversationText(bytes.TrimSpace(buf.Bytes()))
}

// ConversationText makes bytes storable as Postgres TEXT.
func ConversationText(b []byte) string {
	s := string(b)
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "�")
	}
	return strings.ReplaceAll(s, "\x00", "")
}

// ReadableConversationResponse folds an Anthropic event stream into the final
// message. Anything it does not fully understand is kept as received.
func ReadableConversationResponse(raw []byte) string {
	if !bytes.Contains(raw, []byte("data:")) || !bytes.Contains(raw, []byte(`"message_start"`)) {
		return ConversationText(raw)
	}
	var message map[string]any
	blocks := []map[string]any{}
	partial := map[int]*strings.Builder{}
	extra := []any{}
	add := func(b map[string]any, key string, v any) {
		s, _ := v.(string)
		old, _ := b[key].(string)
		b[key] = old + s
	}
	for _, line := range bytes.Split(raw, []byte("\n")) {
		data, ok := bytes.CutPrefix(bytes.TrimSpace(line), []byte("data:"))
		if !ok {
			continue
		}
		var ev struct {
			Type    string         `json:"type"`
			Index   int            `json:"index"`
			Message map[string]any `json:"message"`
			Block   map[string]any `json:"content_block"`
			Delta   map[string]any `json:"delta"`
			Usage   map[string]any `json:"usage"`
			Error   any            `json:"error"`
		}
		if json.Unmarshal(data, &ev) != nil {
			continue
		}
		switch ev.Type {
		case "message_start":
			message = ev.Message
		case "content_block_start":
			if ev.Index != len(blocks) || ev.Block == nil {
				return ConversationText(raw)
			}
			blocks = append(blocks, ev.Block)
		case "content_block_delta":
			if ev.Index < 0 || ev.Index >= len(blocks) {
				return ConversationText(raw)
			}
			b := blocks[ev.Index]
			switch ev.Delta["type"] {
			case "text_delta":
				add(b, "text", ev.Delta["text"])
			case "thinking_delta":
				add(b, "thinking", ev.Delta["thinking"])
			case "input_json_delta":
				if partial[ev.Index] == nil {
					partial[ev.Index] = &strings.Builder{}
				}
				s, _ := ev.Delta["partial_json"].(string)
				_, _ = partial[ev.Index].WriteString(s)
			case "signature_delta":
			default:
				list, _ := b["deltas"].([]any)
				b["deltas"] = append(list, ev.Delta)
			}
		case "message_delta":
			for k, v := range ev.Delta {
				if message != nil {
					message[k] = v
				}
			}
			if usage, ok := message["usage"].(map[string]any); ok {
				for k, v := range ev.Usage {
					usage[k] = v
				}
			}
		case "error":
			extra = append(extra, ev.Error)
		}
	}
	if message == nil {
		return ConversationText(raw)
	}
	content := make([]any, len(blocks))
	for i, b := range blocks {
		if p := partial[i]; p != nil {
			var input any
			if json.Unmarshal([]byte(p.String()), &input) == nil {
				b["input"] = input
			} else {
				b["input"] = p.String()
			}
		}
		content[i] = b
	}
	message["content"] = content
	if len(extra) > 0 {
		message["stream_errors"] = extra
	}
	return ConversationJSON(cleanConversationValue(message))
}
