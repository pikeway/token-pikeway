package anthropic

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// pikeway_cloak_billing_fields_test.go verifies official billing turn fields.

func TestClaudeCloakBillingTurnOriginAndBuildText(t *testing.T) {
	require.Equal(t, "human", ClaudeCloakTurnOriginForEntrypoint("cli"))
	require.Equal(t, "human", ClaudeCloakTurnOriginForEntrypoint(""))
	require.Equal(t, "sdk", ClaudeCloakTurnOriginForEntrypoint("sdk-cli"))
	require.Equal(t, "sdk", ClaudeCloakTurnOriginForEntrypoint(" SDK-TS "))
	require.Equal(t, "sdk", ClaudeCloakTurnOriginForEntrypoint("sdk-py"))

	pid := uuid.NewString()
	body := []byte(`{"model":"claude-opus-5-5","messages":[{"role":"user","content":"hello world"}]}`)

	firstParty := ClaudeCloakBuildBillingHeaderText(ClaudeCloakBillingInput{
		Version:     "2.1.321",
		Entrypoint:  "sdk-cli",
		CCHSigning:  true,
		PromptID:    pid,
		PromptIndex: 0,
		TurnIndex:   1,
	}, body)
	require.True(t, strings.HasPrefix(firstParty, "x-anthropic-billing-header: cc_version=2.1.321."), firstParty)
	require.Contains(t, firstParty, "; cc_entrypoint=sdk-cli; cch=00000;")
	require.Contains(t, firstParty, "cc_prompt_id="+pid+";")
	require.Contains(t, firstParty, " cc_turn_origin=sdk; cc_prompt_index=0; cc_turn_index=1;", firstParty)

	gw := ClaudeCloakBuildBillingHeaderText(ClaudeCloakBillingInput{
		Version:    "2.1.321",
		Entrypoint: "cli",
		CCHSigning: true,
		PromptID:   pid,
		BaseURL:    "https://gateway.example.com",
	}, body)
	require.Contains(t, gw, " cc_turn_origin=human;")
	require.NotContains(t, gw, "cc_prompt_index=")
	require.NotContains(t, gw, "cc_turn_index=")

	subagent := ClaudeCloakBuildBillingHeaderText(ClaudeCloakBillingInput{
		Version:    "2.1.321",
		CCHSigning: true,
		PromptID:   pid,
		IsSubagent: true,
	}, body)
	require.Contains(t, subagent, " cc_is_subagent=true;")
	require.Contains(t, subagent, " cc_prompt_id="+pid+";")
	require.NotContains(t, subagent, "cc_turn_origin=")
	require.NotContains(t, subagent, "cc_prompt_index=")

	unsigned := ClaudeCloakBuildBillingHeaderText(ClaudeCloakBillingInput{Version: "2.1.321"}, body)
	require.NotContains(t, unsigned, "cch=")
	require.NotContains(t, unsigned, "cc_turn_origin=")

	probe := ClaudeCloakBuildBillingHeaderText(ClaudeCloakBillingInput{
		Version:    "2.1.321",
		CCHSigning: true,
		PromptID:   pid,
	}, []byte(`{"model":"claude-haiku-4-5-20251001","max_tokens":1,"messages":[{"role":"user","content":"quota"}]}`))
	require.NotContains(t, probe, "cc_turn_origin=")
	require.NotContains(t, probe, "cc_prompt_index=")
}

func TestClaudeCloakPromptIDAndTurnProgression(t *testing.T) {
	pid := ClaudeCloakDeterministicPromptID("seed-a")
	require.True(t, ClaudeCloakIsValidPromptID(pid), pid)
	require.Equal(t, pid, ClaudeCloakDeterministicPromptID("seed-a"))
	require.NotEqual(t, pid, ClaudeCloakDeterministicPromptID("seed-b"))
	require.False(t, ClaudeCloakIsValidPromptID("not-a-uuid"))
	// Version-1 UUID is rejected even though the hex shape matches.
	require.False(t, ClaudeCloakIsValidPromptID("11111111-1111-1111-8111-111111111111"))

	require.True(t, ClaudeCloakIsNewPromptTurn([]byte(`{"messages":[{"role":"user","content":"new question"}]}`)))
	require.False(t, ClaudeCloakIsNewPromptTurn([]byte(`{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1"}]}]}`)))
	require.False(t, ClaudeCloakIsNewPromptTurn([]byte(`{"messages":[{"role":"assistant","content":"answer"}]}`)))
	require.False(t, ClaudeCloakIsNewPromptTurn([]byte(`{"max_tokens":1,"messages":[{"role":"user","content":"quota"}]}`)))

	pi, ti := ClaudeCloakNextTurnCounters(0, 0, true, false)
	require.Equal(t, []int{0, 1}, []int{pi, ti})
	pi, ti = ClaudeCloakNextTurnCounters(pi, ti, false, true)
	require.Equal(t, []int{0, 2}, []int{pi, ti})
	pi, ti = ClaudeCloakNextTurnCounters(pi, ti, false, true)
	require.Equal(t, []int{0, 3}, []int{pi, ti})
	pi, ti = ClaudeCloakNextTurnCounters(pi, ti, true, true)
	require.Equal(t, []int{1, 1}, []int{pi, ti})
	pi, ti = ClaudeCloakNextTurnCounters(0, 0, false, true)
	require.Equal(t, []int{0, 2}, []int{pi, ti})
}

