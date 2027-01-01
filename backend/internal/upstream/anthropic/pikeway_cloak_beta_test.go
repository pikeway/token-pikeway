package anthropic

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// pikeway_cloak_beta_test.go verifies official per-request beta assembly rules.

func TestClaudeCloakBetaAdvancedToolUseAndAFKGating(t *testing.T) {
	plainTools := `{"model":"claude-sonnet-5-5","tools":[{"name":"bash","input_schema":{"type":"object"}}]}`
	extra := ComputeClaudeCloakExtraBetas(ClaudeCloakBetaInput{Body: []byte(plainTools), OAuthToken: true})
	require.NotContains(t, claudeCloakCleanTokens(extra), claudeCloakBetaAdvancedToolUse)
	require.Contains(t, claudeCloakCleanTokens(extra), claudeCloakBetaMidConvToolChanges)

	advancedBodies := []string{
		`{"model":"claude-sonnet-5","tools":[{"type":"tool_search_tool_bm25_20250305","name":"tool_search"}]}`,
		`{"model":"claude-sonnet-5","tools":[{"name":"bash","defer_loading":true}]}`,
		`{"model":"claude-sonnet-5","tools":[{"name":"bash","input_examples":[]}]}`,
		`{"model":"claude-sonnet-5","tools":[{"name":"bash","allowed_callers":["direct"]}]}`,
	}
	for _, raw := range advancedBodies {
		got := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{Body: []byte(raw), OAuthToken: true})
		require.True(t, ContainsBetaToken(got, claudeCloakBetaAdvancedToolUse), "body=%s got=%s", raw, got)
	}

	byCaller := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{
		Body:         []byte(plainTools),
		IncomingBeta: claudeCloakBetaAdvancedToolUse,
	})
	require.True(t, ContainsBetaToken(byCaller, claudeCloakBetaAdvancedToolUse))

	afkBody := []byte(`{"model":"claude-sonnet-5","speed":"fast"}`)
	final := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{
		Body:         afkBody,
		IncomingBeta: claudeCloakBetaAFKMode,
		OAuthToken:   true,
	})
	require.Less(t, betaPos(t, final, claudeCloakBetaFastMode), betaPos(t, final, claudeCloakBetaAFKMode))
	require.Less(t, betaPos(t, final, claudeCloakBetaAFKMode), betaPos(t, final, claudeCloakBetaExtendedCacheTTL))

	withBoundary := claudeCloakBetaFastMode + "," + claudeCloakBetaAFKMode + "," + claudeCloakBetaExtendedCacheTTL
	inserted := ClaudeCloakInsertBetaCanonical(withBoundary, claudeCloakBetaAdvisor)
	require.Equal(t, claudeCloakBetaAdvisor+","+withBoundary, inserted)
}

