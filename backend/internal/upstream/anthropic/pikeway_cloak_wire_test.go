package anthropic

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// pikeway_cloak_wire_test.go exercises the live BuildRequest and
// BuildCountTokensRequest cloak wiring (body placement, date pins, IDs, billing,
// beta assembly, official headers, helper request IDs, and body replay).

func claudeCloakTestBuilderOptions(targetURL string, clientHeaders http.Header) RequestOptions {
	return RequestOptions{
		OAuth:         true,
		ProviderID:    73,
		AccountUUID:   "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
		ClientHeaders: clientHeaders,
		CallerScope:   ClaudeCloakDatePinCallerScope("downstream-key-1"),
		URL:           func() (string, error) { return targetURL, nil },
		FastMode: func(_ context.Context, b []byte, h http.Header) ([]byte, http.Header, error) {
			return b, h, nil
		},
		FilterSet:    func(context.Context) map[string]struct{} { return nil },
		BetaOverride: func() (string, bool) { return "", false },
		ApplyOverrides: func(h http.Header) {
			SetHeaderRaw(h, "User-Agent", "claude-cli/2.1.351 (external, cli)")
		},
	}
}

func topLevelKeysInOrder(t *testing.T, body []byte) []string {
	t.Helper()
	var keys []string
	gjson.ParseBytes(body).ForEach(func(k, _ gjson.Result) bool {
		keys = append(keys, k.String())
		return true
	})
	return keys
}

func jsonQuoteForTest(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	require.NoError(t, err)
	return string(b)
}

