package zhipu

import (
	"regexp"
	"time"
)

// errors.go reads quota details that Zhipu states only in the text of its error
// messages.

// maxStatedReset covers a monthly quota window with some margin.
const maxStatedReset = 35 * 24 * time.Hour

// statedReset matches the reset time in a Coding Plan quota message, which is
// Beijing time without an offset.
var statedReset = regexp.MustCompile(`将在\s*(\d{4}-\d{2}-\d{2})\s+(\d{2}:\d{2}:\d{2})\s*重置`)

// beijing is fixed so that parsing does not depend on installed zone data.
var beijing = time.FixedZone("UTC+8", 8*60*60)

// StatedQuotaReset returns the reset time named in a quota-exhausted message.
// Messages without a time, and times that are past or implausibly far ahead,
// return nil.
func StatedQuotaReset(message string, now time.Time) *time.Time {
	match := statedReset.FindStringSubmatch(message)
	if match == nil {
		return nil
	}
	reset, err := time.ParseInLocation(time.DateTime, match[1]+" "+match[2], beijing)
	if err != nil || !reset.After(now) || reset.Sub(now) > maxStatedReset {
		return nil
	}
	return &reset
}
