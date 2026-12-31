package requeststate_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/gateway/requeststate"
	protocolopenai "github.com/TokenFlux/TokenRouter/internal/protocol/openai"
	"github.com/TokenFlux/TokenRouter/internal/protocol/wirejson"
)

// responses_ingress_scan_test.go verifies memoized Responses field scans match
// individual field validators, invalidate on body replacement, and cut root scans.

func legacyStreamField(body []byte) (bool, bool) {
	v := gjson.GetBytes(body, "stream")
	if v.Exists() && v.Type != gjson.True && v.Type != gjson.False {
		return false, false
	}
	return v.Bool(), true
}

func legacyUltraEffort(body []byte) bool {
	efforts := []string{
		gjson.GetBytes(body, "reasoning.effort").String(),
		gjson.GetBytes(body, "reasoning_effort").String(),
		gjson.GetBytes(body, "output_config.effort").String(),
		gjson.GetBytes(body, "generationConfig.thinkingConfig.thinkingLevel").String(),
		gjson.GetBytes(body, "generation_config.thinking_config.thinking_level").String(),
		gjson.GetBytes(body, "response.reasoning.effort").String(),
		gjson.GetBytes(body, "response.reasoning_effort").String(),
		gjson.GetBytes(body, "session.reasoning.effort").String(),
		gjson.GetBytes(body, "session.reasoning_effort").String(),
	}
	for _, effort := range efforts {
		if strings.EqualFold(strings.TrimSpace(effort), "ultra") {
			return true
		}
	}
	return false
}

func TestScanResponsesIngressMatchesIndividualValidators(t *testing.T) {
	fixtures := []string{
		`{"model":"gpt-5.5","stream":true,"service_tier":"fast","previous_response_id":" resp_123 ","reasoning":{"effort":"high"}}`,
		`{"model":"gpt-5.5","stream":null,"service_tier":null,"previous_response_id":null}`,
		`{"model":"gpt-5.5","stream":"yes","service_tier":"bogus-tier-name","reasoning_effort":" ULTRA "}`,
		`{"model":123,"stream":false,"service_tier":"priority"}`,
		`{"model":"gpt-5.5","stream":1,"service_tier":42}`,
		`{"model":"gpt-5.5","session":{"reasoning":{"effort":"UlTrA"}}}`,
		`{"model":"gpt-5.5","generationConfig":{"thinkingConfig":{"thinkingLevel":"ultra"}}}`,
		`{"model":"gpt-5.5","response":{"reasoning_effort":"ultra"}}`,
		`{"stream":false,"stream":true,"model":"first","model":"second","service_tier":"auto","service_tier":"bad"}`,
		`{}`,
		`[]`,
	}
	for i, fixture := range fixtures {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			body := []byte(fixture)
			ctx := requeststate.WithBodyValidationMemo(context.Background())
			got := requeststate.ScanResponsesIngress(ctx, body)
			mr := wirejson.ParseView(body).Get("model")
			require.Equal(t, mr.Exists(), got.ModelExists)
			require.Equal(t, mr.Exists() && mr.Type == gjson.String, got.ModelIsString)
			if mr.Exists() && mr.Type == gjson.String {
				require.Equal(t, mr.String(), got.Model)
			}
			wantStream, wantStreamOK := legacyStreamField(body)
			require.Equal(t, wantStream, got.Stream)
			require.Equal(t, wantStreamOK, got.StreamValid)
			wantTier, wantTierErr := protocolopenai.ValidateServiceTierField(body)
			require.Equal(t, wantTier, got.ServiceTier)
			require.Equal(t, wantTierErr != nil, got.ServiceTierErr != nil)
			if wantTierErr != nil {
				require.Equal(t, wantTierErr.Error(), got.ServiceTierErr.Error())
			}
			require.Equal(t, strings.TrimSpace(wirejson.ParseView(body).Get("previous_response_id").String()), got.PreviousResponseID)
			require.Equal(t, legacyUltraEffort(body), got.UltraEffort)
			require.Equal(t, legacyUltraEffort(body), requeststate.ValidateOpenAIReasoningEffortForContext(ctx, body, "gpt-5.5") != nil)
			require.Equal(t, legacyUltraEffort(body), requeststate.ValidateOpenAIReasoningEffort(body, "gpt-5.5") != nil)
		})
	}
}