func TestPikewayCloakWireBuildersEndToEnd(t *testing.T) {
	sessionUUID := uuid.NewString()
	deviceHex := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	uidRaw, err := json.Marshal(map[string]string{
		"device_id": deviceHex, "account_uuid": "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", "session_id": sessionUUID,
	})
	require.NoError(t, err)
	userIDJSON, err := json.Marshal(string(uidRaw))
	require.NoError(t, err)

	for _, mode := range []string{"messages", "stream", "count_tokens"} {
		t.Run(mode, func(t *testing.T) {
			dateBlock := ClaudeCloakCurrentDateReminder("2026-11-03")
			input := `{"stream":` + map[string]string{"messages": "false", "stream": "true", "count_tokens": "false"}[mode] +
				`,"max_tokens":1024,"metadata":{"user_id":` + string(userIDJSON) + `},"system":"Caller project instructions",` +
				`"messages":[{"role":"user","content":[{"type":"text","text":` + jsonQuoteForTest(t, dateBlock) + `},{"type":"text","text":"First real question with enough characters"}]}],` +
				`"model":"claude-opus-5-5","thinking":{"type":"enabled","budget_tokens":2048}}`
			isCount := mode == "count_tokens"
			targetURL := ClaudeAPIURL
			if isCount {
				targetURL = ClaudeAPICountTokensURL
			}
			clientHeaders := http.Header{"User-Agent": {"claude-cli/2.1.351 (external, sdk-cli)"}}
			opts := claudeCloakTestBuilderOptions(targetURL, clientHeaders)
			var capturedBody []byte
			opts.Capture = func(req *http.Request, b []byte) { capturedBody = append([]byte(nil), b...) }

			var req *http.Request
			var wireBody []byte
			if isCount {
				req, wireBody, err = BuildCountTokensRequest(t.Context(), []byte(input), "tok", "oauth", "claude-opus-5-5", true, opts)
			} else {
				req, wireBody, err = BuildRequest(t.Context(), []byte(input), "tok", "oauth", "claude-opus-5-5", mode == "stream", true, opts)
			}
			require.NoError(t, err)
			require.Equal(t, wireBody, capturedBody)

			sent, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			require.Equal(t, wireBody, sent)
			replayRC, err := req.GetBody()
			require.NoError(t, err)
			replayed, err := io.ReadAll(replayRC)
			require.NoError(t, err)
			require.NoError(t, replayRC.Close())
			require.Equal(t, wireBody, replayed)
			require.Equal(t, int64(len(wireBody)), req.ContentLength)

			keys := topLevelKeysInOrder(t, wireBody)
			require.Equal(t, []string{"model", "messages"}, keys[:2])
			lastRank := -1
			rankOf := func(k string) int {
				switch k {
				case "model":
					return 0
				case "messages":
					return 1
				case "system":
					return 2
				case "tools":
					return 3
				case "metadata":
					return 4
				case "max_tokens":
					return 5
				case "thinking":
					return 6
				case "context_management":
					return 7
				case "output_config":
					return 8
				case "stream":
					return 10
				default:
					return 9
				}
			}
			for _, k := range keys {
				r := rankOf(k)
				require.GreaterOrEqual(t, r, lastRank, "top-level keys out of canonical order: %v", keys)
				lastRank = r
			}
			if isCount {
				require.NotContains(t, keys, "max_tokens")
				require.NotContains(t, keys, "stream")
			}

			firstUserText := ClaudeCloakFirstUserMessageText(wireBody)
			require.Equal(t, "First real question with enough characters", firstUserText)
			require.Equal(t, 1, bytes.Count(wireBody, []byte("Today's date is 2026-11-03.")), "exactly one pinned currentDate reminder")

			billingBlock := gjson.GetBytes(wireBody, "system.0.text").String()
			expectedFP := ComputeClaudeBillingTextFingerprint(firstUserText, "2.1.351")
			require.Contains(t, billingBlock, "cc_version=2.1.351."+expectedFP)

			uid := gjson.GetBytes(wireBody, "metadata.user_id").String()
			sessionID := gjson.Get(uid, "session_id").String()
			parsedSession, err := uuid.Parse(sessionID)
			require.NoError(t, err)
			require.Equal(t, uuid.Version(4), parsedSession.Version())
			require.Equal(t, sessionID, GetHeaderRaw(req.Header, "X-Claude-Code-Session-Id"))
			require.NotEqual(t, sessionUUID, sessionID, "unconfirmed caller session UUID is derived and credential-scoped")

			promptHeader := GetHeaderRaw(req.Header, "x-claude-code-prompt-id")
			require.True(t, ClaudeCloakIsValidPromptID(promptHeader))
			require.Equal(t, promptHeader, ClaudeCloakExtractBillingTag(billingBlock, "cc_prompt_id"))
			require.NotContains(t, billingBlock, "cch=00000")
			require.Equal(t, "sdk", ClaudeCloakExtractBillingTag(billingBlock, "cc_turn_origin"), "entrypoint derived from billing cc_entrypoint default or sdk-cli")

			require.Equal(t, "system", gjson.GetBytes(wireBody, "messages.1.role").String())
			require.Contains(t, GetHeaderRaw(req.Header, "User-Agent"), "(external, sdk-cli)")
			require.Contains(t, gjson.GetBytes(wireBody, "messages.1.content.0.text").String(), "Caller project instructions")
			require.False(t, containsSystemText(wireBody, "Caller project instructions"))

			betaHeader := GetHeaderRaw(req.Header, "anthropic-beta")
			require.Equal(t, NormalizeClaudeCloakBetaOrder(betaHeader), betaHeader)
			if isCount {
				require.False(t, gjson.GetBytes(wireBody, "fallbacks").Exists(), "count baseline omits fallback betas so sanitizer removes fallbacks")
				require.True(t, ContainsBetaToken(betaHeader, claudeCloakBetaTokenCounting))
			} else {
				require.True(t, ContainsBetaToken(betaHeader, claudeCloakBetaServerSideFallback))
				require.True(t, ContainsBetaToken(betaHeader, claudeCloakBetaFallbackCredit))
				require.True(t, gjson.GetBytes(wireBody, "fallbacks").Exists(), "fallbacks must survive when fallback beta is present")
			}

			require.Equal(t, "cli", GetHeaderRaw(req.Header, "X-App"))
			require.Equal(t, DefaultHeaders["X-Stainless-Package-Version"], GetHeaderRaw(req.Header, "X-Stainless-Package-Version"))
			require.NotEqual(t, "0.112.1", GetHeaderRaw(req.Header, "X-Stainless-Package-Version"))
			require.Equal(t, "true", GetHeaderRaw(req.Header, "Anthropic-Dangerous-Direct-Browser-Access"))
		})
	}
}