func TestClaudeCloakApplyBillingFieldsCompletePassthrough(t *testing.T) {
	body := []byte(`{"model":"claude-opus-5-5","system":"x-anthropic-billing-header: cc_version=2.1.321.abc; cc_entrypoint=cli;","messages":[{"role":"user","content":"hello"}]}`)
	out := ApplyClaudeCloakBillingFields(body, ClaudeCloakBillingInput{
		BaseURL:             "https://api.anthropic.com",
		CCHSigning:          true,
		CompletePassthrough: true,
	})
	system := gjson.GetBytes(out, "system")
	require.True(t, system.IsArray(), "string system normalized to text block array: %s", gjson.GetBytes(out, "system").Raw)
	text := system.Array()[0].Get("text").String()
	require.Contains(t, text, "cc_version=2.1.321.abc; cc_entrypoint=cli;")
	require.Regexp(t, `cc_prompt_id=[0-9a-f-]{36}; cc_turn_origin=human; cc_prompt_index=0; cc_turn_index=1;$`, text)

	// Existing caller tags are preserved and a second pass is idempotent.
	extractedPID := ClaudeCloakExtractBillingTag(text, "cc_prompt_id")
	out2 := ApplyClaudeCloakBillingFields(out, ClaudeCloakBillingInput{
		BaseURL:             "https://api.anthropic.com",
		CCHSigning:          true,
		CompletePassthrough: true,
	})
	require.Equal(t, out, out2)
	_, extractedFromTags := ClaudeCloakExtractBillingTags(out2)
	require.Equal(t, extractedPID, extractedFromTags)

	// Custom gateway or unsigned requests are left unchanged.
	gwOut := ApplyClaudeCloakBillingFields(body, ClaudeCloakBillingInput{
		BaseURL:             "https://gateway.example.com",
		CCHSigning:          true,
		CompletePassthrough: true,
	})
	require.Equal(t, body, gwOut)
	unsignedOut := ApplyClaudeCloakBillingFields(body, ClaudeCloakBillingInput{
		BaseURL:             "https://api.anthropic.com",
		CompletePassthrough: true,
	})
	require.Equal(t, body, unsignedOut)

	// Counter progression across prompt -> tool continuation -> next prompt.
	cur := ApplyClaudeCloakBillingFields(body, ClaudeCloakBillingInput{
		BaseURL:             "https://api.anthropic.com",
		CCHSigning:          true,
		CompletePassthrough: true,
		PromptID:            pidForTest(1),
		PromptIndex:         0,
		TurnIndex:           1,
	})
	t1 := ClaudeCloakExtractBillingTag(gjson.GetBytes(cur, "system.0.text").String(), "cc_turn_index")
	require.Equal(t, "1", t1)
	t1Prompt := ClaudeCloakExtractBillingTag(gjson.GetBytes(cur, "system.0.text").String(), "cc_prompt_id")

	cur2 := ApplyClaudeCloakBillingFields(cur, ClaudeCloakBillingInput{
		BaseURL:             "https://api.anthropic.com",
		CCHSigning:          true,
		CompletePassthrough: true,
		PromptID:            t1Prompt,
		PromptIndex:         0,
		TurnIndex:           2,
	})
	t2Text := gjson.GetBytes(cur2, "system.0.text").String()
	require.Equal(t, "1", ClaudeCloakExtractBillingTag(t2Text, "cc_turn_index"), "CompletePassthrough preserves existing caller tag")
	require.Equal(t, t1Prompt, ClaudeCloakExtractBillingTag(t2Text, "cc_prompt_id"))

	freshBody := ApplyClaudeCloakBillingFields(body, ClaudeCloakBillingInput{
		BaseURL:             "https://api.anthropic.com",
		CCHSigning:          true,
		CompletePassthrough: true,
		PromptID:            t1Prompt,
		PromptIndex:         0,
		TurnIndex:           2,
	})
	freshText := gjson.GetBytes(freshBody, "system.0.text").String()
	require.Equal(t, "2", ClaudeCloakExtractBillingTag(freshText, "cc_turn_index"), "continuation counter emitted when absent")
	require.Equal(t, "0", ClaudeCloakExtractBillingTag(freshText, "cc_prompt_index"))

	// Explicit PrevReqID and tag boundary parsing.
	prevBody := ApplyClaudeCloakBillingFields(cur, ClaudeCloakBillingInput{
		BaseURL:             "https://api.anthropic.com",
		CCHSigning:          true,
		CompletePassthrough: true,
		PrevReqID:           "req_abc123",
	})
	prevText := gjson.GetBytes(prevBody, "system.0.text").String()
	require.Contains(t, prevText, "cc_prev_req=req_abc123;")
	prevReq, _ := ClaudeCloakExtractBillingTags(prevBody)
	require.Equal(t, "req_abc123", prevReq)
	require.Equal(t, "", ClaudeCloakExtractBillingTag("x-anthropic-billing-header: xcc_turn_origin=bad;", "cc_turn_origin"))
}

