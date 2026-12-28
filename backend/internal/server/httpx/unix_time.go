package httpx

import (
	"time"

	"github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
)

// unix_time.go converts request timestamps that will be stored and later
// returned as JSON. PostgreSQL accepts years which time.Time cannot encode, so
// one such row would make every list response containing it fail.

const (
	// The limits keep half a day of distance from the years 0 and 9999, so the
	// year stays encodable in every time zone.
	minJSONUnixSeconds int64 = -62167219200 + 14*3600 // 0000-01-01T14:00:00Z
	maxJSONUnixSeconds int64 = 253402300799 - 14*3600 // 9999-12-31T09:59:59Z
)

// ErrUnixTimeOutOfRange rejects timestamps whose year JSON cannot represent.
var ErrUnixTimeOutOfRange = apperror.BadRequest("TIMESTAMP_OUT_OF_RANGE", "timestamp must be Unix seconds within the years 0 to 9999")

// UnixTime converts whole Unix seconds from a request, rejecting instants that
// could be stored but not encoded in a later JSON response.
func UnixTime(seconds int64) (time.Time, error) {
	if seconds < minJSONUnixSeconds || seconds > maxJSONUnixSeconds {
		return time.Time{}, ErrUnixTimeOutOfRange
	}
	return time.Unix(seconds, 0), nil
}
