package pikeway

import (
	"strings"
	"testing"
)

// risk_exceptions_test.go checks whole-list validation and exact int64 identities.

func TestParseRiskExceptionUsers(t *testing.T) {
	for _, raw := range []string{"", " , \n\t", "12, 007\n12\t9223372036854775807"} {
		ids, err := ParseRiskExceptionUsers(raw)
		if err != nil {
			t.Fatalf("valid list rejected: %v", err)
		}
		if strings.Contains(raw, "007") {
			if len(ids) != 3 {
				t.Fatalf("deduplicated IDs = %v", ids)
			}
			if _, ok := ids[7]; !ok {
				t.Fatal("leading zero changed the decimal ID")
			}
		}
	}
	for _, raw := range []string{"0", "-1", "+1", "1.5", "1e3", "12x", "1;2", "1 9223372036854775808", "1 １２", strings.Repeat("1", MaxRiskExceptionBytes+1)} {
		ids, err := ParseRiskExceptionUsers(raw)
		if err == nil || ids != nil {
			t.Fatalf("invalid privilege list accepted: %q", raw[:min(len(raw), 40)])
		}
	}
}
