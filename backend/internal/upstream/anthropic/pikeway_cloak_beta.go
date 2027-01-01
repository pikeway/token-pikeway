package anthropic

import (
	"bytes"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/tidwall/gjson"
)

// pikeway_cloak_beta.go computes Claude Code first-party beta tokens and slots.
// The rules combine the refused header/test-header portions of CLIProxyAPI
// 280b96acea, ed751ea08a, 779bf317e0, bd584a7523, f7c738dad3, b4e7dbd2c9,
// 704d76b3bd, and 1fb379b7f7 with the 53e6d28dfe canonical slot for
// tool-provenance. Functions are pure over their inputs and apply FilterSet last.

const (
	claudeCloakBetaCode               = "claude-code-20250219"
	claudeCloakBetaOAuth              = "oauth-2025-04-20"
	claudeCloakBetaContext1M          = "context-1m-2025-08-07"
	claudeCloakBetaInterleaved        = "interleaved-thinking-2025-05-14"
	claudeCloakBetaRedactThinking     = "redact-thinking-2026-02-12"
	claudeCloakBetaContextManagement  = "context-management-2025-06-27"
	claudeCloakBetaPromptCacheScope   = "prompt-caching-scope-2026-01-05"
	claudeCloakBetaMidConvSystem      = "mid-conversation-system-2026-04-07"
	claudeCloakBetaPerTurnControl     = "per-turn-control-2026-07-01"
	claudeCloakBetaTiming             = "timing-2026-09-09"
	claudeCloakBetaMidConvToolChanges = "mid-conversation-tool-changes-2026-07-01"
	claudeCloakBetaInlineTools        = "inline-tools-2026-09-15"
	claudeCloakBetaAdvisor            = "advisor-tool-2026-03-01"
	claudeCloakBetaToolProvenance     = "tool-provenance-2026-10-26"
	claudeCloakBetaThinkingTokenCount = "thinking-token-count-2026-05-13"
	claudeCloakBetaAdvancedToolUse    = "advanced-tool-use-2025-11-20"
	claudeCloakBetaClearAt            = "mid-conversation-system-clear-at-2026-08-21"
	claudeCloakBetaEffort             = "effort-2025-11-24"
	claudeCloakBetaDangerousToolUse   = "dangerous-tool-use-2026-09-03"
	claudeCloakBetaServerSideFallback = "server-side-fallback-2026-06-01"
	claudeCloakBetaFallbackCredit     = "fallback-credit-2026-06-01"
	claudeCloakBetaStructuredOutputs  = "structured-outputs-2025-12-15"
	claudeCloakBetaThinkingBinding    = "thinking-binding-controls-2026-08-01"
	claudeCloakBetaThinkingUpdates    = "thinking-display-updates-2026-08-18"
	claudeCloakBetaThinkingResumption = "thinking-resumption-2026-07-17"
	claudeCloakBetaFastMode           = "fast-mode-2026-02-01"
	claudeCloakBetaAFKMode            = "afk-mode-2026-01-31"
	claudeCloakBetaExtendedCacheTTL   = "extended-cache-ttl-2025-04-11"
	claudeCloakBetaPromptCacheEvict   = "prompt-caching-evict-2026-05-12"
	claudeCloakBetaCacheDiagnosis     = "cache-diagnosis-2026-04-07"
	claudeCloakBetaMessageThreads     = "message-threads-2026-08-12"
	claudeCloakBetaTokenCounting      = "token-counting-2024-11-01"

	claudeCloakEntrypointCLI    = "cli"
	claudeCloakEntrypointSDKCLI = "sdk-cli"
)

var (
	// ClaudeCloakBetaOrder is the canonical relative wire order of known
	// first-party Claude Code betas. Callers treat the shared slice as read-only.
	ClaudeCloakBetaOrder = []string{
		claudeCloakBetaCode,
		claudeCloakBetaOAuth,
		claudeCloakBetaContext1M,
		claudeCloakBetaInterleaved,
		claudeCloakBetaRedactThinking,
		claudeCloakBetaContextManagement,
		claudeCloakBetaPromptCacheScope,
		claudeCloakBetaMidConvSystem,
		claudeCloakBetaPerTurnControl,
		claudeCloakBetaTiming,
		claudeCloakBetaMidConvToolChanges,
		claudeCloakBetaInlineTools,
		claudeCloakBetaAdvisor,
		claudeCloakBetaToolProvenance,
		claudeCloakBetaThinkingTokenCount,
		claudeCloakBetaAdvancedToolUse,
		claudeCloakBetaClearAt,
		claudeCloakBetaEffort,
		claudeCloakBetaDangerousToolUse,
		claudeCloakBetaServerSideFallback,
		claudeCloakBetaFallbackCredit,
		claudeCloakBetaStructuredOutputs,
		claudeCloakBetaThinkingBinding,
		claudeCloakBetaThinkingUpdates,
		claudeCloakBetaThinkingResumption,
		claudeCloakBetaFastMode,
		claudeCloakBetaAFKMode,
		claudeCloakBetaExtendedCacheTTL,
		claudeCloakBetaPromptCacheEvict,
		claudeCloakBetaCacheDiagnosis,
		claudeCloakBetaMessageThreads,
	}

	claudeCloakManagedBetaSet = func() map[string]struct{} {
		tokens := append([]string{
			claudeCloakBetaTokenCounting,
			claudeCloakBetaOAuth,
			claudeCloakBetaCode,
			claudeCloakBetaContext1M,
			claudeCloakBetaFastMode,
		}, ClaudeCloakBetaOrder...)
		return BuildBetaTokenSet(tokens)
	}()

	claudeCloakPassthroughFirstPartyBetas = map[string]bool{
		claudeCloakBetaPromptCacheScope: true,
		claudeCloakBetaToolProvenance:   true,
		claudeCloakBetaClearAt:          true,
		claudeCloakBetaThinkingBinding:  true,
		claudeCloakBetaCacheDiagnosis:   true,
	}

	claudeCloakLegacySystemReminderModels = map[string]struct{}{
		"claude-3-5-haiku-20241022":  {},
		"claude-3-5-haiku-latest":    {},
		"claude-3-7-sonnet-20250219": {},
		"claude-3-7-sonnet-latest":   {},
		"claude-haiku-4-5":           {},
		"claude-haiku-4-5-20251001":  {},
		"claude-opus-4":              {},
		"claude-opus-4-20250514":     {},
		"claude-opus-4-1":            {},
		"claude-opus-4-1-20250805":   {},
		"claude-opus-4-5":            {},
		"claude-opus-4-5-20251101":   {},
		"claude-opus-4-6":            {},
		"claude-opus-4-7":            {},
		"claude-sonnet-4":            {},
		"claude-sonnet-4-20250514":   {},
		"claude-sonnet-4-5":          {},
		"claude-sonnet-4-5-20250929": {},
		"claude-sonnet-4-6":          {},
	}
)