func TestScanResponsesIngressCountsAndInvalidatesOnReplacement(t *testing.T) {
	ctx := requeststate.WithBodyValidationMemo(context.Background())
	body1 := []byte(`{"model":"m1","stream":true,"service_tier":"fast","reasoning":{"effort":"high"}}`)
	fields := requeststate.ScanResponsesIngress(ctx, body1)
	require.Equal(t, "m1", fields.Model)
	require.NoError(t, requeststate.ValidateOpenAIReasoningEffortForContext(ctx, body1, fields.Model))
	_ = requeststate.ScanResponsesIngress(ctx, body1)
	require.Equal(t, 1, requeststate.BodyFieldScanRuns(ctx), "same slice should scan once")

	body2 := []byte(`{"model":"m2","stream":false,"service_tier":"bad","reasoning":{"effort":"ultra"}}`)
	fields2 := requeststate.ScanResponsesIngress(ctx, body2)
	require.Equal(t, "m2", fields2.Model)
	require.False(t, fields2.Stream)
	require.Error(t, requeststate.ValidateOpenAIReasoningEffortForContext(ctx, body2, fields2.Model))
	require.Equal(t, 2, requeststate.BodyFieldScanRuns(ctx), "replacement slice must trigger one fresh scan")

	// Rewriting bytes in place at the same backing array would violate immutability;
	// assigning a fresh slice (the body replacement contract) is detected.
	requeststate.ClearBodyValidationMemo(ctx)
	_ = requeststate.ScanResponsesIngress(ctx, body2)
	require.Equal(t, 3, requeststate.BodyFieldScanRuns(ctx), "ClearBodyValidationMemo keeps cumulative counter and clears cached slices")
}

func BenchmarkResponsesIngressFieldScanChain(b *testing.B) {
	prefix := []byte(`{"model":"gpt-5.5","stream":true,"service_tier":"priority","reasoning":{"effort":"high"},"input":[{"type":"message","role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,`)
	suffix := []byte(`"}]}]}`)

	legacyChain := func(body []byte) (string, bool, string, string, bool) {
		mr := wirejson.ParseView(body).Get("model")
		model := mr.String()
		v := gjson.GetBytes(body, "stream")
		streamOK := !v.Exists() || v.Type == gjson.True || v.Type == gjson.False
		stream := v.Bool() && streamOK
		tier, _ := protocolopenai.ValidateServiceTierField(body)
		prev := strings.TrimSpace(wirejson.ParseView(body).Get("previous_response_id").String())
		_ = legacyUltraEffort(body)
		return model, stream, tier, prev, streamOK
	}

	for _, size := range []int{8 << 20, 32 << 20} {
		img := make([]byte, size)
		for i := range img {
			img[i] = 'A'
		}
		body := make([]byte, 0, len(prefix)+len(img)+len(suffix))
		body = append(body, prefix...)
		body = append(body, img...)
		body = append(body, suffix...)

		b.Run(fmt.Sprintf("size_%d/legacy_multi_scan", size), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				model, stream, tier, prev, ok := legacyChain(body)
				if model != "gpt-5.5" || !stream || tier != "priority" || prev != "" || !ok {
					b.Fatal("unexpected legacy chain result")
				}
			}
		})
		b.Run(fmt.Sprintf("size_%d/memo_cold_per_request_scan", size), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				ctx := requeststate.WithBodyValidationMemo(context.Background())
				f := requeststate.ScanResponsesIngress(ctx, body)
				_ = requeststate.ValidateOpenAIReasoningEffortForContext(ctx, body, f.Model)
				if f.Model != "gpt-5.5" || !f.Stream || f.ServiceTier != "priority" {
					b.Fatal("unexpected memo scan result")
				}
			}
		})
		b.Run(fmt.Sprintf("size_%d/memo_reused_within_request", size), func(b *testing.B) {
			ctx := requeststate.WithBodyValidationMemo(context.Background())
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				f := requeststate.ScanResponsesIngress(ctx, body)
				_ = requeststate.ValidateOpenAIReasoningEffortForContext(ctx, body, f.Model)
				if f.Model != "gpt-5.5" {
					b.Fatal("unexpected memo hit result")
				}
			}
		})
	}
}
