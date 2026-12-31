package upstream

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// stated_reset.go reads the waiting time that some upstreams state only in the
// text of a limit message, such as "Resets in 2h 41m".

// statedDurationPart matches one leading number and time unit.
var statedDurationPart = regexp.MustCompile(`(?i)^([0-9]+(?:\.[0-9]+)?)\s*(s|sec|secs|second|seconds|m|min|mins|minute|minutes|h|hr|hrs|hour|hours|d|day|days|w|week|weeks)\b`)

// StatedResetAfter sums the duration parts that follow the first marker, for
// example "resets in". The marker ignores case and accepts any spacing between
// its words. A missing marker, an unreadable first part, a zero part, or an
// overflow returns zero; text after the last readable part is ignored. Days
// have twenty-four hours.
func StatedResetAfter(message, marker string) time.Duration {
	words := strings.Fields(marker)
	for i := range words {
		words[i] = regexp.QuoteMeta(words[i])
	}
	start := regexp.MustCompile(`(?i)\b` + strings.Join(words, `\s+`) + `\s+`).FindStringIndex(message)
	if start == nil {
		return 0
	}
	rest := message[start[1]:]
	var total time.Duration
	for {
		rest = strings.TrimSpace(rest)
		match := statedDurationPart.FindStringSubmatch(rest)
		if match == nil {
			return total
		}
		value, err := strconv.ParseFloat(match[1], 64)
		unit := statedDurationUnit(match[2])
		const longest = time.Duration(1<<63 - 1)
		if err != nil || value >= float64(longest)/float64(unit) {
			return 0
		}
		part := time.Duration(value * float64(unit))
		if part <= 0 || total > longest-part {
			return 0
		}
		total += part
		rest = rest[len(match[0]):]
	}
}

// statedDurationUnit returns the length of a unit accepted by
// statedDurationPart, whose first letter identifies it.
func statedDurationUnit(unit string) time.Duration {
	switch strings.ToLower(unit)[0] {
	case 's':
		return time.Second
	case 'm':
		return time.Minute
	case 'h':
		return time.Hour
	case 'd':
		return 24 * time.Hour
	default:
		return 7 * 24 * time.Hour
	}
}