func containsSystemText(body []byte, want string) bool {
	found := false
	gjson.GetBytes(body, "system").ForEach(func(_, v gjson.Result) bool {
		if v.Get("text").String() == want || v.String() == want {
			found = true
			return false
		}
		return true
	})
	return found
}

func TestPikewayCloakWireSDKCLIEmptyToolsAndBetaPolicy(t *testing.T) {
	raw := []byte(`{"model":"claude-sonnet-5","metadata":{"user_id":"u"},"system":[{"type":"text","text":"sys"}],"messages":[{"role":"user","content":"hi"}]}`)
	norm := NormalizeClaudeOAuthRequestBody(raw, ClaudeOAuthNormalizeOptions{Entrypoint: "sdk-cli"})
	keys := topLevelKeysInOrder(t, norm)
	idxOf := func(name string) int {
		for i, k := range keys {
			if k == name {
				return i
			}
		}
		return -1
	}
	require.GreaterOrEqual(t, idxOf("tools"), 0)
	require.Equal(t, idxOf("system")+1, idxOf("tools"), "sdk-cli empty tools must sit right after system at fill time")
	require.Equal(t, idxOf("metadata"), idxOf("tools")+1, "sdk-cli empty tools must sit right before metadata")

	toolsBody := []byte(`{"model":"claude-sonnet-5","messages":[{"role":"user","content":"hi"}],"tools":[{"name":"search","input_schema":{"type":"object"},"allowed_callers":["model"]}]}`)
	opts := claudeCloakTestBuilderOptions("https://api.anthropic.com/v1/messages?beta=true", http.Header{
		"User-Agent":     {"claude-cli/2.1.351 (external, cli)"},
		"Anthropic-Beta": {"advanced-tool-use-2025-11-20"},
	})
	opts.FilterSet = func(context.Context) map[string]struct{} {
		return map[string]struct{}{claudeCloakBetaAdvancedToolUse: {}, claudeCloakBetaMidConvToolChanges: {}}
	}
	req, _, err := BuildRequest(t.Context(), toolsBody, "tok", "oauth", "claude-sonnet-5", false, true, opts)
	require.NoError(t, err)
	betaHeader := GetHeaderRaw(req.Header, "anthropic-beta")
	require.False(t, ContainsBetaToken(betaHeader, claudeCloakBetaAdvancedToolUse), "group drop wins over ExtraBetas")
	require.False(t, ContainsBetaToken(betaHeader, claudeCloakBetaMidConvToolChanges), "group drop wins over ExtraBetas")
	require.Equal(t, NormalizeClaudeCloakBetaOrder(betaHeader), betaHeader)

	overrideOpts := claudeCloakTestBuilderOptions("https://api.anthropic.com/v1/messages?beta=true", nil)
	overrideBeta := "claude-code-20250219,oauth-2025-04-20"
	overrideOpts.BetaOverride = func() (string, bool) { return overrideBeta, true }
	overrideOpts.ApplyOverrides = func(h http.Header) {
		SetHeaderRaw(h, "User-Agent", "claude-cli/2.1.351 (external, cli)")
		SetHeaderRaw(h, "anthropic-beta", overrideBeta)
	}
	overrideReq, _, err := BuildRequest(t.Context(), toolsBody, "tok", "oauth", "claude-sonnet-5", false, true, overrideOpts)
	require.NoError(t, err)
	require.Equal(t, overrideBeta, GetHeaderRaw(overrideReq.Header, "anthropic-beta"), "provider BetaOverride is not bypassed by ExtraBetas")
}