// ClaudeCloakBetaInput carries request facts used by the pure beta selectors.
// Empty ModelID falls back to body.model and empty Entrypoint defaults to cli.
// FilterSet is applied last after all derived, caller, and extra tokens merge.
type ClaudeCloakBetaInput struct {
	ModelID                   string
	Body                      []byte
	IncomingBeta              string
	ExtraBetas                []string
	BaseURL                   string
	Entrypoint                string
	IncomingHeaders           http.Header
	IsHelper                  bool
	IsCountTokens             bool
	OAuthToken                bool
	ConfirmedClaudeCode       bool
	Cloak                     bool
	PreserveCallerBetas       bool
	Uncloak                   bool
	ExplicitNever             bool
	IsSubagent                bool
	OmitProxyExtendedCacheTTL bool
	StripBetas                []string
	AppendBetas               []string
	FilterSet                 map[string]struct{}
}

// ComputeClaudeCloakExtraBetas returns official per-request capability betas
// that are absent from input.IncomingBeta and input.FilterSet, in wire order.
// Callers merge the result onto an existing anthropic-beta selection with
// MergeAnthropicBeta or MergeAnthropicBetaDropping when final filtering belongs
// to the outer builder.
func ComputeClaudeCloakExtraBetas(input ClaudeCloakBetaInput) string {
	body, model := claudeCloakBetaBodyModel(input)
	var baseline string
	if input.IsCountTokens {
		baseline = claudeCloakCountTokensBetas(input.OAuthToken)
	} else {
		requested := claudeCloakRequestedSet(input.IncomingBeta, input.ExtraBetas)
		baseline = claudeCloakCLIBetas(body, model, requested, input.OAuthToken, claudeCloakEntrypoint(input.Entrypoint))
	}
	existing := BuildBetaTokenSet(claudeCloakBetaTokens(input.IncomingBeta))
	var extra []string
	seen := make(map[string]struct{}, 16)
	for _, token := range claudeCloakBetaTokens(baseline) {
		if _, ok := existing[token]; ok {
			continue
		}
		if _, drop := input.FilterSet[token]; drop {
			continue
		}
		if _, dup := seen[token]; dup {
			continue
		}
		seen[token] = struct{}{}
		extra = append(extra, token)
	}
	return strings.Join(extra, ",")
}

// ComputeClaudeCloakFinalBeta assembles a complete anthropic-beta value using
// the official per-request baseline, confirmed passthrough first-party
// restoration, caller-owned preservation, thread capability retention, and
// per-request gates, applying input.FilterSet last. An empty result means the
// header should be omitted.
func ComputeClaudeCloakFinalBeta(input ClaudeCloakBetaInput) string {
	body, model := claudeCloakBetaBodyModel(input)
	incoming := strings.TrimSpace(input.IncomingBeta)
	countTokens := input.IsCountTokens
	isAnthropicBase := ClaudeCloakIsFirstPartyBaseURL(input.BaseURL)
	preserveCaller := input.PreserveCallerBetas
	entrypoint := claudeCloakEntrypoint(input.Entrypoint)
	requested := claudeCloakRequestedSet(incoming, input.ExtraBetas)
	advisorNeeded := requested[claudeCloakBetaAdvisor] || claudeCloakBodyHasAdvisorTool(body)
	extraTokens := claudeCloakCleanTokenList(input.ExtraBetas)
	preserveThread := !countTokens && (incoming != "" || len(extraTokens) > 0) && gjson.GetBytes(body, "thread").IsObject()

	base := incoming
	if !preserveCaller {
		base = claudeCloakCLIBetas(body, model, requested, input.OAuthToken, entrypoint)
		if countTokens {
			base = claudeCloakCountTokensBetas(input.OAuthToken)
			if advisorNeeded {
				base = ClaudeCloakInsertBetaCanonical(base, claudeCloakBetaAdvisor)
			}
		}
	}

	passthroughMerged := false
	includeExtendedTTL := false
	if input.ConfirmedClaudeCode && incoming != "" && !preserveCaller {
		base = incoming
		if advisorNeeded {
			base = ClaudeCloakInsertBetaCanonical(base, claudeCloakBetaAdvisor)
		}
		isProbeOrHelper := claudeCloakIsProbeOrHelperBody(body)
		willMergeFirstParty := isAnthropicBase && !countTokens && !input.IsHelper && !input.Uncloak && !input.ExplicitNever &&
			!isProbeOrHelper && (input.Cloak || input.OAuthToken)
		if input.OAuthToken {
			if countTokens {
				base = claudeCloakWithCountTokensOAuthBeta(base)
			} else {
				isSubagent := input.IsSubagent || claudeCloakIsSubagent(input.IncomingHeaders, body)
				subagent1h := isSubagent && claudeCloakSubagentRequests1h(input.IncomingHeaders, body)
				includeExtendedTTL = !input.IsHelper && (!isSubagent || subagent1h) && !isProbeOrHelper
				base = claudeCloakWithOAuthCredentialBetas(base, includeExtendedTTL && !willMergeFirstParty)
			}
		}
		if willMergeFirstParty {
			ptEntrypoint := claudeCloakPassthroughEntrypoint(body, input.IncomingHeaders)
			ptBaseline := claudeCloakCLIBetas(body, model, requested, input.OAuthToken, ptEntrypoint)
			base = ClaudeCloakMergePassthroughFirstPartyBetas(base, ptBaseline, includeExtendedTTL)
			passthroughMerged = true
		}
	} else if preserveCaller && input.OAuthToken {
		if countTokens {
			base = claudeCloakWithCountTokensOAuthBeta(base)
		} else {
			base = claudeCloakWithOAuthCredentialBetas(base, false)
		}
	}

	if preserveCaller && advisorNeeded {
		base = ClaudeCloakInsertBetaCanonical(base, claudeCloakBetaAdvisor)
	}
	if !claudeCloakRequestSupportsEffort(body, model) && !preserveThread {
		base = claudeCloakWithoutBetas(base, claudeCloakBetaEffort)
	}

	base = claudeCloakMergeCallerTokens(base, incoming, extraTokens, body, input.ConfirmedClaudeCode, isAnthropicBase, preserveCaller)
	if preserveThread {
		base = claudeCloakThreadBetaHeader(base, incoming, extraTokens, input, advisorNeeded, passthroughMerged)
	}
	base = claudeCloakGateBetas(base, input, body, model, countTokens, preserveThread)

	emitted := strings.TrimSpace(base)
	if len(input.StripBetas) > 0 {
		emitted = claudeCloakWithoutBetas(emitted, input.StripBetas...)
	}
	for _, token := range input.AppendBetas {
		emitted = claudeCloakAppendBeta(emitted, token)
	}
	if len(input.FilterSet) > 0 {
		emitted = StripBetaTokensWithSet(emitted, input.FilterSet)
	}
	return claudeCloakDedupeBetas(emitted)
}

