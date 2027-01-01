package anthropic

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol/wirejson"
)

const (
	// ClaudeCloakDefaultDatePinDays is the default session date pin retention in days.
	ClaudeCloakDefaultDatePinDays = 7
	// ClaudeCloakDefaultDatePinRetention is the default 7-day session date pin retention.
	ClaudeCloakDefaultDatePinRetention = 7 * 24 * time.Hour
	// ClaudeCloakDefaultDatePinMaxEntries bounds retained date pins by default.
	ClaudeCloakDefaultDatePinMaxEntries = 4096

	pikewayClaudeCloakDatePinEvictBatch = 256

	pikewayClaudeCloakCurrentDateReminderPrefix = "<system-reminder>\nAs you answer the user's questions, you can use the following context:\n# currentDate\nToday's date is "
)

var (
	pikewayClaudeCloakStandaloneDateReHyphen = regexp.MustCompile(`^Today(['’ʼʹ])s date is (\d{4})-(\d{2})-(\d{2})\.$`)
	pikewayClaudeCloakStandaloneDateReSlash  = regexp.MustCompile(`^Today(['’ʼʹ])s date is (\d{4})/(\d{2})/(\d{2})\.$`)
)

// pikeway_cloak_date.go implements session date pinning and currentDate
// reminder replacement for Claude Code cloaking. It ports CLIProxyAPI commits
// 6d57ac9087 (pin session date on first request and reuse across midnight) and
// 7604d3df3e (7-day default retention in an independent store with sliding
// expiry, and stripping caller-supplied currentDate reminders). Pins are keyed
// only by the caller-provided pin key (never credential identity), so credential
// switches and continuity expiry cannot re-anchor an established date.

type pikewayClaudeCloakDatePinEntry struct {
	date      string
	expiresAt time.Time
}

// ClaudeCloakDatePinStore is a concurrency-safe, bounded in-memory session date
// pin store with sliding retention. The zero value is not ready for use; create
// instances with NewClaudeCloakDatePinStore. Main agent code should share one
// package-level instance across requests and credentials.
type ClaudeCloakDatePinStore struct {
	mu         sync.Mutex
	entries    map[string]pikewayClaudeCloakDatePinEntry
	maxEntries int
	retention  time.Duration
}

// NewClaudeCloakDatePinStore creates a pin store holding at most maxEntries
// distinct session keys (default 4096 when maxEntries <= 0) with the given
// sliding retention (default 7 days when retention <= 0).
func NewClaudeCloakDatePinStore(maxEntries int, retention time.Duration) *ClaudeCloakDatePinStore {
	if maxEntries <= 0 {
		maxEntries = ClaudeCloakDefaultDatePinMaxEntries
	}
	if retention <= 0 {
		retention = ClaudeCloakDefaultDatePinRetention
	}
	return &ClaudeCloakDatePinStore{
		entries:    make(map[string]pikewayClaudeCloakDatePinEntry),
		maxEntries: maxEntries,
		retention:  retention,
	}
}

// Pin returns the pinned date for sessionKey, anchoring candidateDate on first
// use and returning the previously pinned date on later calls. A hit refreshes
// the sliding expiry without changing the pinned date. Blank sessionKey or
// candidateDate is never stored: candidateDate (trimmed) is returned unchanged.
func (s *ClaudeCloakDatePinStore) Pin(sessionKey, candidateDate string, now time.Time) string {
	return s.PinWithRetention(sessionKey, candidateDate, now, 0)
}

// PinWithRetention is Pin with an explicit per-call retention. When
// retention <= 0, the store's configured default retention is used.
func (s *ClaudeCloakDatePinStore) PinWithRetention(sessionKey, candidateDate string, now time.Time, retention time.Duration) string {
	date := strings.TrimSpace(candidateDate)
	keyHash := pikewayClaudeCloakDatePinKeyHash(sessionKey)
	if keyHash == "" || date == "" {
		return date
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entries == nil {
		s.entries = make(map[string]pikewayClaudeCloakDatePinEntry)
	}
	if s.maxEntries <= 0 {
		s.maxEntries = ClaudeCloakDefaultDatePinMaxEntries
	}
	if s.retention <= 0 {
		s.retention = ClaudeCloakDefaultDatePinRetention
	}
	if retention <= 0 {
		retention = s.retention
	}
	for key, pin := range s.entries {
		if now.After(pin.expiresAt) {
			delete(s.entries, key)
		}
	}
	pin, ok := s.entries[keyHash]
	if !ok {
		s.evictForInsertLocked()
		pin.date = date
	} else if now.After(pin.expiresAt) {
		pin.date = date
	}
	pin.expiresAt = now.Add(retention)
	s.entries[keyHash] = pin
	return pin.date
}

// Lookup returns the retained pinned date for sessionKey without creating or
// refreshing it. Missing or expired entries (relative to now) return "".
func (s *ClaudeCloakDatePinStore) Lookup(sessionKey string, now time.Time) string {
	keyHash := pikewayClaudeCloakDatePinKeyHash(sessionKey)
	if keyHash == "" {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	pin, ok := s.entries[keyHash]
	if !ok || now.After(pin.expiresAt) {
		return ""
	}
	return pin.date
}

func (s *ClaudeCloakDatePinStore) evictForInsertLocked() {
	if len(s.entries) < s.maxEntries {
		return
	}
	type candidate struct {
		key       string
		expiresAt time.Time
	}
	candidates := make([]candidate, 0, len(s.entries))
	for key, pin := range s.entries {
		candidates = append(candidates, candidate{key: key, expiresAt: pin.expiresAt})
	}
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].expiresAt.Before(candidates[j].expiresAt)
	})
	batch := pikewayClaudeCloakDatePinEvictBatch
	if s.maxEntries < batch {
		batch = max(1, s.maxEntries/4)
	}
	count := min(batch, len(candidates))
	for _, c := range candidates[:count] {
		delete(s.entries, c.key)
	}
}

