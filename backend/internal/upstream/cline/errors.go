package cline

import (
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/upstream"
)

const (
	// Recognized limits.
	LimitNone            LimitKind = ""
	LimitCredits         LimitKind = "cline_credits_exhausted" // prepaid credits are used up
	LimitSpend           LimitKind = "cline_spend_limit"       // the organization's spending limit
	LimitInferenceCap    LimitKind = "cline_inference_cap"     // unspecified inference allowance
	LimitPass            LimitKind = "cline_pass_limit"        // one ClinePass usage window
	LimitPassUnavailable LimitKind = "cline_pass_unavailable"  // no usable ClinePass subscription
	LimitFreeModel       LimitKind = "cline_free_model_limit"  // daily allowance of one free model

	// maxFreeModelReset bounds the stated reset of a daily free-model allowance.
	maxFreeModelReset = 25 * time.Hour
)

// passLimitMessage is the ClinePass limit sentence that the official client
// recognizes. Its group holds the window name.
var passLimitMessage = regexp.MustCompile(`(?is)you have reached your(.*?)clinepass limit.*?please try again later\.`)

// errors.go recognizes the limit errors of the Cline API. Only the structured
// error codes and the fixed official messages count: other fields can repeat
// the client's request and must not cool down a wallet.

// LimitKind names one recognized Cline limit.
type LimitKind string

// Limit is one recognized limit error.
type Limit struct {
	Kind       LimitKind
	Window     string        // ClinePass window name, as in usage results
	ResetAfter time.Duration // stated free-model reset; zero when unknown
}

// ClassifyLimit reads a limit from an error response. A payment-required status
// always means missing credits, because ClinePass limits use other statuses.
func ClassifyLimit(status int, body []byte) Limit {
	if gjson.ValidBytes(body) {
		failure := gjson.GetBytes(body, "error")
		if kind := kindOfCode(failure.Get("code")); kind != LimitNone {
			limit := Limit{Kind: kind}
			if kind == LimitInferenceCap {
				limit.Window = "5h"
			}
			return limit
		}
		if kindOfCode(failure.Get("details.code")) == LimitSpend {
			return Limit{Kind: LimitSpend}
		}
		for _, path := range []string{"message", "details.message"} {
			if message := failure.Get(path); message.Type == gjson.String {
				if limit := limitOfMessage(message.String()); limit.Kind != LimitNone {
					return limit
				}
			}
		}
	}
	if status == http.StatusPaymentRequired {
		return Limit{Kind: LimitCredits}
	}
	return Limit{}
}

// kindOfCode maps a structured error code.
func kindOfCode(code gjson.Result) LimitKind {
	if code.Type != gjson.String {
		return LimitNone
	}
	switch strings.ToLower(strings.TrimSpace(code.String())) {
	case "insufficient_credits":
		return LimitCredits
	case "spend_limit_exceeded":
		return LimitSpend
	case "inference_cap_error":
		return LimitInferenceCap
	default:
		return LimitNone
	}
}

// limitOfMessage maps a fixed official message.
func limitOfMessage(message string) Limit {
	lower := strings.ToLower(message)
	switch {
	case strings.Contains(lower, "organization accounts cannot use individual model inference subscriptions"),
		strings.Contains(lower, "the user is not subscribed to required model plan"):
		return Limit{Kind: LimitPassUnavailable}
	case strings.Contains(lower, "free limit reached on model"):
		after := upstream.StatedResetAfter(message, "try again in")
		if after > maxFreeModelReset {
			after = 0
		}
		return Limit{Kind: LimitFreeModel, ResetAfter: after}
	}
	match := passLimitMessage.FindStringSubmatch(lower)
	if match == nil {
		return Limit{}
	}
	window := "5h"
	switch {
	case strings.Contains(match[1], "month"):
		window = "monthly"
	case strings.Contains(match[1], "week"):
		window = "7d"
	}
	return Limit{Kind: LimitPass, Window: window}
}