func TestPikewayCloakWireDatePinCallerAndOpenCodeIsolation(t *testing.T) {
	sess := uuid.NewString()
	callWireDate := func(t *testing.T, headers http.Header, scope, callerDate string) string {
		t.Helper()
		body := `{"model":"claude-sonnet-5","system":"caller","messages":[{"role":"user","content":[{"type":"text","text":` +
			jsonQuoteForTest(t, ClaudeCloakCurrentDateReminder(callerDate)) + `},{"type":"text","text":"pin question"}]}]}`
		h := headers.Clone()
		if h == nil {
			h = make(http.Header)
		}
		h.Set("X-Claude-Code-Session-Id", sess)
		opts := claudeCloakTestBuilderOptions("https://api.anthropic.com/v1/messages?beta=true", h)
		opts.CallerScope = scope
		_, wireBody, err := BuildRequest(t.Context(), []byte(body), "tok", "oauth", "claude-sonnet-5", false, true, opts)
		require.NoError(t, err)
		firstContent := gjson.GetBytes(wireBody, "messages.0.content").Array()
		require.NotEmpty(t, firstContent)
		return firstContent[0].Get("text").String()
	}

	scopeA := ClaudeCloakDatePinCallerScope("caller-A-" + sess)
	scopeB := ClaudeCloakDatePinCallerScope("caller-B-" + sess)
	remA := callWireDate(t, nil, scopeA, "2026-12-10")
	remB := callWireDate(t, nil, scopeB, "2026-12-11")
	require.Contains(t, remA, "Today's date is 2026-12-10.")
	require.Contains(t, remB, "Today's date is 2026-12-11.", "different caller scopes pin independently")
	remA2 := callWireDate(t, nil, scopeA, "2026-12-12")
	require.Contains(t, remA2, "Today's date is 2026-12-10.", "later caller date cannot re-anchor an existing pin")

	childHeaders := func(child string) http.Header {
		return http.Header{
			"X-Opencode-Session-Id":    {child},
			"X-Session-Id":             {"parent-session-" + sess},
			"X-Claude-Code-Session-Id": {sess},
		}
	}
	scopeOC := ClaudeCloakDatePinCallerScope("opencode-" + sess)
	childA := callWireDate(t, childHeaders("child-A-"+sess), scopeOC, "2026-12-13")
	childB := callWireDate(t, childHeaders("child-B-"+sess), scopeOC, "2026-12-14")
	require.Contains(t, childA, "Today's date is 2026-12-13.")
	require.Contains(t, childB, "Today's date is 2026-12-14.", "OpenCode child sessions pin dates independently")
}

