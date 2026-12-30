package pikeway

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// risk_exceptions.go validates administrator-owned local risk policy exceptions.
// IDs refer to authenticated actors, never billing owners or upstream accounts.

const MaxRiskExceptionBytes = 16384

func ParseRiskExceptionUsers(raw string) (map[int64]struct{}, error) {
	if len(raw) > MaxRiskExceptionBytes {
		return nil, fmt.Errorf("user exception list must not exceed %d bytes", MaxRiskExceptionBytes)
	}
	ids := make(map[int64]struct{})
	for _, field := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || unicode.IsSpace(r) }) {
		for _, digit := range field {
			if digit < '0' || digit > '9' {
				return nil, fmt.Errorf("user exceptions require positive decimal user IDs separated by commas or whitespace")
			}
		}
		id, err := strconv.ParseInt(field, 10, 64)
		if err != nil || id <= 0 {
			return nil, fmt.Errorf("user exceptions require positive decimal user IDs separated by commas or whitespace")
		}
		ids[id] = struct{}{}
	}
	return ids, nil
}
