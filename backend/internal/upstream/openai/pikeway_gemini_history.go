package openai

import (
	"net/url"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// pikeway_gemini_history.go applies Google's documented imported-history compatibility
// to AI Studio Chat requests, preserving existing signatures and all other destinations.

func pikewayGeminiChatHistory(address string, body []byte) []byte {
	endpoint, err := url.Parse(address)
	if err != nil || endpoint.Scheme != "https" || endpoint.User != nil || !strings.EqualFold(endpoint.Hostname(), "generativelanguage.googleapis.com") || (endpoint.Port() != "" && endpoint.Port() != "443") || !strings.HasSuffix(endpoint.Path, "/openai/chat/completions") {
		return body
	}
	messages := gjson.GetBytes(body, "messages")
	if !messages.IsArray() {
		return body
	}
	result := body
	for i, message := range messages.Array() {
		if message.Get("role").String() != "assistant" {
			continue
		}
		for j, call := range message.Get("tool_calls").Array() {
			if call.Get("type").String() != "function" || call.Get("extra_content.google.thought_signature").Exists() {
				continue
			}
			path := "messages." + strconv.Itoa(i) + ".tool_calls." + strconv.Itoa(j) + ".extra_content.google.thought_signature"
			result, err = sjson.SetBytes(result, path, "skip_thought_signature_validator")
			if err != nil {
				return body
			}
		}
	}
	return result
}
