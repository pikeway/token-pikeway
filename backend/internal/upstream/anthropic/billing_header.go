package anthropic

import (
	"bytes"
	"regexp"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/gateway/clientmeta"
	"github.com/TokenFlux/TokenRouter/internal/protocol/wirejson"
)

// billing_header.go synchronizes Claude billing version and entrypoint markers.
// A Claude billing marker can outlive the User-Agent that originally supplied
// its version. OAuth mimic chooses the runtime CLI header, while ordinary
// fingerprint forwarding uses the provider's selected User-Agent, so request
// construction resolves that choice before synchronizing system text. OAuth
// requests also normalize third-party claude-*-3p entrypoints to cli.
//
// Version replacement recomputes an existing three-hexadecimal-digit suffix
// from the user message. Plain version markers remain plain, unrelated system
// text and prompts stay at their existing JSON paths, and each successful field
// update becomes the input for subsequent updates. Callers run synchronization
// before building the final request body and beta-dependent sanitization.

// Billing version patterns distinguish plain three-part markers from markers
// that also carry an existing hexadecimal fingerprint suffix.
var (
	// CcVersionInBillingRe matches the three-part version in cc_version.
	CcVersionInBillingRe = regexp.MustCompile(`cc_version=\d+\.\d+\.\d+`)

	CcVersionWithFingerprintInBillingRe = regexp.MustCompile(`cc_version=\d+\.\d+\.\d+\.[0-9a-fA-F]{3}\b`)
	ccThirdPartyEntrypointInBillingRe   = regexp.MustCompile(`(?i)\bcc_entrypoint=claude-(?:[a-z0-9]+-)+3p([;\s]|$)`)
)

// EffectiveBillingUserAgent returns the UA used to synchronize system billing
// text. OAuth mimic selects runtime defaults even with no fingerprint; other
// requests use fingerprint.UserAgent or return empty when none is supplied.
// @project-doc docs/interfaces/anthropic_upstream.md#claude_billing_fingerprint
func EffectiveBillingUserAgent(tokenType string, mimicClaudeCode bool, fingerprint *Fingerprint) string {
	if tokenType == "oauth" && mimicClaudeCode {
		return pikewayDefaultHeaders()["User-Agent"] // Pikeway: read runtime version without shared-map mutation.
	}
	if fingerprint == nil {
		return ""
	}
	return fingerprint.UserAgent
}

// SyncBillingHeaderVersion rewrites recognized billing markers in a system
// array to match a leading Claude CLI User-Agent. An unrecognized UA or
// nonarray system leaves body unchanged, and ordinary system text stays at its
// existing path.
//
// An existing fingerprint suffix is recomputed with the selected version and
// user message before the plain version replacement runs. Plain markers retain
// their plain shape. Updates apply independently to each recognized item, with
// failed JSON writes leaving that item's text unchanged and successful writes
// carried into the returned body. Third-party entrypoints are only rewritten by
// OAuth-specific callers of rewriteBillingHeaderBlocks.
func SyncBillingHeaderVersion(body []byte, userAgent string) []byte {
	return rewriteBillingHeaderBlocks(body, clientmeta.ExtractClaudeCLIVersion(userAgent), false)
}

// syncOAuthBillingHeader aligns OAuth or fingerprint billing versions and, for
// OAuth token requests, normalizes third-party claude-*-3p entrypoints to cli.
// When fingerprint headers are disabled and the client sent a marked UA, only a
// fallback UA supplies a replacement version; an admissible version keeps the
// billing marker's original cc_version value.
func syncOAuthBillingHeader(body []byte, tokenType string, mimicClaudeCode bool, fingerprint *Fingerprint, clientUA string) []byte {
	billingUA := EffectiveBillingUserAgent(tokenType, mimicClaudeCode, fingerprint)
	if billingUA == "" && tokenType == "oauth" && hasClaudeCLIThirdPartyMarker(clientUA) {
		fallbackUA := pikewayDefaultHeaders()["User-Agent"]
		if sanitized, usedFallback := sanitizeClaudeOAuthUserAgentWithFallback(clientUA, fallbackUA); usedFallback {
			billingUA = sanitized
		}
	}
	return rewriteBillingHeaderBlocks(body, clientmeta.ExtractClaudeCLIVersion(billingUA), tokenType == "oauth")
}

// rewriteBillingHeaderBlocks applies version and optional third-party entrypoint
// rewrites to x-anthropic-billing-header system text blocks only. Non-billing
// system text such as user prompts is never edited.
func rewriteBillingHeaderBlocks(body []byte, version string, sanitizeThirdPartyEntrypoint bool) []byte {
	if len(body) == 0 || (version == "" && !sanitizeThirdPartyEntrypoint) {
		return body
	}

	if version == "" && !sanitizeThirdPartyEntrypoint || !bytes.Contains(body, []byte(`"system"`)) {
		return body
	}
	systemResult := parseAnthropicBodyView(body).Get("system")
	if !systemResult.IsArray() {
		return body
	}

	replacement := ""
	if version != "" {
		replacement = "cc_version=" + version
	}
	fingerprintedReplacement := ""
	var edits []wirejson.SpanEdit
	systemResult.ForEach(func(_, item gjson.Result) bool {
		text := item.Get("text")
		if !text.Exists() || text.Type != gjson.String {
			return true
		}
		rawText := text.String()
		if strings.HasPrefix(rawText, "x-anthropic-billing-header") {
			newText := rawText
			if version != "" {
				if fingerprintedReplacement == "" {
					fingerprintedReplacement = replacement + "." + ComputeClaudeCodeFingerprint(body, version)
				}
				newText = CcVersionWithFingerprintInBillingRe.ReplaceAllString(newText, fingerprintedReplacement)
				newText = CcVersionInBillingRe.ReplaceAllString(newText, replacement)
			}
			if sanitizeThirdPartyEntrypoint {
				newText = ccThirdPartyEntrypointInBillingRe.ReplaceAllString(newText, "cc_entrypoint=cli$1")
			}
			if newText != rawText {
				if edit, ok := wirejson.NewSpanEdit(text, wirejson.EncodeJSONStringRaw(newText)); ok {
					edits = append(edits, edit)
				}
			}
		}
		return true
	})
	if len(edits) == 0 {
		return body
	}
	if updated, ok := wirejson.ApplySpanEdits(body, edits); ok {
		return updated
	}
	return body
}
