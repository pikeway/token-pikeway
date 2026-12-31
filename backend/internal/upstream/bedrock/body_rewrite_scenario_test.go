package bedrock

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	claude "github.com/TokenFlux/TokenRouter/internal/protocol/anthropic"
)

// body_rewrite_scenario_test.go compares pre-change Bedrock request rewrites and
// byte-field reads verbatim against zero-copy span implementations.

func refRemoveCustom(body []byte) []byte {
	tools := gjson.GetBytes(body, "tools")
	if !tools.Exists() || !tools.IsArray() {
		return body
	}
	var err error
	for i := range tools.Array() {
		body, err = sjson.DeleteBytes(body, fmt.Sprintf("tools.%d.custom", i))
		if err != nil {
			continue
		}
	}
	return body
}

func refSanitizeCC(body []byte, modelID string) []byte {
	isClaude45 := len(bedrockExecutionRules(modelID, nil).CacheTTL) > 0
	if topCC := gjson.GetBytes(body, "cache_control"); topCC.Exists() && topCC.IsObject() {
		body = DeleteCacheControlUnsupportedFields(body, "cache_control", topCC, isClaude45)
	}
	if systemArr := gjson.GetBytes(body, "system"); systemArr.Exists() && systemArr.IsArray() {
		for i, item := range systemArr.Array() {
			if !item.IsObject() {
				continue
			}
			cc := item.Get("cache_control")
			if !cc.Exists() || !cc.IsObject() {
				continue
			}
			body = DeleteCacheControlUnsupportedFields(body, fmt.Sprintf("system.%d.cache_control", i), cc, isClaude45)
		}
	}
	if toolsArr := gjson.GetBytes(body, "tools"); toolsArr.Exists() && toolsArr.IsArray() {
		for i, item := range toolsArr.Array() {
			if !item.IsObject() {
				continue
			}
			cc := item.Get("cache_control")
			if !cc.Exists() || !cc.IsObject() {
				continue
			}
			body = DeleteCacheControlUnsupportedFields(body, fmt.Sprintf("tools.%d.cache_control", i), cc, isClaude45)
		}
	}
	messages := gjson.GetBytes(body, "messages")
	if !messages.Exists() || !messages.IsArray() {
		return body
	}
	for mi, msg := range messages.Array() {
		if !msg.IsObject() {
			continue
		}
		content := msg.Get("content")
		if !content.Exists() || !content.IsArray() {
			continue
		}
		for ci, block := range content.Array() {
			if !block.IsObject() {
				continue
			}
			cc := block.Get("cache_control")
			if !cc.Exists() || !cc.IsObject() {
				continue
			}
			body = DeleteCacheControlUnsupportedFields(body, fmt.Sprintf("messages.%d.content.%d.cache_control", mi, ci), cc, isClaude45)
		}
	}
	return body
}

func refSanitizeIDs(body []byte) []byte {
	messages := gjson.GetBytes(body, "messages")
	if !messages.Exists() || !messages.IsArray() {
		return body
	}
	for mi, msg := range messages.Array() {
		content := msg.Get("content")
		if !content.Exists() || !content.IsArray() {
			continue
		}
		for ci, block := range content.Array() {
			switch block.Get("type").String() {
			case "tool_use":
				body = SanitizeIDField(body, block.Get("id").String(), fmt.Sprintf("messages.%d.content.%d.id", mi, ci))
			case "tool_result":
				body = SanitizeIDField(body, block.Get("tool_use_id").String(), fmt.Sprintf("messages.%d.content.%d.tool_use_id", mi, ci))
			}
		}
	}
	return body
}

func refSanitizeFieldsBeta(body []byte, betaTokens []string) []byte {
	if !ContainsBedrockBetaToken(betaTokens, claude.BetaContextManagement) && gjson.GetBytes(body, "context_management").Exists() {
		body, _ = sjson.DeleteBytes(body, "context_management")
	}
	if !ContainsBedrockBetaToken(betaTokens, claude.BetaFastMode) && gjson.GetBytes(body, "speed").Exists() {
		body, _ = sjson.DeleteBytes(body, "speed")
	}
	if !ContainsBedrockBetaToken(betaTokens, claude.BetaServerSideFallback) && gjson.GetBytes(body, "fallbacks").Exists() {
		body, _ = sjson.DeleteBytes(body, "fallbacks")
	}
	if !ContainsAnyBedrockBetaToken(betaTokens, claude.BetaServerSideFallback, claude.BetaFallbackCredit, claude.BetaFallbackCreditLegacy) &&
		gjson.GetBytes(body, "fallback_credit_token").Exists() {
		body, _ = sjson.DeleteBytes(body, "fallback_credit_token")
	}
	return body
}

