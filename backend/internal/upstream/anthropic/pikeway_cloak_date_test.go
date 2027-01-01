package anthropic

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func TestClaudeCloakSessionDatePinAcrossMidnight(t *testing.T) {
	t.Parallel()

	store := NewClaudeCloakDatePinStore(64, 0)
	loc := time.FixedZone("UTC+8", 8*60*60)
	day1Night := time.Date(2026, 8, 1, 23, 55, 0, 0, loc)
	day2Early := time.Date(2026, 8, 2, 0, 5, 0, 0, loc)
	key := ClaudeCloakDatePinSessionKey(ClaudeCloakDatePinKeyInput{
		CallerScope: ClaudeCloakDatePinCallerScope("caller-key"),
		Headers:     httpHeaderForDateTest("11111111-2222-4333-8444-555555555551"),
	})

	p1 := []byte(`{"model":"claude-opus-5","messages":[{"role":"user","content":"first question"}]}`)
	p2 := []byte(`{"model":"claude-opus-5","messages":[{"role":"user","content":"first question"},{"role":"assistant","content":"reply"},{"role":"user","content":"follow up"}]}`)

	date1 := ResolveClaudeCloakPinnedDate(store, key, p1, day1Night)
	if date1 != "2026-08-01" {
		t.Fatalf("day1 pinned date = %q, want 2026-08-01", date1)
	}
	out1 := InjectClaudeCloakCurrentDate(p1, date1)

	// Cross local midnight: pinned date stays 2026-08-01 so reminder bytes stay stable.
	date2 := ResolveClaudeCloakPinnedDate(store, key, p2, day2Early)
	if date2 != date1 {
		t.Fatalf("date flipped across midnight: %q -> %q", date1, date2)
	}
	out2 := InjectClaudeCloakCurrentDate(p2, date2)
	wantDateBlock := pikewayClaudeCloakTextBlockJSON(ClaudeCloakCurrentDateReminder("2026-08-01"))
	if gjson.GetBytes(out1, "messages.0.content.0").Raw != wantDateBlock {
		t.Fatalf("injected first block mismatch:\n got %s\nwant %s", gjson.GetBytes(out1, "messages.0.content.0").Raw, wantDateBlock)
	}
	if gjson.GetBytes(out2, "messages.0.content.0").Raw != wantDateBlock {
		t.Fatalf("cross-midnight reminder block changed:\n got %s\nwant %s", gjson.GetBytes(out2, "messages.0.content.0").Raw, wantDateBlock)
	}
	// Reminder text is byte-identical between the two turns.
	r1 := gjson.GetBytes(out1, "messages.0.content.0.text").String()
	r2 := gjson.GetBytes(out2, "messages.0.content.0.text").String()
	if r1 != r2 {
		t.Fatalf("reminder text differs across turns")
	}
}

func httpHeaderForDateTest(sessionUUID string) http.Header {
	return http.Header{"X-Claude-Code-Session-Id": {sessionUUID}}
}

