package anthropic

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tidwall/gjson"

	wire "github.com/TokenFlux/TokenRouter/internal/protocol/anthropic"
)

// pikeway_cloak_wire.go coordinates the pure Claude cloak helpers on the live
// Messages and count_tokens outbound paths. System relocation runs before official
// system blocks replace caller system, while session/prompt derivation, date pins,
// billing tags, and top-level key order run before beta-dependent sanitization so
// body fields and final anthropic-beta headers observe the same prepared payload.

const (
	claudeCloakTurnCounterDefaultMaxEntries = 4096
	claudeCloakTurnCounterDefaultRetention  = 30 * time.Minute
	claudeCloakTurnCounterEvictBatch        = 256
)

var (
	claudeCloakSharedDatePins = NewClaudeCloakDatePinStore(ClaudeCloakDefaultDatePinMaxEntries, ClaudeCloakDefaultDatePinRetention)

	claudeCloakSharedTurnCounters = newClaudeCloakTurnCounterStore(0, 0)
)

type claudeCloakBodyFacts struct {
	sessionID  string
	promptID   string
	entrypoint string
	isHelper   bool
	isSubagent bool
}

type claudeCloakTurnCounterEntry struct {
	promptIndex int
	turnIndex   int
	expiresAt   time.Time
}

type claudeCloakTurnCounterStore struct {
	mu         sync.Mutex
	entries    map[string]claudeCloakTurnCounterEntry
	maxEntries int
	retention  time.Duration
}

func newClaudeCloakTurnCounterStore(maxEntries int, retention time.Duration) *claudeCloakTurnCounterStore {
	if maxEntries <= 0 {
		maxEntries = claudeCloakTurnCounterDefaultMaxEntries
	}
	if retention <= 0 {
		retention = claudeCloakTurnCounterDefaultRetention
	}
	return &claudeCloakTurnCounterStore{
		entries:    make(map[string]claudeCloakTurnCounterEntry),
		maxEntries: maxEntries,
		retention:  retention,
	}
}

// next atomically reads and advances one credential/session counter entry. Stored
// keys are SHA-256 digests so raw session identifiers never remain in map keys.
func (s *claudeCloakTurnCounterStore) next(key string, isNewPromptTurn bool, now time.Time) (int, int) {
	sum := sha256.Sum256([]byte(key))
	keyHash := hex.EncodeToString(sum[:])

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entries == nil {
		s.entries = make(map[string]claudeCloakTurnCounterEntry)
	}
	if s.maxEntries <= 0 {
		s.maxEntries = claudeCloakTurnCounterDefaultMaxEntries
	}
	if s.retention <= 0 {
		s.retention = claudeCloakTurnCounterDefaultRetention
	}
	for storedKey, entry := range s.entries {
		if now.After(entry.expiresAt) {
			delete(s.entries, storedKey)
		}
	}

	prev, ok := s.entries[keyHash]
	promptIndex, turnIndex := ClaudeCloakNextTurnCounters(prev.promptIndex, prev.turnIndex, isNewPromptTurn, ok)
	if !ok {
		s.evictForInsertLocked()
	}
	s.entries[keyHash] = claudeCloakTurnCounterEntry{
		promptIndex: promptIndex,
		turnIndex:   turnIndex,
		expiresAt:   now.Add(s.retention),
	}
	return promptIndex, turnIndex
}

func (s *claudeCloakTurnCounterStore) evictForInsertLocked() {
	if len(s.entries) < s.maxEntries {
		return
	}
	type candidate struct {
		key       string
		expiresAt time.Time
	}
	candidates := make([]candidate, 0, len(s.entries))
	for key, entry := range s.entries {
		candidates = append(candidates, candidate{key: key, expiresAt: entry.expiresAt})
	}
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].expiresAt.Before(candidates[j].expiresAt)
	})
	batch := claudeCloakTurnCounterEvictBatch
	if s.maxEntries < batch {
		batch = max(1, s.maxEntries/4)
	}
	for _, c := range candidates[:min(batch, len(candidates))] {
		delete(s.entries, c.key)
	}
}