func refSanitizeCCFields(body []byte) []byte {
	if gjson.GetBytes(body, "service_tier").Exists() {
		body, _ = sjson.DeleteBytes(body, "service_tier")
	}
	if gjson.GetBytes(body, "interface_geo").Exists() {
		body, _ = sjson.DeleteBytes(body, "interface_geo")
	}
	if gjson.GetBytes(body, "context_management").Exists() {
		body, _ = sjson.DeleteBytes(body, "context_management")
	}
	if gjson.GetBytes(body, "fallbacks").Exists() {
		body, _ = sjson.DeleteBytes(body, "fallbacks")
	}
	if gjson.GetBytes(body, "fallback_credit_token").Exists() {
		body, _ = sjson.DeleteBytes(body, "fallback_credit_token")
	}
	if !gjson.GetBytes(body, "max_tokens").Exists() {
		body, _ = sjson.SetBytes(body, "max_tokens", DefaultCCMaxTokens)
	}
	if !gjson.GetBytes(body, "anthropic_version").Exists() {
		body, _ = sjson.SetBytes(body, "anthropic_version", "bedrock-2023-05-31")
	}
	return body
}

func refPrepare(body []byte, modelID string, betaTokens []string, ccCompat bool) ([]byte, error) {
	betaTokens = FilterBedrockBetaTokens(betaTokens)
	body = refSanitizeFieldsBeta(body, betaTokens)
	var err error
	body, err = sjson.SetBytes(body, "anthropic_version", "bedrock-2023-05-31")
	if err != nil {
		return nil, err
	}
	if len(betaTokens) > 0 {
		body, err = sjson.SetBytes(body, "anthropic_beta", betaTokens)
		if err != nil {
			return nil, err
		}
	} else {
		body, _ = sjson.DeleteBytes(body, "anthropic_beta")
	}
	body, _ = sjson.DeleteBytes(body, "provider")
	body, _ = sjson.DeleteBytes(body, "metadata")
	body, err = sjson.DeleteBytes(body, "model")
	if err != nil {
		return nil, err
	}
	body, err = sjson.DeleteBytes(body, "stream")
	if err != nil {
		return nil, err
	}
	body = ConvertOutputFormatToInlineSchema(body)
	body, err = sjson.DeleteBytes(body, "output_config")
	if err != nil {
		return nil, err
	}
	body = refRemoveCustom(body)
	body = refSanitizeCC(body, modelID)
	if ccCompat {
		body = SanitizeBedrockThinking(body, modelID)
		body = refSanitizeIDs(body)
	}
	return body, nil
}

func bedrockEdgeBodies() [][]byte {
	return [][]byte{
		nil,
		{},
		[]byte(`{}`), []byte(`{"tools":[],"messages":[]}`),
		[]byte(`{"model":"m","provider":{},"metadata":{"a":1},"stream":true,"messages":[{"role":"user","content":"hi"}],"tools":[{"name":"a","custom":{"x":1},"input_schema":{"maximum":18446744073709551615}},{"name":"b"}]}`),
		[]byte(`{"tools":[{"name":"a","custom":null,"custom":{"second":true}},{"name":"b","\u0063ustom":{"esc":1}},{"custom":{"only":1},"custom":{"dup":2}}]}`),
		[]byte(`{"cache_control":{"type":"ephemeral","scope":"global","ttl":"5m"},"system":[{"cache_control":{"type":"ephemeral","scope":"global","ttl":"2h","ttl":"5m"}}],"tools":[{"cache_control":{"type":"ephemeral","ttl":123}}],"messages":[{"role":"user","content":[{"type":"text","text":"x","cache_control":{"type":"ephemeral","ttl":"1h","scope":"s"}}]}]}`),
		[]byte(`{"messages":[{"role":"assistant","content":[{"type":"tool_use","id":"toolu:a/b中😀\"\\","input":{"n":123456789012345678901234567890}},{"type":"tool_result","tool_use_id":"a:b_c-d","content":"ok"}]}]}`),
		[]byte(`{"messages":[{"role":"user","content":[{"type":"tool_use","id":12345},{"type":"tool_result","tool_use_id":""},{"type":"tool_use","id":"ok_ID-1"}]}],"context_management":{"a":1},"speed":"fast","fallbacks":[1],"fallback_credit_token":"t"}`),
	}
}

