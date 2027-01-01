package anthropic

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/TokenFlux/TokenRouter/internal/gateway/clientmeta"
)

// pikeway_cloak_billing.go provides post-override cc_version alignment with the final User-Agent and text-level billing fingerprint reference.
// Version alignment rewrites existing billing attribution tags in array or string system blocks without touching
// user messages, and fills alignment gaps left by fingerprint-disabled, non-OAuth override, or nonstandard suffix shapes.

// AlignClaudeBillingVersionWithUA aligns cc_version in billing attribution text with the Claude CLI version in ua.
// A leading claude-cli/X.Y.Z User-Agent supplies the target version; unrecognized or empty User-Agent values return
// body unchanged. Fingerprinted markers (X.Y.Z followed by a hex suffix) become version plus the local message-derived
// fingerprint; plain three-part markers stay plain with the target version. Both array system text blocks and string-form
// billing system text are supported, non-billing system text and messages are never modified, and repeated calls are idempotent.
func AlignClaudeBillingVersionWithUA(body []byte, ua string) []byte {
	if len(body) == 0 || !gjson.ValidBytes(body) {
		return body
	}
	version := clientmeta.ExtractClaudeCLIVersion(strings.TrimSpace(ua))
	if version == "" {
		return body
	}
	fingerprint := ComputeClaudeCodeFingerprint(body, version)
	updated := body
	system := gjson.GetBytes(body, "system")
	switch {
	case system.IsArray():
		idx := 0
		system.ForEach(func(_, item gjson.Result) bool {
			text := item.Get("text")
			if text.Type == gjson.String {
				raw := text.String()
				if strings.HasPrefix(raw, claudeCloakBillingMarkerPrefix) {
					next := claudeCloakAlignBillingTextVersion(raw, version, fingerprint)
					if next != raw {
						if b, err := sjson.SetBytes(updated, "system."+strconv.Itoa(idx)+".text", next); err == nil {
							updated = b
						}
					}
				}
			}
			idx++
			return true
		})
	case system.Type == gjson.String:
		raw := system.String()
		if strings.HasPrefix(raw, claudeCloakBillingMarkerPrefix) {
			next := claudeCloakAlignBillingTextVersion(raw, version, fingerprint)
			if next != raw {
				if b, err := sjson.SetBytes(updated, "system", next); err == nil {
					updated = b
				}
			}
		}
	}
	return updated
}

// ComputeClaudeBillingTextFingerprint computes the Claude Code 3-hex build fingerprint directly from message text.
// It encodes messageText into UTF-16 code units, samples offsets 4, 7, and 20 (substituting '0' when missing), decodes
// the sample to a string (pairing adjacent surrogates and replacing isolated ones with U+FFFD like JavaScript), and
// hashes FingerprintSalt + sample + version with SHA-256, returning the first three hex digits.
func ComputeClaudeBillingTextFingerprint(messageText, version string) string {
	units := utf16.Encode([]rune(messageText))
	var sample [3]uint16
	for i, offset := range [...]int{4, 7, 20} {
		sample[i] = '0'
		if offset < len(units) {
			sample[i] = units[offset]
		}
	}
	digest := sha256.Sum256([]byte(FingerprintSalt + string(utf16.Decode(sample[:])) + version))
	return hex.EncodeToString(digest[:])[:3]
}

func claudeCloakAlignBillingTextVersion(text, version, fingerprint string) string {
	const key = "cc_version="
	var b strings.Builder
	b.Grow(len(text))
	written := 0
	for searchFrom := len(claudeCloakBillingMarkerPrefix); searchFrom < len(text); {
		rel := strings.Index(text[searchFrom:], key)
		if rel < 0 {
			break
		}
		start := searchFrom + rel
		if !claudeCloakIsBillingKeyBoundary(text[start-1]) {
			searchFrom = start + len(key)
			continue
		}
		valStart := start + len(key)
		valEnd := valStart
		for valEnd < len(text) && !claudeCloakIsBillingTokenDelimiter(text[valEnd]) {
			valEnd++
		}
		newVal, ok := claudeCloakAlignedCCVersionValue(text[valStart:valEnd], version, fingerprint)
		if ok && newVal != text[valStart:valEnd] {
			_, _ = b.WriteString(text[written:valStart])
			_, _ = b.WriteString(newVal)
			written = valEnd
		}
		searchFrom = valEnd
	}
	if written == 0 {
		return text
	}
	_, _ = b.WriteString(text[written:])
	return b.String()
}

func claudeCloakAlignedCCVersionValue(rawVal, version, fingerprint string) (string, bool) {
	parts := strings.Split(rawVal, ".")
	if len(parts) != 3 && len(parts) != 4 {
		return "", false
	}
	for i := range 3 {
		if !claudeCloakIsASCIIDigits(parts[i]) {
			return "", false
		}
	}
	if len(parts) == 3 {
		return version, true
	}
	if parts[3] == "" || !claudeCloakIsHexString(parts[3]) {
		return "", false
	}
	return version + "." + fingerprint, true
}

func claudeCloakIsBillingKeyBoundary(c byte) bool {
	switch c {
	case ':', ';', ' ', '\t', '\n', '\r':
		return true
	}
	return false
}

func claudeCloakIsASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range []byte(s) {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func claudeCloakIsHexString(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range []byte(s) {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}
