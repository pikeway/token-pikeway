package anthropic

import (
	"fmt"

	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol/wirejson"
)

// billing_block.go builds existing billing attribution fields from the CLI
// version and first user text. String encoding follows JavaScript UTF-16
// sampling and UTF-8 hashing; original user content remains unchanged.

// FingerprintSalt is the existing attribution checksum domain.
const FingerprintSalt = "59cf53e54c78"

// ComputeClaudeCodeFingerprint samples UTF-16 offsets four, seven and twenty,
// substitutes ASCII zero for missing units, and hashes the joined sample.
func ComputeClaudeCodeFingerprint(body []byte, version string) string {
	return pikewayBillingFingerprint(body, version) // Pikeway: match JavaScript Unicode encoding.
}

// ExtractFirstUserText reads string content or the first text block in the
// first user message. It stops at that message even when no text is available
// and then returns an empty string.
func ExtractFirstUserText(body []byte) string {
	messages := wirejson.ParseView(body).Get("messages")
	if !messages.IsArray() {
		return ""
	}
	first := ""
	messages.ForEach(func(_, msg gjson.Result) bool {
		if msg.Get("role").String() != "user" {
			return true
		}
		content := msg.Get("content")
		if content.Type == gjson.String {
			first = content.String()
			return false
		}
		if content.IsArray() {
			content.ForEach(func(_, block gjson.Result) bool {
				if block.Get("type").String() == "text" {
					first = block.Get("text").String()
					return false
				}
				return true
			})
			return false
		}
		return false
	})
	return first
}

// BuildBillingAttributionText builds a CLI system billing marker using the
// supplied version and message-derived suffix. An empty version returns an
// error; callers place cache control on a subsequent prompt block.
func BuildBillingAttributionText(body []byte, cliVersion string) (string, error) {
	if cliVersion == "" {
		return "", fmt.Errorf("cliVersion required")
	}
	fp := ComputeClaudeCodeFingerprint(body, cliVersion)
	return fmt.Sprintf(
		"x-anthropic-billing-header: cc_version=%s.%s; cc_entrypoint=cli;",
		cliVersion, fp,
	), nil
}