// RewriteClaudeCloakSystemWithPromptBlocks relocates the caller's original top-level
// system with RelocateOAuthCallerSystem and optionally installs official OAuth
// system blocks without migrating caller instructions a second time. When inject
// is false, only caller-system relocation is applied.
func RewriteClaudeCloakSystemWithPromptBlocks(body []byte, expansionPrompt, blocksConfig string, injectOfficial bool) []byte {
	if len(body) == 0 {
		return body
	}
	relocated, err := RelocateOAuthCallerSystem(body)
	if err != nil {
		relocated = body
	}
	if !injectOfficial {
		return relocated
	}
	expansionPrompt = DefaultClaudeOAuthExpansionPrompt(expansionPrompt)
	systemBlocks, blockErr := BuildClaudeOAuthSystemPromptBlocksJSON(relocated, expansionPrompt, blocksConfig)
	if blockErr != nil {
		systemBlocks, blockErr = BuildClaudeOAuthSystemPromptBlocksJSON(relocated, expansionPrompt, "")
	}
	if blockErr != nil {
		return relocated
	}
	out, ok := SetJSONRawBytes(relocated, "system", BuildJSONArrayRaw(systemBlocks))
	if !ok {
		return relocated
	}
	return out
}

// ClaudeCloakRequestEntrypoint resolves the effective billing/UA entrypoint for a
// request, defaulting to cli.
func ClaudeCloakRequestEntrypoint(body []byte, clientHeaders http.Header, userAgent ...string) string {
	billing := claudeCloakLeadingBillingRaw(body)
	if ep := ClaudeCloakExtractBillingTag(billing, "cc_entrypoint"); ep != "" {
		return ep
	}
	uas := []string{GetHeaderRaw(clientHeaders, "User-Agent")}
	uas = append(uas, userAgent...)
	for _, ua := range uas {
		if m := pikewayClaudeCloakUserAgentDetailsRe.FindStringSubmatch(strings.TrimSpace(ua)); len(m) >= 2 {
			if ep := strings.ToLower(strings.TrimSpace(m[1])); ep != "" {
				return ep
			}
		}
	}
	return claudeCloakEntrypointCLI
}

func prepareClaudeCloakBody(body []byte, modelID, targetURL string, isCountTokens bool, clientHeaders http.Header, options RequestOptions, uaVersion string) ([]byte, claudeCloakBodyFacts) {
	facts := claudeCloakBodyFacts{
		isHelper:   IsClaudeCloakMeasuredHelperRequest(clientHeaders, body, isCountTokens) || ClaudeCloakIsProbeOrHelper(body),
		isSubagent: ClaudeCloakIsSubagent(clientHeaders, body),
	}
	isNewPromptTurn := ClaudeCloakIsNewPromptTurn(body)
	cred := ClaudeCloakCredentialInput{ID: strconv.FormatInt(options.ProviderID, 10), AccountUUID: options.AccountUUID}
	identityBody := StripClaudeCloakFirstUserDateReminder(body)
	facts.sessionID = DeriveClaudeCloakSessionUUID(cred, clientHeaders, identityBody, identityBody, false)
	facts.promptID = DeriveClaudeCloakRequestPromptID(cred, clientHeaders, identityBody)

	pinKey := ClaudeCloakDatePinSessionKey(ClaudeCloakDatePinKeyInput{
		Headers:           clientHeaders,
		OriginalPayload:   body,
		TranslatedPayload: body,
		CallerScope:       options.CallerScope,
	})
	pinnedDate := ResolveClaudeCloakPinnedDate(claudeCloakSharedDatePins, pinKey, body, time.Now())

	if !options.CloakSystemPrepared && !strings.HasPrefix(claudeCloakLeadingBillingRaw(body), claudeCloakBillingMarkerPrefix) {
		if relocated, err := RelocateOAuthCallerSystem(body); err == nil {
			body = relocated
		}
	}
	body = StripClaudeCloakFirstUserDateReminder(body)
	body = InjectClaudeCloakCurrentDate(body, pinnedDate)
	body = wire.StripEmptyTextBlocks(body)
	body = ClaudeCloakEnsureModelFallbacks(body, modelID)

	facts.entrypoint = ClaudeCloakRequestEntrypoint(body, clientHeaders)
	promptIndex, turnIndex, omitTurnCounters := 0, 1, true
	if !isCountTokens && ClaudeCloakIsFirstPartyBaseURL(targetURL) && !facts.isSubagent && !facts.isHelper {
		store := options.turnCounters
		if store == nil {
			store = claudeCloakSharedTurnCounters
		}
		storeKey := ClaudeCloakCredentialScope(cred) + "\x00" + facts.sessionID
		promptIndex, turnIndex = store.next(storeKey, isNewPromptTurn, time.Now())
		omitTurnCounters = false
	}
	body = ApplyClaudeCloakBillingFields(body, ClaudeCloakBillingInput{
		BaseURL:            targetURL,
		Entrypoint:         facts.entrypoint,
		PromptID:           facts.promptID,
		PromptIndex:        promptIndex,
		TurnIndex:          turnIndex,
		IsSubagent:         facts.isSubagent,
		OmitTurnCounters:   omitTurnCounters,
		WriteTurnFields:    true,
		EnsureBillingBlock: !options.CloakSystemPrepared && !facts.isHelper,
	})
	body = UpsertClaudeCloakBillingPromptID(body, facts.promptID)
	body = setClaudeCloakMetadataSession(body, facts.sessionID, options.AccountUUID, uaVersion)
	if !isCountTokens {
		body = EnsureClaudeCloakSDKCLIEmptyTools(body, facts.entrypoint)
	}
	return OrderClaudeCloakTopLevelKeys(body), facts
}

