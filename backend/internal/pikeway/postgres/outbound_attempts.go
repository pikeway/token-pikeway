package postgres

import "encoding/json"

// outbound_attempts.go preserves SQL NULL for conversations predating capture.

func nullableOutboundAttempts(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	return string(raw)
}