func TestClaudeCloakBetaFallbackCreditGating(t *testing.T) {
	base := `{"model":"claude-sonnet-5"}`
	oauthPlain := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{Body: []byte(base), OAuthToken: true})
	require.False(t, ContainsBetaToken(oauthPlain, claudeCloakBetaFallbackCredit))
	require.False(t, ContainsBetaToken(oauthPlain, claudeCloakBetaServerSideFallback))

	creditBody := `{"model":"claude-sonnet-5","fallback_credit_token":"fct_12345"}`
	creditOnly := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{Body: []byte(creditBody), OAuthToken: true})
	require.True(t, ContainsBetaToken(creditOnly, claudeCloakBetaFallbackCredit))
	require.False(t, ContainsBetaToken(creditOnly, claudeCloakBetaServerSideFallback))
	creditNoOAuth := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{Body: []byte(creditBody)})
	require.True(t, ContainsBetaToken(creditNoOAuth, claudeCloakBetaFallbackCredit))

	fbBody := `{"model":"claude-sonnet-5","fallbacks":[{"model":"claude-opus-5"}]}`
	oauthFB := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{Body: []byte(fbBody), OAuthToken: true})
	require.Less(t, betaPos(t, oauthFB, claudeCloakBetaServerSideFallback), betaPos(t, oauthFB, claudeCloakBetaFallbackCredit))

	keyFB := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{Body: []byte(fbBody), OAuthToken: false})
	require.True(t, ContainsBetaToken(keyFB, claudeCloakBetaServerSideFallback))
	require.False(t, ContainsBetaToken(keyFB, claudeCloakBetaFallbackCredit))

	requested := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{
		Body:         []byte(base),
		IncomingBeta: claudeCloakBetaFallbackCredit,
	})
	require.True(t, ContainsBetaToken(requested, claudeCloakBetaFallbackCredit))

	haikuNoFB := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{
		Body:                []byte(`{"model":"claude-haiku-4-5-20251001","max_tokens":64}`),
		IncomingBeta:        claudeCloakBetaServerSideFallback,
		PreserveCallerBetas: true,
	})
	require.False(t, ContainsBetaToken(haikuNoFB, claudeCloakBetaServerSideFallback), "Haiku without fallbacks strips server-side-fallback")
	haikuWithFB := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{
		Body:       []byte(`{"model":"claude-haiku-4-5-20251001","max_tokens":64,"fallbacks":[{"model":"claude-sonnet-5"}]}`),
		OAuthToken: true,
	})
	require.True(t, ContainsBetaToken(haikuWithFB, claudeCloakBetaServerSideFallback), "Haiku with fallbacks keeps server-side-fallback")
	haikuHelper := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{
		Body:                []byte(`{"model":"claude-haiku-4-5-20251001","max_tokens":80,"fallbacks":[{"model":"claude-opus-5"}]}`),
		IncomingBeta:        claudeCloakBetaServerSideFallback + "," + claudeCloakBetaFallbackCredit,
		IsHelper:            true,
		PreserveCallerBetas: true,
	})
	require.True(t, ContainsBetaToken(haikuHelper, claudeCloakBetaServerSideFallback))
}

func TestClaudeCloakBetaMidConversationToolChangesModels(t *testing.T) {
	nonLegacy := []string{"claude-fable-5", "claude-opus-5", "claude-opus-5-5", "claude-sonnet-5-5", "anthropic/claude-future-9"}
	for _, model := range nonLegacy {
		body := []byte(`{"model":"` + model + `"}`)
		got := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{Body: body})
		require.True(t, ContainsBetaToken(got, claudeCloakBetaMidConvToolChanges), "model=%s got=%s", model, got)
		require.False(t, ContainsBetaToken(got, claudeCloakBetaMidConvSystem), "b4e7: mid-conversation-system requested only")
		require.Less(t, betaPos(t, got, claudeCloakBetaPromptCacheScope), betaPos(t, got, claudeCloakBetaMidConvToolChanges))
	}

	legacy := []string{"claude-haiku-4-5-20251001", "claude-sonnet-4-5-20250929", "claude-opus-4-6", "claude-3-7-sonnet-latest"}
	for _, model := range legacy {
		body := []byte(`{"model":"` + model + `","thinking":{"type":"enabled"}}`)
		got := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{Body: body, IncomingBeta: claudeCloakBetaMidConvToolChanges})
		require.False(t, ContainsBetaToken(got, claudeCloakBetaMidConvToolChanges), "model=%s got=%s", model, got)
	}

	for _, model := range []string{"claude-sonnet-5", "claude-sonnet-5-20250929"} {
		body := []byte(`{"model":"` + model + `"}`)
		got := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{Body: body})
		require.False(t, ContainsBetaToken(got, claudeCloakBetaMidConvToolChanges), "Sonnet 5 excluded: %s", got)
	}

	midRequested := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{
		Body:         []byte(`{"model":"claude-fable-5"}`),
		IncomingBeta: claudeCloakBetaMidConvSystem,
	})
	require.Contains(t, strings.Split(midRequested, ","), claudeCloakBetaMidConvSystem)
}

