package clientmeta

import (
	"regexp"
	"strings"

	"github.com/tidwall/gjson"
)

// pikeway_antigravity.go is a Pikeway addition: it recognizes requests of the
// official Antigravity clients.
//
// The rules come from real traffic: in Enterprise Gateway mode, of agy 1.6.4
// (print, TUI, ACP, auto mode; also with a Gemini API key), the desktop app
// 2.43.1 and the IDE extension 1.14.0. Everything checked here can be forged by
// copying a whole request; it keeps other clients out, it is not authentication.

var (
	// antigravity/cli/1.6.4 (aidev_client; os_type=...; auth_method=gateway), or
	// without the surface: antigravity/2.15.0 (aidev_client; auth_method=gateway)
	antigravityClientUA = regexp.MustCompile(`^antigravity/(?:([a-z][a-z_-]*)/)?\d+\.\d+\.\d+\S* \(aidev_client[;)]`)
	// The client with a Gemini API key and GOOGLE_GEMINI_BASE_URL sends the Go
	// SDK's User-Agent and no labels. Only builds inside Google have "cl/<n>";
	// the public SDK's ends after the Go version.
	antigravityAPIKeyUA        = regexp.MustCompile(`^google-genai-sdk/\S+ gl-go/go\S+ cl/\d+ `)
	antigravityUUID            = regexp.MustCompile(`^[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)
	antigravityRequestSequence = regexp.MustCompile(`^-\d+$`)
	antigravityConversationID  = regexp.MustCompile(`Conversation ID: ([0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})`)
)

// AntigravityUserAgentOK reports whether ua has the official client's shape.
func AntigravityUserAgentOK(ua string) bool {
	return antigravityClientUA.MatchString(ua) || antigravityAPIKeyUA.MatchString(ua)
}

// AntigravityClientMismatch says why a Gemini generateContent request does not
// look like the official Antigravity client; "" means it does.
func AntigravityClientMismatch(ua string, body []byte) string {
	if !AntigravityUserAgentOK(ua) {
		return "user_agent"
	}
	if antigravityAPIKeyUA.MatchString(ua) {
		return "" // nothing in the body is common to all its requests
	}
	labels := gjson.GetBytes(body, "labels")
	client := labels.Get("client").String()
	if !strings.HasPrefix(client, "antigravity") {
		return "labels.client"
	}
	// The CLI and the desktop app (also behind the IDE extension) name
	// themselves in both places.
	if surface := antigravityClientUA.FindStringSubmatch(ua)[1]; (surface == "cli" || surface == "hub") && client != "antigravity-"+surface {
		return "labels.client"
	}

	cascade, trajectory := labels.Get("cascade_id").String(), labels.Get("trajectory_id").String()
	requestID := labels.Get("request_id").String()
	if cascade == "" && trajectory == "" && requestID == "" {
		// The client also calls the model outside any conversation: titles, the
		// web search tool, commit messages, and plugins with a prompt, history
		// and tools of their own. Nothing about their shape is common.
		return ""
	}
	if !antigravityUUID.MatchString(cascade) {
		return "labels.cascade_id"
	}
	if !antigravityUUID.MatchString(trajectory) {
		return "labels.trajectory_id"
	}
	if rest, ok := strings.CutPrefix(requestID, trajectory); !ok || !antigravityRequestSequence.MatchString(rest) {
		return "labels.request_id"
	}

	// Agents and subagents are told their conversation id, so it must be this
	// one. Helpers with ids of their own are not (auto mode's command check).
	var system strings.Builder
	gjson.GetBytes(body, "systemInstruction.parts").ForEach(func(_, part gjson.Result) bool {
		_, _ = system.WriteString(part.Get("text").String())
		_ = system.WriteByte('\n')
		return true
	})
	told := antigravityConversationID.FindAllStringSubmatch(system.String(), -1)
	for _, m := range told {
		if m[1] == cascade {
			return ""
		}
	}
	if len(told) > 0 {
		return "system.conversation_id"
	}
	return ""
}

// AntigravityToldConversation is the conversation id the client's system prompt
// states, "" when it states none.
func AntigravityToldConversation(request gjson.Result) (id string) {
	request.Get("systemInstruction.parts").ForEach(func(_, part gjson.Result) bool {
		if m := antigravityConversationID.FindStringSubmatch(part.Get("text").String()); m != nil {
			id = m[1]
		}
		return id == ""
	})
	return id
}
