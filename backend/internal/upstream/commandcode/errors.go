package commandcode

import (
	"regexp"
	"strings"
	"time"

	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/upstream"
)

const (
	// Recognized limits.
	LimitNone    LimitKind = ""
	LimitWindow  LimitKind = "command_code_usage_limit" // a rolling usage window is full
	LimitSpend   LimitKind = "command_code_spend_limit" // the organization's spending limit
	LimitCredits LimitKind = "command_code_credits"     // no credits are left

	// Stated resets beyond these bounds are ignored. The longest window is one week
	// and spending limits last at most a month.
	maxWindowReset = 8 * 24 * time.Hour
	maxSpendReset  = 32 * 24 * time.Hour
)

// modelSpendLimit matches a spending limit for one model, for example "the
// $10.00/mo spending limit your organization set for GLM-5". The limit of a
// whole member says "for you" or names no target.
var modelSpendLimit = regexp.MustCompile(`(?i)spending limit your organization set for\s+([^.\s][^.]*)`)

// errors.go recognizes the usage errors of the Command Code API. The official
// error page lists only message texts, without statuses or a body format, so
// classification reads the error message and code. An ordinary request-rate
// message stays unrecognized.

// LimitKind names one recognized Command Code limit.
type LimitKind string

// Limit is one recognized limit error.
type Limit struct {
	Kind       LimitKind
	OneModel   bool          // a spending limit of the requested model only
	ResetAfter time.Duration // stated waiting time; zero when unknown
}

// ClassifyLimit reads a limit from an error response.
func ClassifyLimit(body []byte) Limit {
	message, code := string(body), ""
	if gjson.ValidBytes(body) {
		message, code = upstream.ExtractErrorMessage(body), upstream.ExtractErrorCode(body)
	}
	text := strings.ToLower(message + "\n" + code)
	limit := Limit{ResetAfter: upstream.StatedResetAfter(message, "resets in")}
	longest := maxWindowReset
	switch {
	case strings.Contains(text, "spending limit"):
		limit.Kind, longest = LimitSpend, maxSpendReset
		if target := modelSpendLimit.FindStringSubmatch(message); target != nil {
			limit.OneModel = !strings.HasPrefix(strings.ToLower(strings.TrimSpace(target[1])), "you")
		}
	case strings.Contains(text, "usage limit"):
		limit.Kind = LimitWindow
	case upstream.ResponseIndicatesInsufficientBalance([]byte(text)),
		strings.Contains(text, "insufficient credit"),
		strings.Contains(text, "out of credits"),
		strings.Contains(text, "usage_exceeded"),
		strings.Contains(text, "usage exceeded"):
		limit.Kind = LimitCredits
	default:
		return Limit{}
	}
	if limit.ResetAfter > longest {
		limit.ResetAfter = 0
	}
	return limit
}