func TestClaudeCloakDatePinStoreRetentionAndEviction(t *testing.T) {
	t.Parallel()

	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	// Default 7-day retention when constructed with retention <= 0.
	store := NewClaudeCloakDatePinStore(10, 0)
	if got := store.Pin("s1", "2026-01-01", base); got != "2026-01-01" {
		t.Fatalf("initial pin = %q", got)
	}
	// 6 days later still pinned, and hit slides expiry forward by full 7 days.
	sixDays := base.Add(6 * 24 * time.Hour)
	if got := store.Pin("s1", "2026-01-07", sixDays); got != "2026-01-01" {
		t.Fatalf("within retention pin = %q, want 2026-01-01", got)
	}
	// Non-refreshing Lookup does not extend expiry.
	laterNoTouch := NewClaudeCloakDatePinStore(10, 48*time.Hour)
	laterNoTouch.Pin("s1", "2026-01-01", base)
	if got := laterNoTouch.Lookup("s1", base.Add(24*time.Hour)); got != "2026-01-01" {
		t.Fatalf("lookup within TTL = %q", got)
	}
	if got := laterNoTouch.Lookup("s1", base.Add(49*time.Hour)); got != "" {
		t.Fatalf("lookup past non-refreshed TTL = %q, want empty", got)
	}
	// After sliding refresh at day 6, pin survives day 8 (would have expired without refresh).
	if got := store.Pin("s1", "2026-01-08", base.Add(8*24*time.Hour)); got != "2026-01-01" {
		t.Fatalf("sliding expiry was not refreshed: got %q", got)
	}
	// Last refresh at day 8 extends expiry to day 15; checking at day 16 re-anchors.
	if got := store.Pin("s1", "2026-01-14", base.Add(16*24*time.Hour)); got != "2026-01-14" {
		t.Fatalf("expired pin did not re-anchor: %q", got)
	}

	// Custom retention: 14 days default override and per-call retention override.
	custom := NewClaudeCloakDatePinStore(4, 14*24*time.Hour)
	custom.Pin("k", "2026-01-01", base)
	if got := custom.Lookup("k", base.Add(13*24*time.Hour)); got != "2026-01-01" {
		t.Fatalf("14d store pin expired early: %q", got)
	}
	custom.PinWithRetention("k2", "2026-01-01", base, time.Hour)
	if got := custom.Lookup("k2", base.Add(2*time.Hour)); got != "" {
		t.Fatalf("per-call 1h retention ignored: %q", got)
	}

	// Independent of caller-supplied credential identity: store keys only on sessionKey.
	indep := NewClaudeCloakDatePinStore(4, 0)
	indep.Pin("session-only", "2026-01-01", base)
	if got := indep.Pin("session-only", "2026-01-02", base.Add(time.Minute)); got != "2026-01-01" {
		t.Fatalf("credential change equivalent input changed pin: %q", got)
	}

	// Bounded map evicts close-to-expiry entries instead of growing past maxEntries.
	small := NewClaudeCloakDatePinStore(4, time.Hour)
	for i := range 20 {
		small.Pin(fmt.Sprintf("key-%d", i), "2026-01-01", base.Add(time.Duration(i)*time.Millisecond))
	}
	small.mu.Lock()
	n := len(small.entries)
	small.mu.Unlock()
	if n > 4 {
		t.Fatalf("store size = %d, exceeds maxEntries 4", n)
	}
}

func TestClaudeCloakCallerDateSeedsOnlyFirstAnchor(t *testing.T) {
	t.Parallel()

	store := NewClaudeCloakDatePinStore(16, 7*24*time.Hour)
	now := time.Date(2026, 8, 2, 12, 0, 0, 0, time.UTC)
	callerPayload := func(date string) []byte {
		dateBlock := pikewayClaudeCloakTextBlockJSON(ClaudeCloakCurrentDateReminder(date))
		return []byte(`{"messages":[{"role":"user","content":[` + dateBlock + `,{"type":"text","text":"hello"}]}]}`)
	}

	// First anchor uses caller-supplied date (2026-08-01) over local clock (2026-08-02).
	if got := ResolveClaudeCloakPinnedDate(store, "sess-A", callerPayload("2026-08-01"), now); got != "2026-08-01" {
		t.Fatalf("first anchor = %q, want caller date 2026-08-01", got)
	}
	// Later caller date cannot overwrite established anchor.
	if got := ResolveClaudeCloakPinnedDate(store, "sess-A", callerPayload("2026-08-03"), now.Add(24*time.Hour)); got != "2026-08-01" {
		t.Fatalf("later caller date overwrote anchor: %q", got)
	}
	// Invalid caller date falls back to local date of now.
	if got := ResolveClaudeCloakPinnedDate(store, "sess-B", callerPayload("2026-02-30"), now); got != "2026-08-02" {
		t.Fatalf("invalid caller date candidate = %q, want local 2026-08-02", got)
	}
}