func randomBedrockBody(seed uint64) []byte {
	next := func(n uint64) uint64 {
		seed = seed*6364136223846793005 + 1442695040888963407
		return (seed >> 32) % n
	}
	ttls := []string{"", `,"ttl":"5m"`, `,"ttl":"1h"`, `,"ttl":"2h"`}
	scopes := []string{"", `,"scope":"global"`}
	ids := []string{"toolu_ok-1", "toolu:bad/id", `工:具😀`, `a\"b`, `simple`}
	var b bytes.Buffer
	_, _ = b.WriteString(`{"tools":[`)
	nt := next(6)
	for i := range int(nt) {
		if i > 0 {
			_ = b.WriteByte(',')
		}
		custom := ""
		if next(2) == 0 {
			custom = `,"custom":{"defer_loading":true,"big":12345678901234567890}`
		}
		_, _ = fmt.Fprintf(&b, `{"name":"t%d","type":"tool"%s,"cache_control":{"type":"ephemeral"%s%s}}`, i, custom, ttls[next(4)], scopes[next(2)])
	}
	_, _ = fmt.Fprintf(&b, `],"system":[{"type":"text","text":"s","cache_control":{"type":"ephemeral"%s%s}}]`, ttls[next(4)], scopes[next(2)])
	_, _ = b.WriteString(`,"messages":[`)
	nm := next(8)
	for i := range int(nm) {
		if i > 0 {
			_ = b.WriteByte(',')
		}
		_, _ = b.WriteString(`{"role":"assistant","content":[`)
		nb := next(4)
		for j := range int(nb) {
			if j > 0 {
				_ = b.WriteByte(',')
			}
			typ := "tool_use"
			field := "id"
			if next(2) == 0 {
				typ = "tool_result"
				field = "tool_use_id"
			}
			_, _ = fmt.Fprintf(&b, `{"type":"%s","%s":"%s","input":{"big":18446744073709551615},"cache_control":{"type":"ephemeral"%s%s}}`, typ, field, ids[next(5)], ttls[next(4)], scopes[next(2)])
		}
		_, _ = b.WriteString(`]}`)
	}
	_ = b.WriteByte(']')
	if next(2) == 0 {
		_, _ = b.WriteString(`,"stream":true,"model":"claude","provider":{"p":1},"metadata":{"m":1}`)
	}
	if next(2) == 0 {
		_, _ = b.WriteString(`,"context_management":{"x":1},"speed":"fast","fallbacks":["x"],"fallback_credit_token":"abc"}`)
	} else {
		_ = b.WriteByte('}')
	}
	return b.Bytes()
}

func TestBedrockBodyRewritesDifferential(t *testing.T) {
	models := []string{"us.anthropic.claude-opus-4-6-v1", "anthropic.claude-3-5-sonnet-20241022-v2:0"}
	bodies := bedrockEdgeBodies()
	for i := range 2500 {
		bodies = append(bodies, randomBedrockBody(uint64(i+1)))
	}
	for i, body := range bodies {
		gotR := RemoveCustomFieldFromTools(body)
		wantR := refRemoveCustom(body)
		require.True(t, bytes.Equal(gotR, wantR), "custom case %d\nwant %s\ngot  %s", i, wantR, gotR)

		gotIDs := SanitizeBedrockToolUseIDs(body)
		wantIDs := refSanitizeIDs(body)
		require.True(t, bytes.Equal(gotIDs, wantIDs), "ids case %d\nwant %s\ngot  %s", i, wantIDs, gotIDs)

		for _, model := range models {
			gotCC := SanitizeBedrockCacheControl(body, model)
			wantCC := refSanitizeCC(body, model)
			require.True(t, bytes.Equal(gotCC, wantCC), "cc model %s case %d\nwant %s\ngot  %s", model, i, wantCC, gotCC)
		}
		gotF := refSanitizeFieldsBeta(body, nil)
		wantF := SanitizeBedrockFieldsForBetaTokens(body, nil)
		require.True(t, bytes.Equal(gotF, wantF))

		gotCCF := SanitizeBedrockCCFields(body)
		wantCCF := refSanitizeCCFields(body)
		require.True(t, bytes.Equal(gotCCF, wantCCF), "cc fields case %d\nwant %s\ngot %s", i, wantCCF, gotCCF)

		gotP, errP := PrepareBedrockRequestBodyWithTokens(body, "us.anthropic.claude-opus-4-6-v1", []string{"context-management-2025-06-27"}, true)
		wantP, errW := refPrepare(body, "us.anthropic.claude-opus-4-6-v1", []string{"context-management-2025-06-27"}, true)
		if errW == nil {
			require.NoError(t, errP)
			require.True(t, bytes.Equal(gotP, wantP), "prepare case %d\nwant %s\ngot  %s", i, wantP, gotP)
		} else {
			require.Error(t, errP)
		}
	}

	payload := []byte(`{"bytes":"` + base64.StdEncoding.EncodeToString([]byte(`{"type":"ping","big":12345678901234567890}`)) + `"}`)
	require.Equal(t, ExtractBedrockChunkData(payload), mustRefChunk(t, payload))
	escapedPayload := []byte(`{"by\u0074es":"` + base64.StdEncoding.EncodeToString([]byte("ok")) + `"}`)
	require.Equal(t, mustRefChunk(t, escapedPayload), ExtractBedrockChunkData(escapedPayload))
	require.Nil(t, ExtractBedrockChunkData([]byte(`{"other":"x"}`)))
}