func setClaudeCloakMetadataSession(body []byte, sessionID, accountUUID, uaVersion string) []byte {
	if sessionID == "" {
		return body
	}
	deviceID := ""
	if parsed := wire.ParseMetadataUserID(gjson.GetBytes(body, "metadata.user_id").String()); parsed != nil {
		deviceID = parsed.DeviceID
		if parsed.AccountUUID != "" {
			accountUUID = parsed.AccountUUID
		}
	}
	if deviceID == "" {
		sum := sha256.Sum256([]byte("claude-cloak-device\x00" + sessionID))
		deviceID = hex.EncodeToString(sum[:])
	}
	userID := FormatMetadataUserID(deviceID, accountUUID, sessionID, uaVersion)
	if !gjson.GetBytes(body, "metadata").IsObject() {
		if raw, ok := SetJSONValueBytes([]byte(`{}`), "user_id", userID); ok {
			if next, setOK := SetJSONRawBytes(body, "metadata", raw); setOK {
				return next
			}
		}
		return body
	}
	next, ok := SetJSONValueBytes(body, "metadata.user_id", userID)
	if !ok {
		return body
	}
	return next
}

func mergeClaudeCloakExtraBetas(baseBeta string, body []byte, modelID, targetURL string, clientHeaders http.Header, dropSet map[string]struct{}, isCountTokens bool, facts claudeCloakBodyFacts) string {
	clientBeta := GetHeaderRaw(clientHeaders, "anthropic-beta")
	extra := ComputeClaudeCloakExtraBetas(ClaudeCloakBetaInput{
		ModelID:         modelID,
		Body:            body,
		IncomingBeta:    baseBeta,
		ExtraBetas:      claudeCloakBetaTokens(clientBeta),
		BaseURL:         targetURL,
		Entrypoint:      facts.entrypoint,
		IncomingHeaders: clientHeaders,
		IsHelper:        facts.isHelper,
		IsCountTokens:   isCountTokens,
		OAuthToken:      true,
		IsSubagent:      facts.isSubagent,
		FilterSet:       dropSet,
	})
	merged := MergeAnthropicBeta(claudeCloakCleanTokens(baseBeta), extra)
	return NormalizeClaudeCloakBetaOrder(StripBetaTokensWithSet(merged, dropSet))
}

func applyClaudeCloakOfficialRequestHeaders(h http.Header, body []byte, targetURL string, clientHeaders http.Header, betaHeader string, isCountTokens, reqStream bool, facts claudeCloakBodyFacts) {
	ApplyClaudeCloakOfficialHeaders(h, ClaudeCloakHeaderInput{
		Body:                    body,
		BaseURL:                 targetURL,
		IncomingHeaders:         clientHeaders,
		Entrypoint:              facts.entrypoint,
		UserAgent:               GetHeaderRaw(h, "User-Agent"),
		BetaHeader:              betaHeader,
		ClientRequestID:         GetHeaderRaw(h, "x-client-request-id"),
		PromptID:                facts.promptID,
		IsCountTokens:           isCountTokens,
		IsHelper:                facts.isHelper,
		IsStream:                reqStream,
		IsSubagent:              facts.isSubagent,
		ConfirmedClaudeCode:     false,
		PreserveCallerTransport: true,
		ApplyWireCasing:         false,
	})
	SetClaudeCloakPromptIDHeader(h, facts.promptID)
}
