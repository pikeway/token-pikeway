package anthropic

import (
	"crypto/sha256"
	"encoding/hex"
	"unicode/utf16"
)

// pikeway_billing_unicode.go matches the existing attribution field's JavaScript string encoding.
// Sample UTF-16 code units first, then decode the joined sample so adjacent
// surrogate halves pair exactly as they do before JavaScript UTF-8 hashing.
// Only the prefix through code-unit offset twenty needs to be examined.

func pikewayBillingFingerprint(body []byte, version string) string {
	units := make([]uint16, 0, 22)
	for _, r := range ExtractFirstUserText(body) {
		units = utf16.AppendRune(units, r)
		if len(units) > 20 {
			break
		}
	}
	sample := make([]uint16, 0, 3)
	for _, offset := range [...]int{4, 7, 20} {
		unit := uint16('0')
		if offset < len(units) {
			unit = units[offset]
		}
		sample = append(sample, unit)
	}
	digest := sha256.Sum256([]byte(FingerprintSalt + string(utf16.Decode(sample)) + version))
	return hex.EncodeToString(digest[:])[:3]
}