func TestClaudeCloakBetaFeatureGated280Rules(t *testing.T) {
	t.Run("per-turn-control models and legacy requested placement", func(t *testing.T) {
		for _, model := range []string{"claude-opus-5-5", "claude-fable-5-1", "claude-fable-5-2", "claude-sonnet-5-5", "claude-haiku-5-5"} {
			got := ComputeClaudeCloakExtraBetas(ClaudeCloakBetaInput{Body: []byte(`{"model":"` + model + `"}`)})
			require.Contains(t, strings.Split(got, ","), claudeCloakBetaPerTurnControl, model)
		}
		plain := ComputeClaudeCloakExtraBetas(ClaudeCloakBetaInput{Body: []byte(`{"model":"claude-fable-5"}`)})
		require.NotContains(t, strings.Split(plain, ","), claudeCloakBetaPerTurnControl)

		legacyRequested := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{
			Body:         []byte(`{"model":"claude-opus-4-6"}`),
			IncomingBeta: claudeCloakBetaPerTurnControl + "," + claudeCloakBetaTiming,
		})
		require.Less(t, betaPos(t, legacyRequested, claudeCloakBetaPromptCacheScope), betaPos(t, legacyRequested, claudeCloakBetaPerTurnControl))
		require.Less(t, betaPos(t, legacyRequested, claudeCloakBetaPerTurnControl), betaPos(t, legacyRequested, claudeCloakBetaTiming))
	})

	t.Run("timing requires timing model plus body timing unless requested", func(t *testing.T) {
		noTiming := ComputeClaudeCloakExtraBetas(ClaudeCloakBetaInput{Body: []byte(`{"model":"claude-opus-5-5"}`)})
		require.NotContains(t, strings.Split(noTiming, ","), claudeCloakBetaTiming)

		topTiming := ComputeClaudeCloakExtraBetas(ClaudeCloakBetaInput{Body: []byte(`{"model":"claude-opus-5-5","output_config":{"timing":{"now":"2026-09-23T00:00:00Z"}}}`)})
		require.Contains(t, strings.Split(topTiming, ","), claudeCloakBetaTiming)

		msgTiming := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{
			Body: []byte(`{"model":"claude-mythos-5.2","messages":[{"role":"user","content":"x","output_config":{"timing":{"now":"t"}}}]}`),
		})
		require.Less(t, betaPos(t, msgTiming, claudeCloakBetaPromptCacheScope), betaPos(t, msgTiming, claudeCloakBetaTiming))
		require.Less(t, betaPos(t, msgTiming, claudeCloakBetaTiming), betaPos(t, msgTiming, claudeCloakBetaMidConvToolChanges))

		opusTiming := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{
			Body: []byte(`{"model":"claude-opus-5-5","output_config":{"timing":{"now":"t"}}}`),
		})
		require.Less(t, betaPos(t, opusTiming, claudeCloakBetaPerTurnControl), betaPos(t, opusTiming, claudeCloakBetaTiming))

		haikuTiming := ComputeClaudeCloakExtraBetas(ClaudeCloakBetaInput{Body: []byte(`{"model":"claude-haiku-5-5","output_config":{"timing":{"now":"t"}}}`)})
		require.NotContains(t, strings.Split(haikuTiming, ","), claudeCloakBetaTiming)
	})

	t.Run("inline tools require tool.definition", func(t *testing.T) {
		valid := `{"model":"claude-opus-5-5","messages":[{"role":"system","content":[{"type":"tool_addition","tool":{"definition":{"name":"bash"}}}]}]}`
		got := ComputeClaudeCloakExtraBetas(ClaudeCloakBetaInput{Body: []byte(valid)})
		require.Contains(t, strings.Split(got, ","), claudeCloakBetaInlineTools)

		noDef := `{"model":"claude-opus-5-5","messages":[{"role":"system","content":[{"type":"tool_addition","tool":{"name":"bash"}}]}]}`
		noDefGot := ComputeClaudeCloakExtraBetas(ClaudeCloakBetaInput{Body: []byte(noDef)})
		require.NotContains(t, strings.Split(noDefGot, ","), claudeCloakBetaInlineTools)
	})

	t.Run("clear-at follows progress display or body clear_at", func(t *testing.T) {
		progress := ComputeClaudeCloakExtraBetas(ClaudeCloakBetaInput{Body: []byte(`{"model":"claude-opus-5-5"}`)})
		require.Contains(t, strings.Split(progress, ","), claudeCloakBetaClearAt)

		clearBody := `{"model":"claude-fable-5","messages":[{"role":"user","clear_at":"next_user_message","content":"x"}]}`
		clearGot := ComputeClaudeCloakExtraBetas(ClaudeCloakBetaInput{Body: []byte(clearBody)})
		require.Contains(t, strings.Split(clearGot, ","), claudeCloakBetaClearAt)
		plainFable5 := ComputeClaudeCloakExtraBetas(ClaudeCloakBetaInput{Body: []byte(`{"model":"claude-fable-5"}`)})
		require.NotContains(t, strings.Split(plainFable5, ","), claudeCloakBetaClearAt)

		legacyClear := ComputeClaudeCloakExtraBetas(ClaudeCloakBetaInput{
			Body: []byte(`{"model":"claude-opus-4-6","messages":[{"role":"user","clear_at":"x","content":"x"}]}`),
		})
		require.NotContains(t, strings.Split(legacyClear, ","), claudeCloakBetaClearAt)
	})

	t.Run("full slot order for 2.1.280 gated betas and 53e6 tool-provenance slot", func(t *testing.T) {
		body := []byte(`{"model":"claude-opus-5-5","safeguards":[{}],"thinking":{"type":"adaptive","block_binding":{"prefix_mismatch_behavior":"omit"}},"messages":[{"role":"system","clear_at":"next_user_message","content":[{"type":"tool_addition","tool":{"definition":{"name":"bash"}}}]},{"role":"user","content":"x","output_config":{"timing":{"now":"2026-09-23T00:00:00Z"}}}],"cache_control":{"type":"ephemeral","evict_on_complete":true}}`)
		got := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{
			Body:         body,
			IncomingBeta: claudeCloakBetaThinkingResumption,
			OAuthToken:   true,
		})
		want := strings.Join([]string{
			claudeCloakBetaCode,
			claudeCloakBetaOAuth,
			claudeCloakBetaInterleaved,
			claudeCloakBetaRedactThinking,
			claudeCloakBetaContextManagement,
			claudeCloakBetaPromptCacheScope,
			claudeCloakBetaPerTurnControl,
			claudeCloakBetaTiming,
			claudeCloakBetaMidConvToolChanges,
			claudeCloakBetaInlineTools,
			claudeCloakBetaToolProvenance,
			claudeCloakBetaThinkingTokenCount,
			claudeCloakBetaClearAt,
			claudeCloakBetaEffort,
			claudeCloakBetaDangerousToolUse,
			claudeCloakBetaThinkingBinding,
			claudeCloakBetaThinkingResumption,
			claudeCloakBetaExtendedCacheTTL,
			claudeCloakBetaPromptCacheEvict,
		}, ",")
		require.Equal(t, want, got)
	})

	t.Run("thinking binding and resumption conditions", func(t *testing.T) {
		binding := ComputeClaudeCloakExtraBetas(ClaudeCloakBetaInput{Body: []byte(`{"model":"claude-opus-4-8","thinking":{"type":"enabled","block_binding":{"prefix_mismatch_behavior":"drop_block"}}}`)})
		require.Contains(t, strings.Split(binding, ","), claudeCloakBetaThinkingBinding)

		disabledProgress := ComputeClaudeCloakExtraBetas(ClaudeCloakBetaInput{Body: []byte(`{"model":"claude-opus-5-5","thinking":{"type":"disabled"}}`)})
		require.NotContains(t, strings.Split(disabledProgress, ","), claudeCloakBetaThinkingBinding)

		implicitAdaptive := ComputeClaudeCloakExtraBetas(ClaudeCloakBetaInput{Body: []byte(`{"model":"claude-opus-5-5"}`)})
		require.Contains(t, strings.Split(implicitAdaptive, ","), claudeCloakBetaThinkingBinding)

		resumption := ComputeClaudeCloakExtraBetas(ClaudeCloakBetaInput{Body: []byte(`{"model":"claude-opus-5-5"}`)})
		require.NotContains(t, strings.Split(resumption, ","), claudeCloakBetaThinkingResumption)
	})
}