func mustRefChunk(t *testing.T, payload []byte) []byte {
	t.Helper()
	b64 := gjson.GetBytes(payload, "bytes").String()
	if b64 == "" {
		return nil
	}
	out, err := base64.StdEncoding.DecodeString(b64)
	require.NoError(t, err)
	return out
}

func benchmarkBedrockBody() []byte {
	var b bytes.Buffer
	b.Grow(36 * 1024)
	_, _ = b.WriteString(`{"model":"claude-opus-4-6","max_tokens":64000,"tools":[`)
	for i := range 20 {
		if i > 0 {
			_ = b.WriteByte(',')
		}
		custom := ""
		if i%2 == 0 {
			custom = `,"custom":{"defer_loading":true,"payload":"` + string(bytes.Repeat([]byte("z"), 80)) + `"}`
		}
		_, _ = fmt.Fprintf(&b, `{"name":"tool_%d","type":"tool"%s,"input_schema":{"type":"object","maximum":9007199254740993},"cache_control":{"type":"ephemeral","ttl":"5m","scope":"global"}}`, i, custom)
	}
	_, _ = b.WriteString(`],"system":[{"type":"text","text":"` + string(bytes.Repeat([]byte("sys "), 200)) + `","cache_control":{"type":"ephemeral","ttl":"5m"}}],"messages":[`)
	for i := range 30 {
		if i > 0 {
			_ = b.WriteByte(',')
		}
		_, _ = fmt.Fprintf(&b, `{"role":"assistant","content":[{"type":"tool_use","id":"toolu:bad/%d","input":{"order":12345678901234567890},"cache_control":{"type":"ephemeral","scope":"global"}},{"type":"tool_result","tool_use_id":"toolu:bad/%d"}]}`, i, i)
	}
	_ = b.WriteByte(']')
	_ = b.WriteByte('}')
	return b.Bytes()
}

func BenchmarkBedrockMissingFieldDelete(b *testing.B) {
	body := benchmarkBedrockBody()
	b.Run("view_precheck", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(body)))
		for b.Loop() {
			out, err := deleteBedrockJSONFieldIfPresent(body, "service_tier")
			if err != nil {
				b.Fatal(err)
			}
			_ = out
		}
	})
	b.Run("sjson_always_copy", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(body)))
		for b.Loop() {
			out, err := sjson.DeleteBytes(body, "service_tier")
			if err != nil {
				b.Fatal(err)
			}
			_ = out
		}
	})
}

func BenchmarkBedrockRequestBodyRewrites(b *testing.B) {
	body := benchmarkBedrockBody()
	b.Run("custom/new", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(body)))
		for b.Loop() {
			_ = RemoveCustomFieldFromTools(body)
		}
	})
	b.Run("custom/ref", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(body)))
		for b.Loop() {
			_ = refRemoveCustom(body)
		}
	})
	b.Run("cache_control/new", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(body)))
		for b.Loop() {
			_ = SanitizeBedrockCacheControl(body, "us.anthropic.claude-opus-4-6-v1")
		}
	})
	b.Run("cache_control/ref", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(body)))
		for b.Loop() {
			_ = refSanitizeCC(body, "us.anthropic.claude-opus-4-6-v1")
		}
	})
	b.Run("ids/new", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(body)))
		for b.Loop() {
			_ = SanitizeBedrockToolUseIDs(body)
		}
	})
	b.Run("ids/ref", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(body)))
		for b.Loop() {
			_ = refSanitizeIDs(body)
		}
	})
	b.Run("prepare/new", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(body)))
		for b.Loop() {
			if _, err := PrepareBedrockRequestBodyWithTokens(body, "us.anthropic.claude-opus-4-6-v1", nil, true); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("prepare/ref", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(body)))
		for b.Loop() {
			if _, err := refPrepare(body, "us.anthropic.claude-opus-4-6-v1", nil, true); err != nil {
				b.Fatal(err)
			}
		}
	})
}