func pikewayClaudeCloakDatePinKeyHash(sessionKey string) string {
	trimmed := strings.TrimSpace(sessionKey)
	if trimmed == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(trimmed))
	return hex.EncodeToString(sum[:])
}

// ClaudeCloakLocalDate formats now's calendar date as YYYY-MM-DD. Callers choose
// the timezone by passing now already converted with time.In(location).
func ClaudeCloakLocalDate(now time.Time) string {
	return now.Format("2006-01-02")
}

// ClaudeCloakCurrentDateReminder renders the exact Claude Code currentDate
// system-reminder block for an already-resolved YYYY-MM-DD date (including the
// trailing two newlines present in native Claude Code).
func ClaudeCloakCurrentDateReminder(date string) string {
	return fmt.Sprintf(`<system-reminder>
As you answer the user's questions, you can use the following context:
# currentDate
Today's date is %s.

      IMPORTANT: this context may or may not be relevant to your tasks. You should not respond to this context unless it is highly relevant to your task.
</system-reminder>

`, date)
}

// ClaudeCloakCallerDateReminderDate extracts the YYYY-MM-DD date of the first
// valid CPA currentDate reminder in the first user message (string content or
// text block of array content). Returns "" when none has a valid date.
func ClaudeCloakCallerDateReminderDate(body []byte) string {
	firstUserIdx := pikewayClaudeCloakFirstUserMessageIndex(body)
	if firstUserIdx < 0 {
		return ""
	}
	content := wirejson.ParseView(body).Get(fmt.Sprintf("messages.%d.content", firstUserIdx))
	if content.Type == gjson.String {
		return pikewayClaudeCloakCurrentDateReminderDateValue(content.String())
	}
	if !content.IsArray() {
		return ""
	}
	for _, block := range content.Array() {
		if block.Get("type").String() != "text" {
			continue
		}
		if date := pikewayClaudeCloakCurrentDateReminderDateValue(block.Get("text").String()); date != "" {
			return date
		}
	}
	return ""
}

// ResolveClaudeCloakPinnedDate resolves the date to inject into the currentDate
// reminder for one request. now supplies the timezone-adjusted clock used for
// the per-request fallback date. When store and pinKey are non-empty, an
// existing pin always wins (with sliding retention refresh); otherwise a valid
// caller-supplied currentDate reminder seeds the first anchor, and local date
// of now is the fallback candidate. When store or pinKey is empty, it returns
// the candidate date without pinning (per-request behavior).
func ResolveClaudeCloakPinnedDate(store *ClaudeCloakDatePinStore, pinKey string, body []byte, now time.Time) string {
	candidate := ClaudeCloakLocalDate(now)
	if callerDate := ClaudeCloakCallerDateReminderDate(body); callerDate != "" {
		candidate = callerDate
	}
	if store == nil || strings.TrimSpace(pinKey) == "" {
		return candidate
	}
	if existing := store.Lookup(pinKey, now); existing != "" {
		return store.Pin(pinKey, existing, now)
	}
	return store.Pin(pinKey, candidate, now)
}

