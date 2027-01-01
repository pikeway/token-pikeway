package anthropic

import (
	"fmt"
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

// ExtractFirstUserText reads string content or the first non-reminder text block
// in the first user message, skipping leading currentDate and context
// system-reminder blocks so injected date reminders do not shift fingerprints.
// It stops at that message and returns an empty string when no text is available.
func ExtractFirstUserText(body []byte) string {
	return ClaudeCloakFirstUserMessageText(body)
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