func TestClaudeCloakBetaProbeHaikuAndSDKEntrypointRules(t *testing.T) {
	quotaProbe := `{"model":"claude-haiku-4-5-20251001","max_tokens":1,"messages":[{"role":"user","content":"quota"}]}`
	probeGot := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{Body: []byte(quotaProbe), OAuthToken: true})
	for _, absent := range []string{
		claudeCloakBetaCode,
		claudeCloakBetaThinkingTokenCount,
		claudeCloakBetaToolProvenance,
		claudeCloakBetaEffort,
		claudeCloakBetaExtendedCacheTTL,
	} {
		require.False(t, ContainsBetaToken(probeGot, absent), "quota probe should omit %s in %s", absent, probeGot)
	}
	require.True(t, ContainsBetaToken(probeGot, claudeCloakBetaInterleaved))
	require.True(t, ContainsBetaToken(probeGot, claudeCloakBetaPromptCacheScope))

	probeExplicit := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{
		Body:         []byte(quotaProbe),
		IncomingBeta: claudeCloakBetaThinkingTokenCount + "," + claudeCloakBetaToolProvenance,
	})
	require.True(t, ContainsBetaToken(probeExplicit, claudeCloakBetaThinkingTokenCount))
	require.True(t, ContainsBetaToken(probeExplicit, claudeCloakBetaToolProvenance))

	titleBody := `{"model":"claude-haiku-4-5-20251001","max_tokens":80,"system":[{"type":"text","text":"Return a short title."}],"messages":[{"role":"user","content":"topic"}],"output_config":{"format":{"type":"json_schema","schema":{"type":"object","properties":{"title":{"type":"string"}}}}}}`
	require.True(t, ClaudeCloakIsProbeOrHelper([]byte(titleBody)))
	require.False(t, ClaudeCloakIsQuotaProbe([]byte(titleBody)))
	titleGot := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{Body: []byte(titleBody), OAuthToken: true})
	require.True(t, ContainsBetaToken(titleGot, claudeCloakBetaCode))
	require.True(t, ContainsBetaToken(titleGot, claudeCloakBetaThinkingTokenCount))
	require.False(t, ContainsBetaToken(titleGot, claudeCloakBetaToolProvenance))

	haiku55 := ComputeClaudeCloakExtraBetas(ClaudeCloakBetaInput{Body: []byte(`{"model":"claude-haiku-5-5"}`), OAuthToken: true})
	tokens := strings.Split(haiku55, ",")
	require.Less(t, betaPos(t, haiku55, claudeCloakBetaPromptCacheScope), betaPos(t, haiku55, claudeCloakBetaCode), "tokens=%v", tokens)
	fullHaiku55 := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{Body: []byte(`{"model":"claude-haiku-5-5"}`), OAuthToken: true})
	require.Equal(t, 1, strings.Count(fullHaiku55, claudeCloakBetaCode))
	require.True(t, ContainsBetaToken(fullHaiku55, claudeCloakBetaEffort), "Haiku 5.5 supports effort")

	sdkEntry := ComputeClaudeCloakExtraBetas(ClaudeCloakBetaInput{
		Body:       []byte(`{"model":"claude-sonnet-5"}`),
		Entrypoint: "SDK-CLI",
	})
	require.NotContains(t, strings.Split(sdkEntry, ","), claudeCloakBetaRedactThinking)
	displayBody := ComputeClaudeCloakExtraBetas(ClaudeCloakBetaInput{
		Body: []byte(`{"model":"claude-sonnet-5","thinking":{"type":"adaptive","display":"updates"}}`),
	})
	require.NotContains(t, strings.Split(displayBody, ","), claudeCloakBetaRedactThinking)
	require.Contains(t, strings.Split(displayBody, ","), claudeCloakBetaThinkingUpdates)

	threadsBody := ComputeClaudeCloakExtraBetas(ClaudeCloakBetaInput{Body: []byte(`{"model":"claude-fable-5","thread":{"previous_message_id":"msg_1"}}`)})
	last := strings.Split(threadsBody, ",")
	require.Equal(t, claudeCloakBetaMessageThreads, last[len(last)-1])
}