func TestClaudeCloakApplyBillingFieldsWriteAndEnsureBlock(t *testing.T) {
	body := []byte(`{"model":"claude-sonnet-5","system":[{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.321.abc; cc_entrypoint=cli; custom=keep; cc_turn_origin=sdk;"},{"type":"text","text":"You are Claude Code"}],"messages":[{"role":"user","content":"hi"}]}`)
	pid := uuid.NewString()
	out := ApplyClaudeCloakBillingFields(body, ClaudeCloakBillingInput{
		Version:         "2.1.321",
		Entrypoint:      "cli",
		CCHSigning:      true,
		PromptID:        pid,
		PromptIndex:     2,
		TurnIndex:       5,
		WriteTurnFields: true,
	})
	text := gjson.GetBytes(out, "system.0.text").String()
	require.Contains(t, text, "custom=keep;")
	require.Contains(t, text, "cc_turn_origin=human;")
	require.NotContains(t, text, "cc_turn_origin=sdk")
	require.Contains(t, text, "cc_prompt_index=2;")
	require.Contains(t, text, "cc_turn_index=5;")
	require.Equal(t, "You are Claude Code", gjson.GetBytes(out, "system.1.text").String())

	// EnsureBillingBlock prepends a block when missing and preserves string system prompt.
	noBilling := []byte(`{"model":"claude-sonnet-5","system":"Original prompt","messages":[{"role":"user","content":"hi"}]}`)
	ensured := ApplyClaudeCloakBillingFields(noBilling, ClaudeCloakBillingInput{
		Version:            "2.1.346",
		Entrypoint:         "cli",
		CCHSigning:         true,
		EnsureBillingBlock: true,
		PromptIndex:        0,
		TurnIndex:          1,
	})
	sys := gjson.GetBytes(ensured, "system")
	require.Len(t, sys.Array(), 2)
	firstText := sys.Array()[0].Get("text").String()
	require.True(t, strings.HasPrefix(firstText, "x-anthropic-billing-header: cc_version=2.1.346."), firstText)
	require.Contains(t, firstText, "cc_turn_origin=human; cc_prompt_index=0; cc_turn_index=1;")
	require.Equal(t, "Original prompt", sys.Array()[1].Get("text").String())

	ensuredAgain := ApplyClaudeCloakBillingFields(ensured, ClaudeCloakBillingInput{
		EnsureBillingBlock: true,
	})
	require.Equal(t, ensured, ensuredAgain, "no duplicate billing block prepended")
}