func TestClaudeCloakInjectAndStripCallerDateReminder(t *testing.T) {
	t.Parallel()

	date := "2026-08-01"
	reminder := ClaudeCloakCurrentDateReminder(date)

	t.Run("string content strip preserves user text", func(t *testing.T) {
		payload := []byte(`{"model":"m","messages":[{"role":"user","content":<placeholder>}],"system":"keep me"}`)
		content, _ := sjson.SetBytes([]byte(`{"v":""}`), "v", reminder+"hello <b>& \"world\"")
		full := strings.Replace(string(payload), "<placeholder>", gjson.GetBytes(content, "v").Raw, 1)

		stripped := StripClaudeCloakFirstUserDateReminder([]byte(full))
		if got := gjson.GetBytes(stripped, "messages.0.content").String(); got != `hello <b>& "world"` {
			t.Fatalf("stripped string content = %q", got)
		}
		if !strings.Contains(string(stripped), `"system":"keep me"`) || !strings.Contains(string(stripped), `<b>&`) {
			t.Fatalf("HTML in user text was escaped or altered: %s", stripped)
		}
		injected := InjectClaudeCloakCurrentDate(stripped, date)
		if got := strings.Count(string(injected), "Today's date is"); got != 1 {
			t.Fatalf("injected body has %d date reminders, want 1: %s", got, injected)
		}
		if got := gjson.GetBytes(injected, "messages.0.content.1.text").String(); got != `hello <b>& "world"` {
			t.Fatalf("user text after inject = %q", got)
		}
	})

	t.Run("no-trailer reminder string stripped", func(t *testing.T) {
		noTrailer := strings.TrimRight(reminder, "\n") + "hello"
		payload, _ := sjson.SetBytes([]byte(`{"messages":[{"role":"user","content":""}]}`), "messages.0.content", noTrailer)
		stripped := StripClaudeCloakFirstUserDateReminder(payload)
		if got := gjson.GetBytes(stripped, "messages.0.content").String(); got != "hello" {
			t.Fatalf("no-trailer strip = %q, want hello", got)
		}
	})

	t.Run("array content removes old date reminders and places pinned after tool_result", func(t *testing.T) {
		oldBlock := pikewayClaudeCloakTextBlockJSON(ClaudeCloakCurrentDateReminder("2026-07-31"))
		body := []byte(`{"model":"m","messages":[{"role":"user","content":[` +
			`{"type":"tool_result","tool_use_id":"t1","content":"ok"},` +
			`{"type":"text","text":"hello <tag> & raw"},` +
			oldBlock +
			`]}]}`)
		out := InjectClaudeCloakCurrentDate(body, date)
		arr := gjson.GetBytes(out, "messages.0.content").Array()
		if len(arr) != 3 {
			t.Fatalf("content len = %d, want 3: %s", len(arr), out)
		}
		if arr[0].Get("type").String() != "tool_result" {
			t.Fatalf("leading tool_result must remain first: %s", out)
		}
		if arr[1].Get("text").String() != ClaudeCloakCurrentDateReminder(date) {
			t.Fatalf("date block must follow tool_result: %s", arr[1].Raw)
		}
		if arr[2].Raw != `{"type":"text","text":"hello <tag> & raw"}` {
			t.Fatalf("user block raw bytes altered: %s", arr[2].Raw)
		}
		// Second injection is byte-identical for the date block and removes duplicate date reminders.
		out2 := InjectClaudeCloakCurrentDate(out, date)
		if strings.Count(string(out2), "Today's date is") != 1 {
			t.Fatalf("re-injection duplicated reminder: %s", out2)
		}

		// Strip helper alone on array content removes caller currentDate text blocks.
		strippedArr := StripClaudeCloakFirstUserDateReminder(body)
		if strings.Count(string(strippedArr), "Today's date is") != 0 {
			t.Fatalf("strip did not remove array date block: %s", strippedArr)
		}
	})

	t.Run("second user message and ordinary date discussion untouched", func(t *testing.T) {
		body := []byte(`{"messages":[{"role":"user","content":"We discussed Today's date is 2026-08-01 yesterday."},{"role":"user","content":` + string(pikewayClaudeCloakJSONString(reminder+"later user")) + `}]}`)
		out := StripClaudeCloakFirstUserDateReminder(body)
		if string(out) != string(body) {
			t.Fatalf("ordinary date discussion or non-first user message changed: %s", out)
		}
		// Unclosed / invalid date string not stripped.
		bad := []byte(`{"messages":[{"role":"user","content":"` + pikewayClaudeCloakCurrentDateReminderPrefix + `not-a-date. hi</system-reminder>body"}]}`)
		if got := StripClaudeCloakFirstUserDateReminder(bad); string(got) != string(bad) {
			t.Fatalf("invalid date reminder stripped: %s", got)
		}
	})
}