func TestClaudeCloakBetaPassthroughThreadAndFilterRules(t *testing.T) {
	modelBody := []byte(`{"model":"claude-opus-5-5","max_tokens":64,"messages":[{"role":"user","content":"hello"}]}`)
	merged := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{
		Body:                modelBody,
		IncomingBeta:        claudeCloakBetaCode + "," + claudeCloakBetaInterleaved + "," + claudeCloakBetaContextManagement,
		BaseURL:             "https://api.anthropic.com/v1/messages?beta=true",
		ConfirmedClaudeCode: true,
		OAuthToken:          true,
	})
	require.True(t, ContainsBetaToken(merged, claudeCloakBetaToolProvenance))
	require.True(t, ContainsBetaToken(merged, claudeCloakBetaThinkingBinding))
	require.True(t, ContainsBetaToken(merged, claudeCloakBetaPromptCacheScope))
	require.True(t, ContainsBetaToken(merged, claudeCloakBetaClearAt))
	require.True(t, ContainsBetaToken(merged, claudeCloakBetaExtendedCacheTTL))
	require.Less(t, betaPos(t, merged, claudeCloakBetaPromptCacheScope), betaPos(t, merged, claudeCloakBetaClearAt))
	require.Less(t, betaPos(t, merged, claudeCloakBetaClearAt), betaPos(t, merged, claudeCloakBetaThinkingBinding))

	customGW := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{
		Body:                modelBody,
		IncomingBeta:        claudeCloakBetaCode + "," + claudeCloakBetaInterleaved,
		BaseURL:             "https://gateway.example.com",
		ConfirmedClaudeCode: true,
		OAuthToken:          true,
	})
	require.False(t, ContainsBetaToken(customGW, claudeCloakBetaToolProvenance))
	require.False(t, ContainsBetaToken(customGW, claudeCloakBetaThinkingBinding))
	require.False(t, ContainsBetaToken(customGW, claudeCloakBetaPromptCacheScope))

	// Passthrough anchor merge places restored betas before later canonical anchors.
	restored := ClaudeCloakMergePassthroughFirstPartyBetas(
		"claude-code-20250219,interleaved-thinking-2025-05-14,effort-2025-11-24",
		"tool-provenance-2026-10-26,effort-2025-11-24",
		false,
	)
	require.Equal(t, "claude-code-20250219,interleaved-thinking-2025-05-14,tool-provenance-2026-10-26,effort-2025-11-24", restored)
	extra := ComputeClaudeCloakExtraBetas(ClaudeCloakBetaInput{
		Body:         modelBody,
		IncomingBeta: claudeCloakBetaCode + "," + claudeCloakBetaToolProvenance,
		FilterSet:    map[string]struct{}{claudeCloakBetaThinkingBinding: {}},
	})
	extraTokens := strings.Split(extra, ",")
	require.NotContains(t, extraTokens, claudeCloakBetaCode)
	require.NotContains(t, extraTokens, claudeCloakBetaToolProvenance)
	require.NotContains(t, extraTokens, claudeCloakBetaThinkingBinding)
	require.Contains(t, extraTokens, claudeCloakBetaPromptCacheScope)
}