// InjectClaudeCloakCurrentDate stamps the canonical currentDate reminder for
// date into the first user message and removes pre-existing currentDate
// reminder blocks from that message's array content so the reminder is neither
// duplicated nor moved on later turns. Placement is after any leading
// tool_result blocks (matching native Claude Code tool-turn rules), otherwise at
// index 0. String content becomes [dateBlock, userTextBlock]. All other block
// raw bytes and unrelated top-level fields remain byte-identical. Empty date or
// missing first user message returns body unchanged; sjson write failure also
// returns body unchanged.
func InjectClaudeCloakCurrentDate(body []byte, date string) []byte {
	if date == "" {
		return body
	}
	firstUserIdx := pikewayClaudeCloakFirstUserMessageIndex(body)
	if firstUserIdx < 0 {
		return body
	}
	contentPath := fmt.Sprintf("messages.%d.content", firstUserIdx)
	content := wirejson.ParseView(body).Get(contentPath)
	dateBlock := pikewayClaudeCloakTextBlockJSON(ClaudeCloakCurrentDateReminder(date))

	if content.Type == gjson.String {
		userBlock := pikewayClaudeCloakTextBlockJSON(content.String())
		arr := []byte("[" + dateBlock + "," + userBlock + "]")
		updated, err := sjson.SetRawBytes(body, contentPath, arr)
		if err != nil {
			return body
		}
		return updated
	}
	if !content.IsArray() {
		return body
	}
	rawBlocks := make([]string, 0, len(content.Array())+1)
	for _, block := range content.Array() {
		if block.Get("type").String() == "text" && pikewayClaudeCloakIsCurrentDateReminder(block.Get("text").String()) {
			continue
		}
		rawBlocks = append(rawBlocks, block.Raw)
	}
	insertAt := 0
	for insertAt < len(rawBlocks) && gjson.Parse(rawBlocks[insertAt]).Get("type").String() == "tool_result" {
		insertAt++
	}
	rawBlocks = append(rawBlocks, "")
	copy(rawBlocks[insertAt+1:], rawBlocks[insertAt:])
	rawBlocks[insertAt] = dateBlock
	updated, err := sjson.SetRawBytes(body, contentPath, []byte("["+strings.Join(rawBlocks, ",")+"]"))
	if err != nil {
		return body
	}
	return updated
}

// StripClaudeCloakFirstUserDateReminder removes caller-supplied currentDate
// reminders from the first user message only (ports 7604d3df3e pre-strip plus
// array reminder removal). For string content, only a reminder at the very
// start of the string whose date is valid and closed by </system-reminder> is
// stripped, along with immediately following newlines; trailing user text is
// preserved. For array content, text blocks starting with the canonical CPA
// currentDate reminder prefix are removed. User prose discussing dates outside
// this template is never touched. Unchanged or failed edits return body.
func StripClaudeCloakFirstUserDateReminder(body []byte) []byte {
	firstUserIdx := pikewayClaudeCloakFirstUserMessageIndex(body)
	if firstUserIdx < 0 {
		return body
	}
	contentPath := fmt.Sprintf("messages.%d.content", firstUserIdx)
	content := wirejson.ParseView(body).Get(contentPath)
	switch {
	case content.Type == gjson.String:
		stripped := StripClaudeCloakCurrentDateReminderText(content.String())
		if stripped == content.String() {
			return body
		}
		updated, err := sjson.SetRawBytes(body, contentPath, pikewayClaudeCloakJSONString(stripped))
		if err != nil {
			return body
		}
		return updated
	case content.IsArray():
		blocks := content.Array()
		kept := make([]string, 0, len(blocks))
		removed := false
		for _, block := range blocks {
			if block.Get("type").String() == "text" && pikewayClaudeCloakIsCurrentDateReminder(block.Get("text").String()) {
				removed = true
				continue
			}
			kept = append(kept, block.Raw)
		}
		if !removed {
			return body
		}
		updated, err := sjson.SetRawBytes(body, contentPath, []byte("["+strings.Join(kept, ",")+"]"))
		if err != nil {
			return body
		}
		return updated
	default:
		return body
	}
}

// StripClaudeCloakCurrentDateReminderText strips one leading canonical CPA
// currentDate reminder (with valid YYYY-MM-DD date and closing tag) from text
// and trims newlines immediately following </system-reminder>. Non-matching or
// unclosed text is returned unchanged.
func StripClaudeCloakCurrentDateReminderText(text string) string {
	if pikewayClaudeCloakCurrentDateReminderDateValue(text) == "" {
		return text
	}
	_, rest, found := strings.Cut(text, "</system-reminder>")
	if !found {
		return text
	}
	return strings.TrimLeft(rest, "\n")
}