func TestStripClaudeCloakSystemDateReminders(t *testing.T) {
	t.Parallel()

	cpaBlock := ClaudeCloakCurrentDateReminder("2026-08-01")
	t.Run("string system strips leading reminder and keeps instructions", func(t *testing.T) {
		text := cpaBlock + "Follow the user's formatting rules."
		body, _ := sjson.SetBytes([]byte(`{"system":"","messages":[{"role":"user","content":""}]}`), "system", text)
		out := StripClaudeCloakSystemDateReminders(body)
		if got := gjson.GetBytes(out, "system").String(); got != "Follow the user's formatting rules." {
			t.Fatalf("system after strip = %q", got)
		}
	})

	t.Run("array system removes date-only blocks and local dateline segments", func(t *testing.T) {
		body := []byte(`{"model":"m","system":[` +
			`{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.280; cch=00000;"},` +
			`{"type":"text","text":` + string(pikewayClaudeCloakJSONString(cpaBlock)) + `},` +
			`{"type":"text","text":"<system-reminder>\nToday's date is 2026/08/01.\n</system-reminder>"},` +
			`{"type":"text","text":"You are Claude Code, Anthropic's official CLI for Claude."}` +
			`]}`)
		out := StripClaudeCloakSystemDateReminders(body)
		arr := gjson.GetBytes(out, "system").Array()
		if len(arr) != 2 {
			t.Fatalf("system blocks = %d, want 2 (billing + identity): %s", len(arr), out)
		}
		if arr[0].Get("text").String() != "x-anthropic-billing-header: cc_version=2.1.280; cch=00000;" {
			t.Fatalf("billing block altered: %s", arr[0].Raw)
		}
	})

	t.Run("does not remove ordinary date prose or mixed reminders or message body", func(t *testing.T) {
		mixedReminder := "<system-reminder>\nToday's date is 2026-08-01.\nAlso check the timezone before answering.\n</system-reminder>"
		prose := "Today's date is 2026-08-01. Discuss this date with the user."
		sysText := prose + "\n" + mixedReminder
		body, _ := sjson.SetBytes([]byte(`{"system":"","messages":[{"role":"user","content":""}]}`), "system", sysText)
		// Also put exact CPA date reminder in user message to prove messages are not traversed.
		body, _ = sjson.SetBytes(body, "messages.0.content", cpaBlock)
		out := StripClaudeCloakSystemDateReminders(body)
		if got := gjson.GetBytes(out, "system").String(); got != sysText {
			t.Fatalf("ordinary prose or mixed reminder changed:\n got %q\nwant %q", got, sysText)
		}
		if got := gjson.GetBytes(out, "messages.0.content").String(); got != cpaBlock {
			t.Fatalf("message body date reminder touched: %q", got)
		}
	})
}