func TestPikewayCloakWireHelperRequestIDAndNativeBoundary(t *testing.T) {
	probeBody := []byte(`{"model":"claude-haiku-4-5","max_tokens":1,"messages":[{"role":"user","content":"probe"}]}`)
	for _, tc := range []struct {
		name      string
		url       string
		body      []byte
		wantReqID bool
	}{
		{"custom helper strips synthesized ID", "https://relay.example.com/v1/messages", probeBody, false},
		{"first-party helper attaches ID", ClaudeAPIURL, probeBody, true},
		{"custom non-helper keeps mimic ID", "https://relay.example.com/v1/messages", []byte(`{"model":"claude-sonnet-5","max_tokens":32,"messages":[{"role":"user","content":"hello"}]}`), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := claudeCloakTestBuilderOptions(tc.url, nil)
			req, _, err := BuildRequest(t.Context(), tc.body, "tok", "oauth", "claude-sonnet-5", false, true, opts)
			require.NoError(t, err)
			gotID := GetHeaderRaw(req.Header, "x-client-request-id")
			require.Equal(t, tc.wantReqID, gotID != "", "x-client-request-id presence mismatch: %q", gotID)
		})
	}

	// Non-firstParty helper preserves an explicit caller-supplied request ID.
	callerID := "66666666-7777-4888-8999-aaaaaaaaaaaa"
	callerOpts := claudeCloakTestBuilderOptions("https://relay.example.com/v1/messages", http.Header{"X-Client-Request-Id": {callerID}})
	callerReq, _, err := BuildRequest(t.Context(), probeBody, "tok", "oauth", "claude-haiku-4-5", false, true, callerOpts)
	require.NoError(t, err)
	require.Equal(t, callerID, GetHeaderRaw(callerReq.Header, "x-client-request-id"))

	// Confirmed native Claude Code bypasses every cloak body mutation.
	nativeSession := uuid.NewString()
	nativeUID, err := json.Marshal(FormatMetadataUserID("fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210", "", nativeSession, CLIVersion()))
	require.NoError(t, err)
	nativeBody := []byte(`{"model":"claude-sonnet-5","system":[{"type":"text","text":"native sys"}],"metadata":{"user_id":` + string(nativeUID) + `},"messages":[{"role":"user","content":"native question"}]}`)
	nativeOpts := claudeCloakTestBuilderOptions(ClaudeAPIURL, http.Header{
		"User-Agent":               {"claude-cli/" + CLIVersion() + " (external, cli)"},
		"X-Claude-Code-Session-Id": {nativeSession},
	})
	nativeReq, nativeWire, err := BuildRequest(t.Context(), nativeBody, "tok", "oauth", "claude-sonnet-5", false, false, nativeOpts)
	require.NoError(t, err)
	require.False(t, bytes.Contains(nativeWire, []byte("# currentDate")), "native Claude Code never receives injected currentDate")
	require.Equal(t, nativeSession, gjson.Get(gjson.GetBytes(nativeWire, "metadata.user_id").String(), "session_id").String())
	require.Equal(t, nativeSession, GetHeaderRaw(nativeReq.Header, "X-Claude-Code-Session-Id"))
	require.Equal(t, `native sys`, gjson.GetBytes(nativeWire, "system.0.text").String())
	require.Empty(t, GetHeaderRaw(nativeReq.Header, "x-client-request-id"), "native non-helper request ID behavior preserved")
}

func TestPikewayCloakTitle280HelperLiveRecognition(t *testing.T) {
	titleBody := pikewayTitle280Payload()
	titleHeaders := pikewayHelperHeaders(pikewayTitle280Beta())
	require.True(t, IsClaudeCloakTitle280HelperBody(titleBody))
	require.True(t, ClaudeCloakIsProbeOrHelper(titleBody), "Title280 body is wired into probe/helper beta and header classification")
	require.True(t, IsClaudeCloakMeasuredHelperRequest(titleHeaders, titleBody, false))
	require.False(t, IsClaudeCloakMeasuredHelperRequest(titleHeaders, titleBody, true), "countTokens never matches measured helper profile")
}

func TestClaudeCloakTurnCounterStoreProgressionTTLAndBound(t *testing.T) {
	store := newClaudeCloakTurnCounterStore(4, time.Minute)
	t0 := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	keyA := "id:provider-a\x00sess-a"
	pi, ti := store.next(keyA, true, t0)
	require.Equal(t, [2]int{0, 1}, [2]int{pi, ti})
	pi, ti = store.next(keyA, false, t0.Add(time.Second))
	require.Equal(t, [2]int{0, 2}, [2]int{pi, ti})
	pi, ti = store.next(keyA, true, t0.Add(2*time.Second))
	require.Equal(t, [2]int{1, 1}, [2]int{pi, ti})

	pi, ti = store.next("id:provider-b\x00sess-a", true, t0)
	require.Equal(t, [2]int{0, 1}, [2]int{pi, ti}, "different credential scope does not share counters")
	pi, ti = store.next(keyA, false, t0.Add(2*time.Minute))
	require.Equal(t, [2]int{0, 1}, [2]int{pi, ti}, "expired idle entry resets counters after TTL")

	bounded := newClaudeCloakTurnCounterStore(4, time.Minute)
	for i := range 20 {
		bounded.next("id:provider-a\x00sess-"+strconv.Itoa(i), true, t0)
	}
	bounded.mu.Lock()
	size := len(bounded.entries)
	bounded.mu.Unlock()
	require.LessOrEqual(t, size, 4, "store never exceeds configured maxEntries")
	require.Positive(t, size)
}