// StripClaudeCloakSystemDateReminders removes caller date-reminder blocks from
// the top-level `system` field only (string or array text blocks). A block is
// eligible only inside a complete <system-reminder>...</system-reminder>
// segment that either:
//   - starts with CPA's exact currentDate context header prefix, or
//   - whose trimmed inner content is solely a dateline sentence matching local
//     dateline.go formats (Today's date is YYYY-MM-DD. or YYYY/MM/DD. with the
//     apostrophes recognized by dateline.go).
//
// System-reminder segments that merely mention dates alongside other text are
// kept, and date sentences outside <system-reminder> tags are never removed.
// Message bodies are not traversed. Array text blocks left completely empty by
// removal are omitted; if no array blocks remain, `system` is deleted. All other
// block and field raw bytes stay unchanged.
func StripClaudeCloakSystemDateReminders(body []byte) []byte {
	if len(body) == 0 {
		return body
	}
	sys := wirejson.ParseView(body).Get("system")
	switch {
	case sys.Type == gjson.String:
		cleaned, changed := pikewayClaudeCloakStripDateSegments(sys.String())
		if !changed {
			return body
		}
		updated, err := sjson.SetRawBytes(body, "system", pikewayClaudeCloakJSONString(cleaned))
		if err != nil {
			return body
		}
		return updated
	case sys.IsArray():
		items := sys.Array()
		kept := make([]string, 0, len(items))
		changed := false
		for _, item := range items {
			if item.Get("type").String() == "text" {
				textVal := item.Get("text")
				cleaned, itemChanged := pikewayClaudeCloakStripDateSegments(textVal.String())
				if itemChanged {
					changed = true
					if strings.TrimSpace(cleaned) == "" {
						continue
					}
					rawItem, err := sjson.SetRawBytes([]byte(item.Raw), "text", pikewayClaudeCloakJSONString(cleaned))
					if err != nil {
						kept = append(kept, item.Raw)
						continue
					}
					kept = append(kept, string(rawItem))
					continue
				}
			}
			kept = append(kept, item.Raw)
		}
		if !changed {
			return body
		}
		if len(kept) == 0 {
			updated, err := sjson.DeleteBytes(body, "system")
			if err != nil {
				return body
			}
			return updated
		}
		updated, err := sjson.SetRawBytes(body, "system", []byte("["+strings.Join(kept, ",")+"]"))
		if err != nil {
			return body
		}
		return updated
	default:
		return body
	}
}

func pikewayClaudeCloakStripDateSegments(text string) (string, bool) {
	if !strings.Contains(text, "<system-reminder>") {
		return text, false
	}
	locs := systemReminderRegex.FindAllStringIndex(text, -1)
	if len(locs) == 0 {
		return text, false
	}
	var b strings.Builder
	b.Grow(len(text))
	prev := 0
	changed := false
	for _, loc := range locs {
		segment := text[loc[0]:loc[1]]
		if pikewayClaudeCloakIsDateOnlyReminderSegment(segment) {
			changed = true
			_, _ = b.WriteString(text[prev:loc[0]])
			prev = loc[1]
			if loc[0] == 0 {
				for prev < len(text) && text[prev] == '\n' {
					prev++
				}
			}
		}
	}
	if !changed {
		return text, false
	}
	_, _ = b.WriteString(text[prev:])
	return b.String(), true
}

func pikewayClaudeCloakIsDateOnlyReminderSegment(segment string) bool {
	if strings.HasPrefix(segment, pikewayClaudeCloakCurrentDateReminderPrefix) {
		return true
	}
	inner := strings.TrimSuffix(strings.TrimPrefix(segment, "<system-reminder>"), "</system-reminder>")
	trimmed := strings.TrimSpace(inner)
	return pikewayClaudeCloakStandaloneDateReHyphen.MatchString(trimmed) || pikewayClaudeCloakStandaloneDateReSlash.MatchString(trimmed)
}

func pikewayClaudeCloakIsCurrentDateReminder(text string) bool {
	return strings.HasPrefix(text, pikewayClaudeCloakCurrentDateReminderPrefix)
}

func pikewayClaudeCloakCurrentDateReminderDateValue(text string) string {
	rest, found := strings.CutPrefix(text, pikewayClaudeCloakCurrentDateReminderPrefix)
	if !found || len(rest) < len("2006-01-02.") || rest[len("2006-01-02")] != '.' {
		return ""
	}
	date := rest[:len("2006-01-02")]
	if _, err := time.Parse("2006-01-02", date); err != nil {
		return ""
	}
	return date
}

func pikewayClaudeCloakFirstUserMessageIndex(body []byte) int {
	messages := wirejson.ParseView(body).Get("messages")
	if !messages.IsArray() {
		return -1
	}
	firstUserIdx := -1
	messages.ForEach(func(idx, msg gjson.Result) bool {
		if msg.Get("role").String() == "user" {
			firstUserIdx = int(idx.Int())
			return false
		}
		return true
	})
	return firstUserIdx
}

// pikewayClaudeCloakJSONString encodes s as a JSON string without HTML escaping
// and without a trailing newline, matching native JSON.stringify characters.
func pikewayClaudeCloakJSONString(s string) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return bytes.TrimSuffix(buf.Bytes(), []byte{'\n'})
}

func pikewayClaudeCloakTextBlockJSON(text string) string {
	return `{"type":"text","text":` + string(pikewayClaudeCloakJSONString(text)) + `}`
}