// ClaudeCloakIsManagedBeta reports whether beta is one of the betas the
// official profile assembles or gates rather than an unknown caller extension.
func ClaudeCloakIsManagedBeta(beta string) bool {
	_, ok := claudeCloakManagedBetaSet[strings.TrimSpace(beta)]
	return ok
}

// ClaudeCloakInsertBetaCanonical inserts beta at its ClaudeCloakBetaOrder slot
// while preserving existing tokens and their relative order. Known neighbors
// anchor the insertion; unknown tokens are appended at the end. This subsumes
// the afk-mode insertion boundary rule for advisor-tool from 280b96acea.
func ClaudeCloakInsertBetaCanonical(existingBetas, beta string) string {
	beta = strings.TrimSpace(beta)
	if beta == "" {
		return existingBetas
	}
	parts := claudeCloakCleanTokens(existingBetas)
	if slices.Contains(parts, beta) {
		return strings.Join(parts, ",")
	}
	canonicalIdx := slices.Index(ClaudeCloakBetaOrder, beta)
	if canonicalIdx < 0 {
		return strings.Join(append(parts, beta), ",")
	}
	insertAt := len(parts)
	placed := false
	for j := canonicalIdx - 1; j >= 0; j-- {
		if pos := slices.Index(parts, ClaudeCloakBetaOrder[j]); pos >= 0 {
			insertAt = pos + 1
			placed = true
			break
		}
	}
	if !placed {
		for j := canonicalIdx + 1; j < len(ClaudeCloakBetaOrder); j++ {
			if pos := slices.Index(parts, ClaudeCloakBetaOrder[j]); pos >= 0 {
				insertAt = pos
				break
			}
		}
	}
	parts = append(parts, "")
	copy(parts[insertAt+1:], parts[insertAt:])
	parts[insertAt] = beta
	return strings.Join(parts, ",")
}

// ClaudeCloakMergePassthroughFirstPartyBetas merges missing first-party betas
// from baselineBetas into incomingBetas at canonical wire anchors, retaining
// caller order and limiting additions to the measured first-party set plus
// extended-cache-ttl when includeExtendedCacheTTL is true.
func ClaudeCloakMergePassthroughFirstPartyBetas(incomingBetas, baselineBetas string, includeExtendedCacheTTL bool) string {
	parts := claudeCloakCleanTokens(incomingBetas)
	seen := make(map[string]bool, len(parts))
	for _, part := range parts {
		seen[part] = true
	}
	baseline := claudeCloakCleanTokens(baselineBetas)
	for i, beta := range baseline {
		allowed := claudeCloakPassthroughFirstPartyBetas[beta] || (includeExtendedCacheTTL && beta == claudeCloakBetaExtendedCacheTTL)
		if !allowed || seen[beta] {
			continue
		}
		order := ClaudeCloakBetaOrder
		anchorIdx := slices.Index(order, beta)
		if anchorIdx < 0 {
			order = baseline
			anchorIdx = i
		}
		insertAt := len(parts)
		placed := false
		for j := anchorIdx - 1; j >= 0; j-- {
			if pos := slices.Index(parts, order[j]); pos >= 0 {
				insertAt = pos + 1
				placed = true
				break
			}
		}
		if !placed {
			for j := anchorIdx + 1; j < len(order); j++ {
				if pos := slices.Index(parts, order[j]); pos >= 0 {
					insertAt = pos
					break
				}
			}
		}
		parts = append(parts, "")
		copy(parts[insertAt+1:], parts[insertAt:])
		parts[insertAt] = beta
		seen[beta] = true
	}
	return strings.Join(parts, ",")
}