func TestClaudeCloakTurnCounterStoreConcurrentParallelIsolated(t *testing.T) {
	for range 3 {
		t.Run("isolated", func(t *testing.T) {
			t.Parallel()
			store := newClaudeCloakTurnCounterStore(32, time.Minute)
			now := time.Now()
			var wg sync.WaitGroup
			for range 8 {
				wg.Go(func() {
					for range 10 {
						pi, ti := store.next("id:provider-a\x00shared-session", true, now)
						require.Positive(t, ti)
						require.GreaterOrEqual(t, pi, 0)
					}
				})
			}
			wg.Wait()
			pi, _ := store.next("id:provider-a\x00shared-session", true, now)
			require.Equal(t, 80, pi, "80 prior atomic new-prompt increments leave last stored index at 79, so next is 80")
		})
	}
}

func TestPikewayCloakWireTurnCountersEndToEnd(t *testing.T) {
	const billingSys = `[{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.351.000; cc_entrypoint=cli;"},{"type":"text","text":"You are Claude Code, Anthropic's official CLI for Claude."}]`
	store := newClaudeCloakTurnCounterStore(64, 30*time.Minute)
	affinity := "turn-counter-" + uuid.NewString()
	headers := http.Header{"User-Agent": {"pi/0.51.0"}, "X-Session-Affinity": {affinity}}

	runMain := func(t *testing.T, targetURL, messagesJSON string, stream bool, extraHeaders http.Header) ([]byte, http.Header) {
		t.Helper()
		body := `{"model":"claude-sonnet-5","max_tokens":1024,"system":` + billingSys + `,"messages":` + messagesJSON + `}`
		if stream {
			body = strings.TrimSuffix(body, "}") + `,"stream":true}`
		}
		h := headers.Clone()
		maps.Copy(h, extraHeaders)
		opts := claudeCloakTestBuilderOptions(targetURL, h)
		opts.CloakSystemPrepared = true
		opts.turnCounters = store
		req, wireBody, err := BuildRequest(t.Context(), []byte(body), "tok", "oauth", "claude-sonnet-5", stream, true, opts)
		require.NoError(t, err)
		return wireBody, req.Header
	}

	assertCounters := func(t *testing.T, wireBody []byte, h http.Header, wantPI, wantTI int) (string, string) {
		t.Helper()
		billing := gjson.GetBytes(wireBody, "system.0.text").String()
		require.Equal(t, strconv.Itoa(wantPI), ClaudeCloakExtractBillingTag(billing, "cc_prompt_index"), "cc_prompt_index mismatch")
		require.Equal(t, strconv.Itoa(wantTI), ClaudeCloakExtractBillingTag(billing, "cc_turn_index"), "cc_turn_index mismatch")
		origin := ClaudeCloakExtractBillingTag(billing, "cc_turn_origin")
		require.Contains(t, []string{"human", "sdk"}, origin)
		require.NotContains(t, billing, "cch=", "turn counters must never fabricate a cch signature")
		promptID := ClaudeCloakExtractBillingTag(billing, "cc_prompt_id")
		require.True(t, ClaudeCloakIsValidPromptID(promptID))
		require.Equal(t, promptID, GetHeaderRaw(h, "x-claude-code-prompt-id"))
		sessionID := gjson.Get(gjson.GetBytes(wireBody, "metadata.user_id").String(), "session_id").String()
		require.Equal(t, sessionID, GetHeaderRaw(h, "X-Claude-Code-Session-Id"))
		return promptID, sessionID
	}

	m1 := `[{"role":"user","content":"Question one alpha beta gamma"}]`
	w1, h1 := runMain(t, ClaudeAPIURL, m1, false, nil)
	pid1, sid1 := assertCounters(t, w1, h1, 0, 1)

	m2 := `[{"role":"user","content":"Question one alpha beta gamma"},{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"Read","input":{}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"ok"}]}]`
	w2, h2 := runMain(t, ClaudeAPIURL, m2, false, nil)
	pid2, sid2 := assertCounters(t, w2, h2, 0, 2)

	m2b := strings.TrimSuffix(m2, "]") + `,{"role":"assistant","content":[{"type":"tool_use","id":"toolu_2","name":"Read","input":{}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_2","content":"ok"}]}]`
	w2b, h2b := runMain(t, ClaudeAPIURL, m2b, true, nil)
	_, sid2b := assertCounters(t, w2b, h2b, 0, 3)

	m3 := strings.TrimSuffix(m2b, "]") + `,{"role":"assistant","content":"done"},{"role":"user","content":"Question two delta epsilon"}]`
	w3, h3 := runMain(t, ClaudeAPIURL, m3, false, nil)
	pid3, sid3 := assertCounters(t, w3, h3, 1, 1)
	require.Equal(t, pid1, pid2)
	require.Equal(t, pid1, pid3)
	require.Equal(t, sid1, sid2)
	require.Equal(t, sid1, sid2b)
	require.Equal(t, sid1, sid3)

	// Excluded paths omit counters on the wire and never advance the session store.
	countOpts := claudeCloakTestBuilderOptions(ClaudeAPICountTokensURL, headers)
	countOpts.CloakSystemPrepared = true
	countOpts.turnCounters = store
	countReq, countWire, err := BuildCountTokensRequest(t.Context(), []byte(`{"model":"claude-sonnet-5","system":`+billingSys+`,"messages":`+m3+`}`), "tok", "oauth", "claude-sonnet-5", true, countOpts)
	require.NoError(t, err)
	require.NotNil(t, countReq)
	countBilling := gjson.GetBytes(countWire, "system.0.text").String()
	require.Empty(t, ClaudeCloakExtractBillingTag(countBilling, "cc_prompt_index"))
	require.Empty(t, ClaudeCloakExtractBillingTag(countBilling, "cc_turn_index"))

	nonFirstW, _ := runMain(t, "https://relay.example.com/v1/messages", m3, false, nil)
	nonFirstBilling := gjson.GetBytes(nonFirstW, "system.0.text").String()
	require.Empty(t, ClaudeCloakExtractBillingTag(nonFirstBilling, "cc_prompt_index"))
	require.Empty(t, ClaudeCloakExtractBillingTag(nonFirstBilling, "cc_turn_index"))

	subW, _ := runMain(t, ClaudeAPIURL, m3, false, http.Header{"X-Claude-Code-Agent-Id": {"agent-child-1"}})
	subBilling := gjson.GetBytes(subW, "system.0.text").String()
	require.Empty(t, ClaudeCloakExtractBillingTag(subBilling, "cc_prompt_index"))
	require.Empty(t, ClaudeCloakExtractBillingTag(subBilling, "cc_turn_index"))

	m4 := strings.TrimSuffix(m3, "]") + `,{"role":"assistant","content":"answer 2"},{"role":"user","content":"Question three gamma zeta"}]`
	w4, _ := runMain(t, ClaudeAPIURL, m4, false, nil)
	b4 := gjson.GetBytes(w4, "system.0.text").String()
	require.Equal(t, "2", ClaudeCloakExtractBillingTag(b4, "cc_prompt_index"))
	require.Equal(t, "1", ClaudeCloakExtractBillingTag(b4, "cc_turn_index"))

	// A second isolated store instance does not observe this session's counters.
	otherStore := newClaudeCloakTurnCounterStore(64, 30*time.Minute)
	otherOpts := claudeCloakTestBuilderOptions(ClaudeAPIURL, headers)
	otherOpts.CloakSystemPrepared = true
	otherOpts.turnCounters = otherStore
	_, otherWire, err := BuildRequest(t.Context(), []byte(`{"model":"claude-sonnet-5","max_tokens":32,"system":`+billingSys+`,"messages":`+m1+`}`), "tok", "oauth", "claude-sonnet-5", false, true, otherOpts)
	require.NoError(t, err)
	require.Equal(t, "0", ClaudeCloakExtractBillingTag(gjson.GetBytes(otherWire, "system.0.text").String(), "cc_prompt_index"))
	require.Equal(t, "1", ClaudeCloakExtractBillingTag(gjson.GetBytes(otherWire, "system.0.text").String(), "cc_turn_index"))
}