func TestClaudeCloakApplyBillingFieldsIdentityRewrite(t *testing.T) {
	body := []byte(`{"model":"claude-sonnet-5","messages":[{"role":"user","content":"hello"}]}`)
	oldFP := claudeCloakComputeFingerprintText(claudeCloakBillingMessageText(body), "2.1.321")
	billing := "x-anthropic-billing-header: cc_version=2.1.321." + oldFP + "; cc_entrypoint=cli; cc_turn_origin=human;"
	body, err := sjson.SetRawBytes(body, "system", mustMarshalBillingBlock(t, billing))
	require.NoError(t, err)

	out := ApplyClaudeCloakBillingFields(body, ClaudeCloakBillingInput{
		Version:           "2.1.346",
		Entrypoint:        "sdk-cli",
		RewriteVersion:    true,
		RewriteEntrypoint: true,
	})
	text := gjson.GetBytes(out, "system.0.text").String()
	require.True(t, strings.HasPrefix(ClaudeCloakExtractBillingTag(text, "cc_version"), "2.1.346."))
	require.Contains(t, text, "cc_version=2.1.346.")
	require.Contains(t, text, "cc_entrypoint=sdk-cli;")
	require.Contains(t, text, "cc_turn_origin=sdk;")

	// Signed cch digits block rewrite unless allowed.
	signedBody, err := sjson.SetBytes(body, "system.0.text", strings.Replace(billing, "; cc_entrypoint", "; cch=ab12c; cc_entrypoint", 1))
	require.NoError(t, err)
	blocked := ApplyClaudeCloakBillingFields(signedBody, ClaudeCloakBillingInput{
		Entrypoint:        "sdk-cli",
		RewriteEntrypoint: true,
	})
	require.Contains(t, gjson.GetBytes(blocked, "system.0.text").String(), "cc_entrypoint=cli;")

	allowed := ApplyClaudeCloakBillingFields(signedBody, ClaudeCloakBillingInput{
		Entrypoint:         "sdk-cli",
		RewriteEntrypoint:  true,
		AllowSignedRewrite: true,
	})
	require.Contains(t, gjson.GetBytes(allowed, "system.0.text").String(), "cc_entrypoint=sdk-cli;")

	// String system stays string on identity rewrite and wrong fingerprint skips version rewrite.
	stringSys, err := sjson.SetBytes([]byte(`{"model":"claude-sonnet-5"}`), "system", "x-anthropic-billing-header: cc_version=2.1.321.000; cc_entrypoint=cli;")
	require.NoError(t, err)
	stringOut := ApplyClaudeCloakBillingFields(stringSys, ClaudeCloakBillingInput{
		Version:           "2.1.346",
		Entrypoint:        "cli",
		RewriteVersion:    true,
		RewriteEntrypoint: true,
	})
	require.Equal(t, gjson.String, gjson.GetBytes(stringOut, "system").Type)
	require.Equal(t, "x-anthropic-billing-header: cc_version=2.1.321.000; cc_entrypoint=cli;", gjson.GetBytes(stringOut, "system").String())
}

func TestClaudeCloakEnsureModelFallbacksAndDiagnosticsPairBetas(t *testing.T) {
	opus := []byte(`{"model":"claude-opus-5-5","messages":[{"role":"user","content":"hi"}]}`)
	withFB := ClaudeCloakEnsureModelFallbacks(opus, "")
	require.Equal(t, "claude-opus-4-8", gjson.GetBytes(withFB, "fallbacks.0.model").String())

	betas := ComputeClaudeCloakFinalBeta(ClaudeCloakBetaInput{Body: withFB, OAuthToken: true})
	for _, token := range []string{
		claudeCloakBetaPerTurnControl,
		claudeCloakBetaClearAt,
		claudeCloakBetaThinkingBinding,
		claudeCloakBetaServerSideFallback,
		claudeCloakBetaFallbackCredit,
	} {
		require.True(t, ContainsBetaToken(betas, token), "missing %s in %s", token, betas)
	}

	callerFB := []byte(`{"model":"claude-opus-5-5","fallbacks":[{"model":"claude-sonnet-5"}]}`)
	require.Equal(t, callerFB, ClaudeCloakEnsureModelFallbacks(callerFB, ""))
	require.Equal(t, opus, ClaudeCloakEnsureModelFallbacks(opus, "claude-opus-5"))

	fableFB := ClaudeCloakEnsureModelFallbacks([]byte(`{"model":"claude-fable-5-1"}`), "")
	require.Equal(t, "claude-opus-5", gjson.GetBytes(fableFB, "fallbacks.0.model").String())

	probe := []byte(`{"model":"claude-opus-5-5","max_tokens":1}`)
	require.Equal(t, probe, ClaudeCloakEnsureModelFallbacks(probe, ""))

	diagBody := ClaudeCloakSetDiagnostics(opus, "msg_01ABC")
	require.Equal(t, "msg_01ABC", gjson.GetBytes(diagBody, "diagnostics.previous_message_id").String())
	nullDiag := ClaudeCloakSetDiagnostics(opus, "")
	require.Equal(t, "null", gjson.GetBytes(nullDiag, "diagnostics.previous_message_id").Raw)
	diagBetas := ComputeClaudeCloakExtraBetas(ClaudeCloakBetaInput{Body: diagBody})
	require.Contains(t, strings.Split(diagBetas, ","), claudeCloakBetaCacheDiagnosis)
}

func pidForTest(n int) string {
	return fmt.Sprintf("00000000-0000-4000-8000-%012d", n)
}

func mustMarshalBillingBlock(t *testing.T, text string) []byte {
	t.Helper()
	block, err := json.Marshal(map[string]string{"type": "text", "text": text})
	require.NoError(t, err)
	return append(append([]byte{'['}, block...), ']')
}