func TestClaudeCloakBetaThreadCountTokensUnmanagedAndUncloak(t *testing.T) {
	threadBody := []byte(`{"model":"claude-opus-5-5","thinking":{"type":"disabled"},"thread":{"previous_message_id":"msg_1"}}`)
	threadBetas := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{
		Body:         threadBody,
		IncomingBeta: claudeCloakBetaEffort + "," + claudeCloakBetaThinkingUpdates,
		ExtraBetas:   []string{claudeCloakBetaContext1M},
		OAuthToken:   true,
	})
	require.True(t, ContainsBetaToken(threadBetas, claudeCloakBetaEffort), "thread keeps effort on disabled thinking turn")
	require.True(t, ContainsBetaToken(threadBetas, claudeCloakBetaThinkingUpdates))
	require.True(t, ContainsBetaToken(threadBetas, claudeCloakBetaContext1M))
	require.True(t, ContainsBetaToken(threadBetas, claudeCloakBetaMessageThreads))

	filtered := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{
		Body:         threadBody,
		IncomingBeta: claudeCloakBetaEffort,
		FilterSet:    map[string]struct{}{claudeCloakBetaEffort: {}},
	})
	require.False(t, ContainsBetaToken(filtered, claudeCloakBetaEffort), "FilterSet applies last")

	ct := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{IsCountTokens: true, OAuthToken: true})
	require.Equal(t, "claude-code-20250219,oauth-2025-04-20,interleaved-thinking-2025-05-14,context-management-2025-06-27,token-counting-2024-11-01", ct)
	ctKey := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{IsCountTokens: true})
	require.False(t, ContainsBetaToken(ctKey, claudeCloakBetaOAuth))

	unknown := "future-feature-2030-01-01"
	unmanaged := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{
		Body:         []byte(`{"model":"claude-sonnet-5"}`),
		IncomingBeta: claudeCloakBetaAFKMode + "," + unknown + "," + unknown,
	})
	require.True(t, ContainsBetaToken(unmanaged, unknown))
	require.Equal(t, 1, strings.Count(unmanaged, unknown), "dedupes repeated caller tokens")
	require.Equal(t, 1, strings.Count(unmanaged, claudeCloakBetaAFKMode), "managed afk-mode emitted once via baseline slot")
	require.True(t, ClaudeCloakIsManagedBeta(claudeCloakBetaAFKMode))
	require.False(t, ClaudeCloakIsManagedBeta(unknown))

	uncloak := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{
		Body:         []byte(`{"model":"claude-sonnet-5","speed":"fast"}`),
		IncomingBeta: claudeCloakBetaAFKMode + "," + claudeCloakBetaCode + "," + claudeCloakBetaFallbackCredit,
		OAuthToken:   true,
		Uncloak:      true,
	})
	for _, gone := range []string{claudeCloakBetaCode, claudeCloakBetaOAuth, claudeCloakBetaRedactThinking, claudeCloakBetaAFKMode, claudeCloakBetaFallbackCredit} {
		require.False(t, ContainsBetaToken(uncloak, gone), "uncloak strips %s from %s", gone, uncloak)
	}
}

func betaPos(t *testing.T, header, token string) int {
	t.Helper()
	for i, part := range strings.Split(header, ",") {
		if strings.TrimSpace(part) == token {
			return i
		}
	}
	t.Fatalf("token %q not found in %q", token, header)
	return -1
}