// ClaudeCloakIsFirstPartyBaseURL reports whether baseURL targets Anthropic's
// first-party Messages API (https://api.anthropic.com on default port, with no
// userinfo). An empty baseURL means the default first-party endpoint.
func ClaudeCloakIsFirstPartyBaseURL(baseURL string) bool {
	trimmed := strings.TrimSpace(baseURL)
	if trimmed == "" {
		return true
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.User != nil || !strings.EqualFold(parsed.Scheme, "https") || !strings.EqualFold(parsed.Hostname(), "api.anthropic.com") {
		return false
	}
	port := parsed.Port()
	return port == "" || port == "443"
}

// ClaudeCloakIsProbeOrHelper reports whether body is a max_tokens=1 probe or an
// automated session-title helper request.
func ClaudeCloakIsProbeOrHelper(body []byte) bool {
	return claudeCloakIsProbeOrHelperBody(body)
}

// ClaudeCloakIsQuotaProbe reports only the max_tokens=1 quota/preflight probe,
// excluding the session-title helper.
func ClaudeCloakIsQuotaProbe(body []byte) bool {
	return claudeCloakIsQuotaProbeBody(body)
}

// ClaudeCloakIsSubagent reports whether headers or body identify a Claude Code
// subagent request.
func ClaudeCloakIsSubagent(headers http.Header, body []byte) bool {
	return claudeCloakIsSubagent(headers, body)
}

// ClaudeCloakPayloadHas1hTTL reports whether tools, system, or message content
// blocks carry cache_control.ttl equal to 1h, or top-level cache_control does.
func ClaudeCloakPayloadHas1hTTL(body []byte) bool {
	return claudeCloakPayloadHas1hTTL(body)
}

// ClaudeCloakBodyUsesAdvancedToolUse reports whether tools declare tool search,
// deferred loading, input_examples, or allowed_callers.
func ClaudeCloakBodyUsesAdvancedToolUse(body []byte) bool {
	return claudeCloakBodyUsesAdvancedToolUse(body)
}

func claudeCloakBetaBodyModel(input ClaudeCloakBetaInput) ([]byte, string) {
	model := strings.TrimSpace(input.ModelID)
	if model == "" {
		model = gjson.GetBytes(input.Body, "model").String()
	}
	return input.Body, model
}

func claudeCloakEntrypoint(entrypoint string) string {
	entrypoint = strings.TrimSpace(entrypoint)
	if entrypoint == "" {
		return claudeCloakEntrypointCLI
	}
	return entrypoint
}

func claudeCloakBetaTokens(header string) []string {
	return strings.Split(header, ",")
}

func claudeCloakCleanTokens(header string) []string {
	parts := make([]string, 0, 16)
	seen := make(map[string]struct{}, 16)
	for part := range strings.SplitSeq(header, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if _, dup := seen[part]; dup {
			continue
		}
		seen[part] = struct{}{}
		parts = append(parts, part)
	}
	return parts
}

func claudeCloakCleanTokenList(tokens []string) []string {
	out := make([]string, 0, len(tokens))
	seen := make(map[string]struct{}, len(tokens))
	for _, token := range tokens {
		token = strings.TrimSpace(token)
		if token == "" {
			continue
		}
		if _, dup := seen[token]; dup {
			continue
		}
		seen[token] = struct{}{}
		out = append(out, token)
	}
	return out
}

func claudeCloakDedupeBetas(header string) string {
	if strings.TrimSpace(header) == "" {
		return ""
	}
	return strings.Join(claudeCloakCleanTokens(header), ",")
}

func claudeCloakAppendBeta(betas, token string) string {
	token = strings.TrimSpace(token)
	if token == "" {
		return betas
	}
	parts := claudeCloakCleanTokens(betas)
	if slices.Contains(parts, token) {
		return strings.Join(parts, ",")
	}
	return strings.Join(append(parts, token), ",")
}

func claudeCloakWithoutBetas(betas string, remove ...string) string {
	drop := BuildBetaTokenSet(remove)
	kept := FilterBetaTokens(claudeCloakCleanTokens(betas), drop)
	return strings.Join(kept, ",")
}

func claudeCloakRequestedSet(incoming string, extra []string) map[string]bool {
	requested := make(map[string]bool, 24)
	for _, token := range claudeCloakCleanTokens(incoming) {
		requested[token] = true
	}
	for _, token := range extra {
		token = strings.TrimSpace(token)
		if token != "" {
			requested[token] = true
		}
	}
	return requested
}

func claudeCloakCanonicalModel(model string) string {
	model = strings.ToLower(strings.TrimSpace(model))
	if slash := strings.LastIndexByte(model, '/'); slash >= 0 {
		model = model[slash+1:]
	}
	return model
}

func claudeCloakIsOpus55Model(model string) bool {
	m := claudeCloakCanonicalModel(model)
	return m == "claude-opus-5-5" || strings.HasPrefix(m, "claude-opus-5-5[")
}

func claudeCloakIsSonnet55Model(model string) bool {
	m := claudeCloakCanonicalModel(model)
	return m == "claude-sonnet-5-5" || strings.HasPrefix(m, "claude-sonnet-5-5-") || strings.HasPrefix(m, "claude-sonnet-5-5[")
}

func claudeCloakIsSonnet5Model(model string) bool {
	if claudeCloakIsSonnet55Model(model) {
		return false
	}
	m := claudeCloakCanonicalModel(model)
	return m == "claude-sonnet-5" || strings.HasPrefix(m, "claude-sonnet-5-") || strings.HasPrefix(m, "claude-sonnet-5[")
}

func claudeCloakIsHaiku55Model(model string) bool {
	m := claudeCloakCanonicalModel(model)
	for _, prefix := range []string{"claude-haiku-5-5", "claude-haiku-5.5"} {
		if m == prefix || strings.HasPrefix(m, prefix+"-") || strings.HasPrefix(m, prefix+"[") {
			return true
		}
	}
	return false
}

func claudeCloakIsFable52Model(model string) bool {
	m := claudeCloakCanonicalModel(model)
	for _, prefix := range []string{"claude-fable-5-2", "claude-fable-5.2"} {
		if m == prefix || strings.HasPrefix(m, prefix+"-") || strings.HasPrefix(m, prefix+"[") {
			return true
		}
	}
	return false
}

func claudeCloakIsFable51Model(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	for _, target := range []string{"fable-5-1", "fable-5.1", "mythos-5-1", "mythos-5.1"} {
		if idx := strings.Index(m, target); idx >= 0 {
			next := idx + len(target)
			if next >= len(m) || m[next] < '0' || m[next] > '9' {
				return true
			}
		}
	}
	return false
}

func claudeCloakIsHaikuModel(model string) bool {
	return strings.Contains(strings.ToLower(model), "haiku")
}

func claudeCloakModelUsesProgressDisplay(model string) bool {
	return claudeCloakIsOpus55Model(model) || claudeCloakIsFable51Model(model) || claudeCloakIsFable52Model(model) ||
		claudeCloakIsSonnet5Model(model) || claudeCloakIsSonnet55Model(model) || claudeCloakIsHaiku55Model(model)
}

func claudeCloakModelHasPerTurnEffort(model string) bool {
	return claudeCloakIsOpus55Model(model) || strings.HasPrefix(claudeCloakCanonicalModel(model), "claude-fable-5-1") ||
		claudeCloakIsFable52Model(model) || claudeCloakIsSonnet55Model(model) || claudeCloakIsHaiku55Model(model)
}

func claudeCloakModelHasPerTurnTiming(model string) bool {
	m := claudeCloakCanonicalModel(model)
	if claudeCloakIsHaiku55Model(m) {
		return false
	}
	return claudeCloakModelHasPerTurnEffort(m) || strings.HasPrefix(m, "claude-mythos-5-1") ||
		strings.HasPrefix(m, "claude-mythos-5-2") || strings.HasPrefix(m, "claude-mythos-5.2")
}

func claudeCloakUsesLegacySystemReminder(model string) bool {
	_, legacy := claudeCloakLegacySystemReminderModels[claudeCloakCanonicalModel(model)]
	return legacy
}

func claudeCloakIncludePerTurnControl(model string, requested map[string]bool) bool {
	if requested[claudeCloakBetaPerTurnControl] {
		return true
	}
	return claudeCloakModelHasPerTurnEffort(model)
}

func claudeCloakIncludePerTurnTiming(body []byte, model string, requested map[string]bool) bool {
	if requested[claudeCloakBetaTiming] {
		return true
	}
	if !claudeCloakModelHasPerTurnTiming(model) {
		return false
	}
	if gjson.GetBytes(body, "output_config.timing").Exists() {
		return true
	}
	found := false
	gjson.GetBytes(body, "messages").ForEach(func(_, msg gjson.Result) bool {
		if msg.Get("output_config.timing").Exists() {
			found = true
			return false
		}
		return true
	})
	return found
}

func claudeCloakIncludeInlineTools(body []byte, requested map[string]bool) bool {
	if requested[claudeCloakBetaInlineTools] {
		return true
	}
	found := false
	gjson.GetBytes(body, "messages").ForEach(func(_, msg gjson.Result) bool {
		msg.Get("content").ForEach(func(_, block gjson.Result) bool {
			if strings.EqualFold(strings.TrimSpace(block.Get("type").String()), "tool_addition") && block.Get("tool.definition").Exists() {
				found = true
				return false
			}
			return true
		})
		return !found
	})
	return found
}

func claudeCloakIncludeMidConvClearAt(body []byte, model string, requested map[string]bool) bool {
	if requested[claudeCloakBetaClearAt] || claudeCloakModelUsesProgressDisplay(model) {
		return true
	}
	found := false
	gjson.GetBytes(body, "messages").ForEach(func(_, msg gjson.Result) bool {
		if msg.Get("clear_at").Exists() {
			found = true
			return false
		}
		return true
	})
	return found
}

func claudeCloakRequestSupportsEffort(body []byte, model string) bool {
	if len(body) > 0 {
		if claudeCloakIsProbeOrHelperBody(body) {
			return false
		}
		if claudeCloakIsHaikuModel(model) && !claudeCloakIsHaiku55Model(model) {
			return false
		}
		thinkingType := strings.ToLower(strings.TrimSpace(gjson.GetBytes(body, "thinking.type").String()))
		if thinkingType == "disabled" {
			return false
		}
	}
	return true
}

func claudeCloakThinkingDisplaySet(body []byte) bool {
	display := gjson.GetBytes(body, "thinking.display")
	return display.Type == gjson.String && strings.TrimSpace(display.String()) != ""
}

func claudeCloakThinkingDisplayUpdates(body []byte) bool {
	display := gjson.GetBytes(body, "thinking.display")
	return display.Type == gjson.String && strings.EqualFold(strings.TrimSpace(display.String()), "updates")
}

func claudeCloakRequestUsesFastMode(body []byte, requested map[string]bool) bool {
	if requested[claudeCloakBetaFastMode] {
		return true
	}
	speed := gjson.GetBytes(body, "speed")
	return speed.Type == gjson.String && strings.EqualFold(strings.TrimSpace(speed.String()), "fast")
}

func claudeCloakBodyUsesAdvancedToolUse(body []byte) bool {
	tools := gjson.GetBytes(body, "tools")
	if !tools.IsArray() {
		return false
	}
	for _, tool := range tools.Array() {
		toolType := strings.ToLower(strings.TrimSpace(tool.Get("type").String()))
		if strings.HasPrefix(toolType, "tool_search_tool_") {
			return true
		}
		if tool.Get("defer_loading").Bool() || tool.Get("input_examples").Exists() || tool.Get("allowed_callers").Exists() {
			return true
		}
	}
	return false
}

func claudeCloakBodyHasAdvisorTool(body []byte) bool {
	tools := gjson.GetBytes(body, "tools")
	if !tools.IsArray() {
		return false
	}
	return slices.ContainsFunc(tools.Array(), func(tool gjson.Result) bool {
		toolType := strings.ToLower(strings.TrimSpace(tool.Get("type").String()))
		return strings.HasPrefix(toolType, "advisor_")
	})
}

func claudeCloakCountTokensBetas(oauthToken bool) string {
	parts := []string{claudeCloakBetaCode}
	if oauthToken {
		parts = append(parts, claudeCloakBetaOAuth)
	}
	parts = append(parts, claudeCloakBetaInterleaved, claudeCloakBetaContextManagement, claudeCloakBetaTokenCounting)
	return strings.Join(parts, ",")
}

func claudeCloakCLIBetas(body []byte, model string, requested map[string]bool, oauthToken bool, entrypoint string) string {
	var betas []string
	isProbeOrHelper := claudeCloakIsProbeOrHelperBody(body)
	isQuotaProbe := claudeCloakIsQuotaProbeBody(body)
	claudeCodeAfterScope := claudeCloakIsHaiku55Model(model)
	if !isQuotaProbe && !claudeCodeAfterScope {
		betas = append(betas, claudeCloakBetaCode)
	}
	if oauthToken {
		betas = append(betas, claudeCloakBetaOAuth)
	}
	if requested[claudeCloakBetaContext1M] {
		betas = append(betas, claudeCloakBetaContext1M)
	}
	redactThinking := !claudeCloakThinkingDisplaySet(body) && !strings.EqualFold(entrypoint, claudeCloakEntrypointSDKCLI)
	betas = append(betas, claudeCloakBetaInterleaved)
	if redactThinking {
		betas = append(betas, claudeCloakBetaRedactThinking)
	}
	betas = append(betas, claudeCloakBetaContextManagement, claudeCloakBetaPromptCacheScope)
	if !isQuotaProbe && claudeCodeAfterScope {
		betas = append(betas, claudeCloakBetaCode)
	}

	legacySystem := claudeCloakUsesLegacySystemReminder(model)
	if !legacySystem {
		if requested[claudeCloakBetaMidConvSystem] {
			betas = append(betas, claudeCloakBetaMidConvSystem)
		}
		if claudeCloakIncludePerTurnControl(model, requested) {
			betas = append(betas, claudeCloakBetaPerTurnControl)
		}
		if claudeCloakIncludePerTurnTiming(body, model, requested) {
			betas = append(betas, claudeCloakBetaTiming)
		}
		if !claudeCloakIsSonnet5Model(model) {
			betas = append(betas, claudeCloakBetaMidConvToolChanges)
		}
		if claudeCloakIncludeInlineTools(body, requested) {
			betas = append(betas, claudeCloakBetaInlineTools)
		}
	} else {
		if claudeCloakIncludePerTurnControl(model, requested) {
			betas = append(betas, claudeCloakBetaPerTurnControl)
		}
		if claudeCloakIncludePerTurnTiming(body, model, requested) {
			betas = append(betas, claudeCloakBetaTiming)
		}
	}

	if requested[claudeCloakBetaAdvisor] || claudeCloakBodyHasAdvisorTool(body) {
		betas = append(betas, claudeCloakBetaAdvisor)
	}
	if (!isQuotaProbe && !isProbeOrHelper) || requested[claudeCloakBetaToolProvenance] {
		betas = append(betas, claudeCloakBetaToolProvenance)
	}
	if !isQuotaProbe || requested[claudeCloakBetaThinkingTokenCount] {
		betas = append(betas, claudeCloakBetaThinkingTokenCount)
	}
	if requested[claudeCloakBetaAdvancedToolUse] || claudeCloakBodyUsesAdvancedToolUse(body) {
		betas = append(betas, claudeCloakBetaAdvancedToolUse)
	}
	if !legacySystem && claudeCloakIncludeMidConvClearAt(body, model, requested) {
		betas = append(betas, claudeCloakBetaClearAt)
	}
	if claudeCloakRequestSupportsEffort(body, model) {
		betas = append(betas, claudeCloakBetaEffort)
	}
	if requested[claudeCloakBetaDangerousToolUse] || gjson.GetBytes(body, "safeguards").Exists() {
		betas = append(betas, claudeCloakBetaDangerousToolUse)
	}
	if !isProbeOrHelper && (requested[claudeCloakBetaServerSideFallback] || gjson.GetBytes(body, "fallbacks").Exists()) {
		betas = append(betas, claudeCloakBetaServerSideFallback)
	}
	shouldIncludeFallbackCredit := requested[claudeCloakBetaFallbackCredit] ||
		gjson.GetBytes(body, "fallback_credit_token").Exists() ||
		(oauthToken && gjson.GetBytes(body, "fallbacks").Exists())
	if shouldIncludeFallbackCredit {
		betas = append(betas, claudeCloakBetaFallbackCredit)
	}
	if requested[claudeCloakBetaStructuredOutputs] {
		betas = append(betas, claudeCloakBetaStructuredOutputs)
	}
	thinkingType := gjson.GetBytes(body, "thinking.type").String()
	if requested[claudeCloakBetaThinkingBinding] || gjson.GetBytes(body, "thinking.block_binding").Exists() ||
		(!isProbeOrHelper && claudeCloakModelUsesProgressDisplay(model) && !strings.EqualFold(strings.TrimSpace(thinkingType), "disabled")) {
		betas = append(betas, claudeCloakBetaThinkingBinding)
	}
	if !isProbeOrHelper && !strings.EqualFold(strings.TrimSpace(thinkingType), "disabled") &&
		(requested[claudeCloakBetaThinkingUpdates] || claudeCloakThinkingDisplayUpdates(body)) {
		betas = append(betas, claudeCloakBetaThinkingUpdates)
	}
	if requested[claudeCloakBetaThinkingResumption] {
		betas = append(betas, claudeCloakBetaThinkingResumption)
	}
	if claudeCloakRequestUsesFastMode(body, requested) {
		betas = append(betas, claudeCloakBetaFastMode)
	}
	if requested[claudeCloakBetaAFKMode] {
		betas = append(betas, claudeCloakBetaAFKMode)
	}
	if !isProbeOrHelper {
		isSubagent := claudeCloakIsSubagent(nil, body)
		includeExtended := (oauthToken && !isSubagent) || requested[claudeCloakBetaExtendedCacheTTL] || claudeCloakPayloadHas1hTTL(body)
		if includeExtended {
			betas = append(betas, claudeCloakBetaExtendedCacheTTL)
		}
	}
	if requested[claudeCloakBetaPromptCacheEvict] || bytes.Contains(body, []byte(`"evict_on_complete"`)) {
		betas = append(betas, claudeCloakBetaPromptCacheEvict)
	}
	if gjson.GetBytes(body, "diagnostics").IsObject() {
		betas = append(betas, claudeCloakBetaCacheDiagnosis)
	}
	if requested[claudeCloakBetaMessageThreads] || gjson.GetBytes(body, "thread").IsObject() {
		betas = append(betas, claudeCloakBetaMessageThreads)
	}
	return strings.Join(betas, ",")
}

func claudeCloakWithCountTokensOAuthBeta(betas string) string {
	parts := claudeCloakCleanTokens(betas)
	if slices.Contains(parts, claudeCloakBetaOAuth) {
		return strings.Join(parts, ",")
	}
	insertAt := 0
	if len(parts) > 0 && parts[0] == claudeCloakBetaCode {
		insertAt = 1
	}
	parts = append(parts, "")
	copy(parts[insertAt+1:], parts[insertAt:])
	parts[insertAt] = claudeCloakBetaOAuth
	return strings.Join(parts, ",")
}

func claudeCloakWithOAuthCredentialBetas(betas string, includeExtendedCacheTTL bool) string {
	parts := claudeCloakCleanTokens(betas)
	if !slices.Contains(parts, claudeCloakBetaOAuth) {
		insertAt := 0
		if len(parts) > 0 && parts[0] == claudeCloakBetaCode {
			insertAt = 1
		}
		parts = append(parts, "")
		copy(parts[insertAt+1:], parts[insertAt:])
		parts[insertAt] = claudeCloakBetaOAuth
	}
	if includeExtendedCacheTTL {
		return claudeCloakAppendBeta(strings.Join(parts, ","), claudeCloakBetaExtendedCacheTTL)
	}
	return strings.Join(parts, ",")
}

func claudeCloakMergeCallerTokens(base, incoming string, extraTokens []string, body []byte, confirmed, isAnthropicBase, preserveCaller bool) string {
	result := base
	if preserveCaller {
		if speed := gjson.GetBytes(body, "speed"); speed.Type == gjson.String && strings.EqualFold(strings.TrimSpace(speed.String()), "fast") {
			result = claudeCloakAppendBeta(result, claudeCloakBetaFastMode)
		}
		for _, token := range extraTokens {
			result = claudeCloakAppendBeta(result, token)
		}
		return result
	}
	if !confirmed && incoming != "" {
		for _, token := range claudeCloakCleanTokens(incoming) {
			if ClaudeCloakIsManagedBeta(token) && isAnthropicBase {
				continue
			}
			result = claudeCloakAppendBeta(result, token)
		}
	}
	if !isAnthropicBase {
		for _, token := range extraTokens {
			result = claudeCloakAppendBeta(result, token)
		}
	}
	return result
}

func claudeCloakThreadBetaHeader(base, incoming string, extraTokens []string, input ClaudeCloakBetaInput, advisorNeeded, passthroughMerged bool) string {
	if passthroughMerged {
		threadCaps := base
		for _, token := range extraTokens {
			threadCaps = ClaudeCloakInsertBetaCanonical(threadCaps, token)
		}
		if advisorNeeded {
			threadCaps = ClaudeCloakInsertBetaCanonical(threadCaps, claudeCloakBetaAdvisor)
		}
		return threadCaps
	}
	threadCaps := incoming
	omitNewThreadTTL := false
	if input.OmitProxyExtendedCacheTTL {
		isNewThread := strings.TrimSpace(gjson.GetBytes(input.Body, "thread.previous_message_id").String()) == ""
		omitNewThreadTTL = isNewThread && !ContainsBetaToken(incoming, claudeCloakBetaExtendedCacheTTL)
	}
	if input.OAuthToken {
		threadCaps = claudeCloakWithOAuthCredentialBetas(threadCaps, !input.Uncloak && !omitNewThreadTTL)
	}
	for _, token := range extraTokens {
		threadCaps = claudeCloakAppendBeta(threadCaps, token)
	}
	for _, token := range claudeCloakCleanTokens(base) {
		if omitNewThreadTTL && token == claudeCloakBetaExtendedCacheTTL {
			continue
		}
		threadCaps = claudeCloakAppendBeta(threadCaps, token)
	}
	if advisorNeeded {
		threadCaps = ClaudeCloakInsertBetaCanonical(threadCaps, claudeCloakBetaAdvisor)
	}
	return threadCaps
}

func claudeCloakGateBetas(base string, input ClaudeCloakBetaInput, body []byte, model string, countTokens, preserveThread bool) string {
	result := base
	if input.Uncloak {
		result = claudeCloakWithoutBetas(result, claudeCloakBetaCode, claudeCloakBetaOAuth, claudeCloakBetaRedactThinking, claudeCloakBetaAFKMode)
		if !gjson.GetBytes(body, "diagnostics").Exists() {
			result = claudeCloakWithoutBetas(result, claudeCloakBetaCacheDiagnosis)
		}
		if !gjson.GetBytes(body, "fallback_credit_token").Exists() {
			result = claudeCloakWithoutBetas(result, claudeCloakBetaFallbackCredit)
		}
		if !claudeCloakPayloadHas1hTTL(body) {
			result = claudeCloakWithoutBetas(result, claudeCloakBetaExtendedCacheTTL)
		}
	}
	isProbeOrHelper := claudeCloakIsProbeOrHelperBody(body)
	isSubagent := input.IsSubagent || claudeCloakIsSubagent(input.IncomingHeaders, body)
	if !preserveThread {
		if !claudeCloakRequestSupportsEffort(body, model) {
			result = claudeCloakWithoutBetas(result, claudeCloakBetaEffort)
		}
		if isProbeOrHelper && !input.IsHelper {
			result = claudeCloakWithoutBetas(result, claudeCloakBetaServerSideFallback, claudeCloakBetaThinkingUpdates, claudeCloakBetaExtendedCacheTTL)
		}
		if strings.EqualFold(strings.TrimSpace(gjson.GetBytes(body, "thinking.type").String()), "disabled") {
			result = claudeCloakWithoutBetas(result, claudeCloakBetaThinkingUpdates)
		}
		if isSubagent && !claudeCloakSubagentRequests1h(input.IncomingHeaders, body) {
			result = claudeCloakWithoutBetas(result, claudeCloakBetaExtendedCacheTTL)
		}
		if input.OmitProxyExtendedCacheTTL {
			result = claudeCloakWithoutBetas(result, claudeCloakBetaExtendedCacheTTL)
		}
		if claudeCloakIsHaikuModel(model) && !gjson.GetBytes(body, "fallbacks").Exists() && !input.IsHelper {
			result = claudeCloakWithoutBetas(result, claudeCloakBetaServerSideFallback)
		}
	}
	if !isProbeOrHelper && !countTokens && claudeCloakPayloadHas1hTTL(body) {
		result = claudeCloakAppendBeta(result, claudeCloakBetaExtendedCacheTTL)
	}
	if gjson.GetBytes(body, "thinking.block_binding").Exists() {
		result = claudeCloakAppendBeta(result, claudeCloakBetaThinkingBinding)
	}
	return result
}

func claudeCloakIsSubagent(headers http.Header, body []byte) bool {
	if claudeCloakHeaderValue(headers, "X-Claude-Code-Agent-Id") != "" {
		return true
	}
	if claudeCloakHeaderValue(headers, "X-Claude-Code-Parent-Agent-Id") != "" {
		return true
	}
	if gjson.GetBytes(body, "metadata.user_id.parent_session_id").Exists() {
		return true
	}
	if userID := gjson.GetBytes(body, "metadata.user_id").String(); userID != "" && strings.Contains(userID, `"parent_session_id"`) {
		return true
	}
	system := gjson.GetBytes(body, "system")
	if system.IsArray() {
		arr := system.Array()
		if len(arr) > 0 {
			return strings.Contains(arr[0].Get("text").String(), "cc_is_subagent=true")
		}
		return false
	}
	return strings.Contains(system.String(), "cc_is_subagent=true")
}

func claudeCloakSubagentRequests1h(headers http.Header, body []byte) bool {
	if claudeCloakPayloadHas1hTTL(body) {
		return true
	}
	return strings.Contains(claudeCloakHeaderValue(headers, "anthropic-beta"), claudeCloakBetaExtendedCacheTTL)
}

func claudeCloakIsProbeOrHelperBody(body []byte) bool {
	return claudeCloakIsQuotaProbeBody(body) || claudeCloakIsTitleHelperBody(body)
}

func claudeCloakIsQuotaProbeBody(body []byte) bool {
	maxTokens := gjson.GetBytes(body, "max_tokens")
	if !maxTokens.Exists() || maxTokens.Int() != 1 {
		return false
	}
	tools := gjson.GetBytes(body, "tools")
	if tools.Exists() && len(tools.Array()) > 0 {
		return false
	}
	messages := gjson.GetBytes(body, "messages")
	if !messages.Exists() || !messages.IsArray() || len(messages.Array()) == 0 {
		return true
	}
	arr := messages.Array()
	if len(arr) != 1 || arr[0].Get("role").String() != "user" {
		return false
	}
	content := arr[0].Get("content")
	if content.Type == gjson.String {
		switch strings.TrimSpace(content.String()) {
		case "quota", "test", ".", "probe":
			return true
		}
		return false
	}
	if content.IsArray() {
		nonReminder := 0
		matched := false
		for _, part := range content.Array() {
			text := strings.TrimSpace(part.Get("text").String())
			if strings.Contains(text, "<system-reminder>") {
				continue
			}
			nonReminder++
			if text == "quota" || text == "test" || text == "." || text == "probe" || (text == "Hi" && part.Get("cache_control").Exists()) {
				matched = true
			}
		}
		return nonReminder == 1 && matched
	}
	return false
}

func claudeCloakIsTitleHelperBody(body []byte) bool {
	if IsClaudeCloakTitle280HelperBody(body) {
		return true
	}
	matchesLoose := func(text string) bool {
		return strings.Contains(text, "naming a coding session") ||
			strings.Contains(text, "Return a short title") ||
			strings.Contains(text, "Write the title in the predominant language")
	}
	props := gjson.GetBytes(body, "output_config.format.schema.properties")
	if props.Exists() {
		if props.Get("title").Exists() && len(props.Map()) == 1 {
			return claudeCloakHasTitleInstruction(body, func(text string) bool {
				return matchesLoose(text) || strings.Contains(text, "<session>")
			}, false)
		}
		return false
	}
	return claudeCloakHasTitleInstruction(body, matchesLoose, true)
}

func claudeCloakHasTitleInstruction(body []byte, match func(string) bool, systemRoleOnly bool) bool {
	system := gjson.GetBytes(body, "system")
	if system.IsArray() {
		for _, part := range system.Array() {
			if match(part.Get("text").String()) {
				return true
			}
		}
	} else if match(system.String()) {
		return true
	}
	messages := gjson.GetBytes(body, "messages")
	if messages.IsArray() {
		for _, msg := range messages.Array() {
			if systemRoleOnly && msg.Get("role").String() != "system" {
				continue
			}
			content := msg.Get("content")
			if content.IsArray() {
				for _, part := range content.Array() {
					if match(part.Get("text").String()) {
						return true
					}
				}
			} else if match(content.String()) {
				return true
			}
		}
	}
	return false
}

func claudeCloakPayloadHas1hTTL(body []byte) bool {
	if len(body) == 0 {
		return false
	}
	is1h := func(item gjson.Result) bool {
		cc := item.Get("cache_control")
		return cc.IsObject() && cc.Get("ttl").String() == "1h"
	}
	top := gjson.GetBytes(body, "cache_control")
	if top.IsObject() && top.Get("ttl").String() == "1h" {
		return true
	}
	if tools := gjson.GetBytes(body, "tools"); tools.IsArray() && slices.ContainsFunc(tools.Array(), is1h) {
		return true
	}
	if system := gjson.GetBytes(body, "system"); system.IsArray() && slices.ContainsFunc(system.Array(), is1h) {
		return true
	}
	if messages := gjson.GetBytes(body, "messages"); messages.IsArray() {
		for _, msg := range messages.Array() {
			content := msg.Get("content")
			if content.IsArray() && slices.ContainsFunc(content.Array(), is1h) {
				return true
			}
		}
	}
	return false
}

func claudeCloakPassthroughEntrypoint(body []byte, incomingHeaders http.Header) string {
	system := gjson.GetBytes(body, "system")
	billingText := ""
	if system.IsArray() {
		arr := system.Array()
		if len(arr) > 0 {
			billingText = arr[0].Get("text").String()
		}
	} else if system.Type == gjson.String {
		billingText = system.String()
	}
	if ep := ClaudeCloakExtractBillingTag(billingText, "cc_entrypoint"); ep != "" {
		return ep
	}
	if ua := claudeCloakHeaderValue(incomingHeaders, "User-Agent"); ua != "" {
		if _, rest, ok := strings.Cut(ua, "(external,"); ok {
			if field, _, okEnd := strings.Cut(rest, ")"); okEnd {
				if ep := strings.TrimSpace(field); ep != "" {
					return ep
				}
			}
		}
	}
	return claudeCloakEntrypointCLI
}
