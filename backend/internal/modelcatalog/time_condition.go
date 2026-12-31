package modelcatalog

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

var (
	// time_condition.go compiles the directory's recurring price conditions and
	// evaluates them at a request's pricing instant.
	//
	// The directory expresses peak and off-peak hours as nested comparisons over
	// UTC weekdays, UTC clock times and named public-holiday calendars. Compilation
	// accepts a condition only when every part of it is understood. Rejecting the
	// whole condition keeps a partly understood rule from charging a surcharge at
	// the wrong time.

	// chinaHolidays lists the statutory days off published by the State Council.
	// Make-up working days fall on weekends, which weekday conditions already
	// exclude. A year without a published schedule has no holidays here, so the
	// weekday rule applies until its dates are added.
	//
	// 2026: https://www.gov.cn/zhengce/zhengceku/202511/content_7047091.htm
	// 2027: https://www.gov.cn/zhengce/zhengceku/202611/content_7085102.htm
	chinaHolidays = []struct{ first, last string }{
		{"2026-01-01", "2026-01-03"},
		{"2026-02-15", "2026-02-23"},
		{"2026-04-04", "2026-04-06"},
		{"2026-05-01", "2026-05-05"},
		{"2026-06-19", "2026-06-21"},
		{"2026-09-25", "2026-09-27"},
		{"2026-10-01", "2026-10-07"},
		{"2027-01-01", "2027-01-03"},
		{"2027-02-05", "2027-02-13"},
		{"2027-04-03", "2027-04-05"},
		{"2027-05-01", "2027-05-05"},
		{"2027-06-09", "2027-06-09"},
		{"2027-09-15", "2027-09-15"},
		{"2027-10-01", "2027-10-07"},
	}

	// chinaStandardTime dates a Chinese holiday; China observes no daylight saving.
	chinaStandardTime = time.FixedZone("CST", 8*60*60)

	// catalogWeekdays maps the directory's day names to calendar weekdays.
	catalogWeekdays = map[string]time.Weekday{
		"sun": time.Sunday, "mon": time.Monday, "tue": time.Tuesday, "wed": time.Wednesday,
		"thu": time.Thursday, "fri": time.Friday, "sat": time.Saturday,
	}
)

// TimeCondition matches recurring UTC times. Every populated field must match,
// and the nested lists combine further conditions. Values are immutable after
// compilation and may be shared by price records.
type TimeCondition struct {
	Days    []time.Weekday  `json:"days,omitempty"`    // accepted UTC weekdays
	From    string          `json:"from,omitempty"`    // first included UTC HH:MM
	Until   string          `json:"until,omitempty"`   // first excluded UTC HH:MM
	Holiday string          `json:"holiday,omitempty"` // public-holiday calendar name
	All     []TimeCondition `json:"all,omitempty"`     // conditions that must all match
	Any     []TimeCondition `json:"any,omitempty"`     // conditions of which one must match
	Not     *TimeCondition  `json:"not,omitempty"`     // condition that must not match
}

// Matches reports whether the instant satisfies the condition. A zero instant
// matches nothing, including a negated condition.
func (c *TimeCondition) Matches(at time.Time) bool {
	if c == nil || at.IsZero() {
		return false
	}
	utc := at.UTC()
	if len(c.Days) > 0 && !slices.Contains(c.Days, utc.Weekday()) {
		return false
	}
	// Fixed-width clock text sorts chronologically.
	clock := utc.Format("15:04")
	if c.From != "" && clock < c.From || c.Until != "" && clock >= c.Until {
		return false
	}
	if c.Holiday != "" && !isChinaHoliday(at) {
		return false
	}
	matches := func(nested TimeCondition) bool { return nested.Matches(at) }
	if slices.ContainsFunc(c.All, func(nested TimeCondition) bool { return !nested.Matches(at) }) {
		return false
	}
	return (len(c.Any) == 0 || slices.ContainsFunc(c.Any, matches)) && (c.Not == nil || !c.Not.Matches(at))
}

// isChinaHoliday reports whether the instant falls on a listed day off in China.
func isChinaHoliday(at time.Time) bool {
	date := at.In(chinaStandardTime).Format(time.DateOnly)
	for _, holiday := range chinaHolidays {
		if date >= holiday.first && date <= holiday.last {
			return true
		}
	}
	return false
}

// compileTimeCondition converts a directory condition containing only time
// comparisons. Any unknown field, operator, or value rejects the condition.
func compileTimeCondition(when map[string]json.RawMessage) (*TimeCondition, error) {
	if len(when) == 0 {
		return nil, fmt.Errorf("time condition is empty")
	}
	var out TimeCondition
	for field, raw := range when {
		var err error
		switch field {
		case "utc_days":
			out.Days, err = compileWeekdays(raw)
		case "utc_hours":
			out.From, out.Until, err = compileClockRange(raw)
		case "holiday":
			var holiday map[string]string
			if err = json.Unmarshal(raw, &holiday); err == nil && (len(holiday) != 1 || holiday["equals"] != "CN") {
				err = fmt.Errorf("unsupported holiday calendar %s", raw)
			}
			out.Holiday = holiday["equals"]
		case "all":
			out.All, err = compileTimeConditions(raw)
		case "any":
			out.Any, err = compileTimeConditions(raw)
		case "not":
			var nested map[string]json.RawMessage
			if err = json.Unmarshal(raw, &nested); err == nil {
				out.Not, err = compileTimeCondition(nested)
			}
		default:
			err = fmt.Errorf("unsupported time condition %q", field)
		}
		if err != nil {
			return nil, err
		}
	}
	return &out, nil
}

// compileTimeConditions converts a nonempty list of nested conditions.
func compileTimeConditions(raw json.RawMessage) ([]TimeCondition, error) {
	var items []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("time condition list is empty")
	}
	out := make([]TimeCondition, 0, len(items))
	for _, item := range items {
		nested, err := compileTimeCondition(item)
		if err != nil {
			return nil, err
		}
		out = append(out, *nested)
	}
	return out, nil
}

// compileWeekdays reads a nonempty "in" list of directory day names.
func compileWeekdays(raw json.RawMessage) ([]time.Weekday, error) {
	var condition map[string][]string
	if err := json.Unmarshal(raw, &condition); err != nil {
		return nil, err
	}
	names := condition["in"]
	if len(condition) != 1 || len(names) == 0 {
		return nil, fmt.Errorf("unsupported weekday condition %s", raw)
	}
	days := make([]time.Weekday, 0, len(names))
	for _, name := range names {
		day, ok := catalogWeekdays[strings.ToLower(name)]
		if !ok {
			return nil, fmt.Errorf("unknown weekday %q", name)
		}
		days = append(days, day)
	}
	return days, nil
}

// compileClockRange reads an included start, an excluded end, or both.
func compileClockRange(raw json.RawMessage) (from, until string, err error) {
	var bounds map[string]string
	if err := json.Unmarshal(raw, &bounds); err != nil {
		return "", "", err
	}
	if len(bounds) == 0 {
		return "", "", fmt.Errorf("clock condition is empty")
	}
	for operator, value := range bounds {
		parsed, err := time.Parse("15:04", value)
		if err != nil || parsed.Format("15:04") != value {
			return "", "", fmt.Errorf("invalid clock time %q", value)
		}
		switch operator {
		case "gte":
			from = value
		case "lt":
			until = value
		default:
			return "", "", fmt.Errorf("unsupported clock operator %q", operator)
		}
	}
	return from, until, nil
}
