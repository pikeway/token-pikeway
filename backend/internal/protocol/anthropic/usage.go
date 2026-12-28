package anthropic

import (
	"bytes"
	"encoding/json"
)

// usage.go represents rolling quota observations returned by the Claude OAuth
// usage endpoint.
// Claude's OAuth usage endpoint reports utilization and reset timestamps for
// several rolling quota windows. The wire response retains the timestamp text
// for provider-side parsing, where the five-hour window is displayed even when
// its reset time is absent and optional weekly windows require reset information.

// ClaudeUsageWindow is one window returned by Anthropic /api/oauth/usage.
type ClaudeUsageWindow struct {
	Utilization float64 `json:"utilization"` // percent
	ResetsAt    string  `json:"resets_at"`   // upstream reset timestamp
	// Reported distinguishes an explicit utilization, including zero, from a
	// window or measurement that the response omitted or returned as null.
	Reported bool `json:"-"`
}

// UnmarshalJSON decodes one window and records whether utilization was
// explicitly reported.
func (w *ClaudeUsageWindow) UnmarshalJSON(data []byte) error {
	var wire struct {
		Utilization *float64 `json:"utilization"`
		ResetsAt    string   `json:"resets_at"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	*w = ClaudeUsageWindow{ResetsAt: wire.ResetsAt, Reported: wire.Utilization != nil}
	if wire.Utilization != nil {
		w.Utilization = *wire.Utilization
	}
	return nil
}

// ClaudeUsageLimit is one entry of the response's scoped limits list.
type ClaudeUsageLimit struct {
	Kind     string   `json:"kind"`      // limit shape, such as weekly_scoped
	Group    string   `json:"group"`     // window group, such as weekly
	Percent  *float64 `json:"percent"`   // used percent; nil when not reported
	ResetsAt string   `json:"resets_at"` // upstream reset timestamp
	Scope    struct {
		Model struct {
			DisplayName string `json:"display_name"` // model family name
		} `json:"model"`
		Surface json.RawMessage `json:"surface"` // product surface restriction
	} `json:"scope"`
}

// isFableWeekly reports whether the entry is the Fable weekly quota for every
// product surface.
func (l ClaudeUsageLimit) isFableWeekly() bool {
	surface := bytes.TrimSpace(l.Scope.Surface)
	return l.Kind == "weekly_scoped" && l.Group == "weekly" && l.Scope.Model.DisplayName == "Fable" &&
		(len(surface) == 0 || bytes.Equal(surface, []byte("null")))
}

// ClaudeUsageResponse holds rolling quota observations returned by Claude's usage endpoint.
type ClaudeUsageResponse struct {
	// FiveHour supplies the short quota window; BuildUsageInfo includes its
	// utilization even when the upstream omits the corresponding reset timestamp.
	FiveHour ClaudeUsageWindow `json:"five_hour"`
	// SevenDay supplies the general weekly quota window; BuildUsageInfo includes
	// this window when its reset timestamp is present in the response.
	SevenDay ClaudeUsageWindow `json:"seven_day"`
	// SevenDaySonnet supplies the Sonnet weekly quota; BuildUsageInfo includes
	// this window when its reset timestamp is present in the response.
	SevenDaySonnet ClaudeUsageWindow `json:"seven_day_sonnet"`
	// SevenDayOverageIncluded holds the weekly Fable observation, corresponding
	// to the 7d_oi header window. BuildUsageInfo exposes it when ResetsAt is present.
	SevenDayOverageIncluded ClaudeUsageWindow `json:"seven_day_overage_included"`
	// Limits lists scoped quotas in the newer response format, which reports the
	// weekly Fable window here instead of in its own field.
	Limits []ClaudeUsageLimit `json:"limits"`
}

// FableWindow returns the weekly Fable quota from its own field, or from the
// scoped limits list when that field has no reset time. A window without a
// usable reading has an empty ResetsAt.
func (r *ClaudeUsageResponse) FableWindow() ClaudeUsageWindow {
	if r.SevenDayOverageIncluded.ResetsAt != "" {
		return r.SevenDayOverageIncluded
	}
	for _, limit := range r.Limits {
		if limit.isFableWeekly() && limit.Percent != nil && *limit.Percent >= 0 && limit.ResetsAt != "" {
			return ClaudeUsageWindow{Utilization: *limit.Percent, ResetsAt: limit.ResetsAt, Reported: true}
		}
	}
	return ClaudeUsageWindow{}
}
