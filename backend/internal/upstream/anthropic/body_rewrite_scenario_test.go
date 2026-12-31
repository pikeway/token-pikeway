package anthropic

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	logger "github.com/TokenFlux/TokenRouter/internal/infra/telemetry/logging"
)

// body_rewrite_scenario_test.go compares the pre-change Anthropic body rewrites
// verbatim against the span-splicing implementations and benchmarks both.

func refMayContainCC(body []byte) bool {
	return len(body) > 0 && (bytes.Contains(body, []byte("cache_control")) || bytes.Contains(body, []byte(`\u`)))
}

func refEnforceCacheControlLimit(body []byte) []byte {
	return refRaiseTTL(refLimitBlocks(body))
}

func refRaiseTTL(body []byte) []byte {
	if !bytes.Contains(body, []byte(CacheTTLTarget1h)) {
		return body
	}
	_, messagePaths, toolPaths, systemPaths := CollectCacheControlPaths(body)
	paths := make([]string, 0, len(toolPaths)+len(systemPaths)+len(messagePaths)+1)
	paths = append(paths, toolPaths...)
	paths = append(paths, systemPaths...)
	paths = append(paths, messagePaths...)
	if gjson.GetBytes(body, "cache_control").Exists() {
		paths = append(paths, "cache_control")
	}
	last := -1
	for i, path := range paths {
		if gjson.GetBytes(body, path+".ttl").String() == CacheTTLTarget1h {
			last = i
		}
	}
	out := body
	for _, path := range paths[:last+1] {
		marker := gjson.GetBytes(out, path)
		if marker.Get("type").String() != "ephemeral" || marker.Get("ttl").String() == CacheTTLTarget1h {
			continue
		}
		if next, ok := SetJSONValueBytes(out, path+".ttl", CacheTTLTarget1h); ok {
			out = next
		}
	}
	return out
}

func refLimitBlocks(body []byte) []byte {
	if len(body) == 0 {
		return body
	}
	invalidThinking, messagePaths, toolPaths, systemPaths := CollectCacheControlPaths(body)
	out := body
	modified := false
	for _, item := range invalidThinking {
		if !gjson.GetBytes(out, item.Path).Exists() {
			continue
		}
		next, ok := DeleteJSONPathBytes(out, item.Path)
		if !ok {
			continue
		}
		out = next
		modified = true
		logger.LegacyPrintf("service.gateway", "%s", item.Log)
	}
	count := len(messagePaths) + len(toolPaths) + len(systemPaths)
	if refMayContainCC(out) && gjson.GetBytes(out, "cache_control").Exists() {
		count++
	}
	if count <= MaxCacheControlBlocks {
		if modified {
			return out
		}
		return body
	}
	remaining := count - MaxCacheControlBlocks
	for i := len(toolPaths) - 1; i >= 0 && remaining > 0; i-- {
		path := toolPaths[i]
		if !gjson.GetBytes(out, path).Exists() {
			continue
		}
		next, ok := DeleteJSONPathBytes(out, path)
		if !ok {
			continue
		}
		out = next
		modified = true
		remaining--
	}
	for _, path := range messagePaths {
		if remaining <= 0 {
			break
		}
		if !gjson.GetBytes(out, path).Exists() {
			continue
		}
		next, ok := DeleteJSONPathBytes(out, path)
		if !ok {
			continue
		}
		out = next
		modified = true
		remaining--
	}
	for i := len(systemPaths) - 1; i >= 0 && remaining > 0; i-- {
		path := systemPaths[i]
		if !gjson.GetBytes(out, path).Exists() {
			continue
		}
		next, ok := DeleteJSONPathBytes(out, path)
		if !ok {
			continue
		}
		out = next
		modified = true
		remaining--
	}
	if modified {
		return out
	}
	return body
}

func refNormalizeSystem(body []byte) ([]byte, bool) {
	sys := gjson.GetBytes(body, "system")
	if !sys.Exists() {
		return body, false
	}
	out := body
	modified := false
	switch {
	case sys.Type == gjson.String:
		sanitized := SanitizeSystemText(sys.String())
		if sanitized != sys.String() {
			if next, ok := SetJSONValueBytes(out, "system", sanitized); ok {
				out = next
				modified = true
			}
		}
	case sys.IsArray():
		index := 0
		sys.ForEach(func(_, item gjson.Result) bool {
			if item.Get("type").String() == "text" {
				textResult := item.Get("text")
				if textResult.Exists() && textResult.Type == gjson.String {
					text := textResult.String()
					sanitized := SanitizeSystemText(text)
					if sanitized != text {
						if next, ok := SetJSONValueBytes(out, fmt.Sprintf("system.%d.text", index), sanitized); ok {
							out = next
							modified = true
						}
					}
				}
			}
			index++
			return true
		})
	}
	return out, modified
}

func refForceTTL(body []byte, ttl string) []byte {
	if len(body) == 0 || ttl == "" || !refMayContainCC(body) {
		return body
	}
	root := parseAnthropicBodyView(body)
	out := body
	var paths []string
	addPath := func(path string, value gjson.Result) {
		cc := value.Get("cache_control")
		if !cc.Exists() || cc.Get("type").String() != "ephemeral" || cc.Get("ttl").String() == ttl {
			return
		}
		paths = append(paths, path+".cache_control.ttl")
	}
	if topCC := root.Get("cache_control"); topCC.Exists() && topCC.Get("type").String() == "ephemeral" && topCC.Get("ttl").String() != ttl {
		paths = append(paths, "cache_control.ttl")
	}
	if system := root.Get("system"); system.IsArray() {
		idx := -1
		system.ForEach(func(_, block gjson.Result) bool {
			idx++
			addPath(fmt.Sprintf("system.%d", idx), block)
			return true
		})
	}
	if messages := root.Get("messages"); messages.IsArray() {
		msgIdx := -1
		messages.ForEach(func(_, msg gjson.Result) bool {
			msgIdx++
			if content := msg.Get("content"); content.IsArray() {
				contentIdx := -1
				content.ForEach(func(_, block gjson.Result) bool {
					contentIdx++
					addPath(fmt.Sprintf("messages.%d.content.%d", msgIdx, contentIdx), block)
					return true
				})
			}
			return true
		})
	}
	if tools := root.Get("tools"); tools.IsArray() {
		idx := -1
		tools.ForEach(func(_, tool gjson.Result) bool {
			idx++
			addPath(fmt.Sprintf("tools.%d", idx), tool)
			return true
		})
	}
	for _, path := range paths {
		if next, err := sjson.SetBytes(out, path, ttl); err == nil {
			out = next
		}
	}
	return out
}

func refStripTTL(body []byte) []byte {
	if len(body) == 0 || !refMayContainCC(body) {
		return body
	}
	root := parseAnthropicBodyView(body)
	var paths []string
	addPath := func(path string, value gjson.Result) {
		cc := value.Get("cache_control")
		if !cc.Exists() || cc.Get("type").String() != "ephemeral" || !cc.Get("ttl").Exists() {
			return
		}
		paths = append(paths, path+".cache_control.ttl")
	}
	if topCC := root.Get("cache_control"); topCC.Exists() && topCC.Get("type").String() == "ephemeral" && topCC.Get("ttl").Exists() {
		paths = append(paths, "cache_control.ttl")
	}
	if system := root.Get("system"); system.IsArray() {
		idx := -1
		system.ForEach(func(_, block gjson.Result) bool {
			idx++
			addPath(fmt.Sprintf("system.%d", idx), block)
			return true
		})
	}
	if messages := root.Get("messages"); messages.IsArray() {
		msgIdx := -1
		messages.ForEach(func(_, msg gjson.Result) bool {
			msgIdx++
			if content := msg.Get("content"); content.IsArray() {
				contentIdx := -1
				content.ForEach(func(_, block gjson.Result) bool {
					contentIdx++
					addPath(fmt.Sprintf("messages.%d.content.%d", msgIdx, contentIdx), block)
					return true
				})
			}
			return true
		})
	}
	if tools := root.Get("tools"); tools.IsArray() {
		idx := -1
		tools.ForEach(func(_, tool gjson.Result) bool {
			idx++
			addPath(fmt.Sprintf("tools.%d", idx), tool)
			return true
		})
	}
	out := body
	for _, path := range paths {
		if next, err := sjson.DeleteBytes(out, path); err == nil {
			out = next
		}
	}
	return out
}

func refNormalizeDateline(body []byte) ([]byte, []DatelineHit, bool) {
	if len(body) == 0 {
		return body, nil, false
	}
	out := body
	var hits []DatelineHit
	changed := false
	sys := gjson.GetBytes(out, "system")
	if sys.Exists() {
		switch {
		case sys.Type == gjson.String:
			normalized, sysHits := NormalizeText(sys.String())
			if normalized != sys.String() {
				if next, err := sjson.SetBytes(out, "system", normalized); err == nil {
					out = next
					changed = true
					hits = append(hits, sysHits...)
				}
			}
		case sys.IsArray():
			idx := 0
			sys.ForEach(func(_, item gjson.Result) bool {
				if item.Get("type").String() == "text" {
					t := item.Get("text")
					if t.Exists() && t.Type == gjson.String {
						normalized, textHits := NormalizeText(t.String())
						if normalized != t.String() {
							path := fmt.Sprintf("system.%d.text", idx)
							if next, err := sjson.SetBytes(out, path, normalized); err == nil {
								out = next
								changed = true
								hits = append(hits, textHits...)
							}
						}
					}
				}
				idx++
				return true
			})
		}
	}
	messages := gjson.GetBytes(out, "messages")
	if messages.IsArray() {
		msgIdx := -1
		messages.ForEach(func(_, msg gjson.Result) bool {
			msgIdx++
			content := msg.Get("content")
			if !content.Exists() {
				return true
			}
			switch {
			case content.Type == gjson.String:
				normalized, contentHits := normalizeSystemReminderScopedText(content.String())
				if normalized != content.String() {
					path := fmt.Sprintf("messages.%d.content", msgIdx)
					if next, err := sjson.SetBytes(out, path, normalized); err == nil {
						out = next
						changed = true
						hits = append(hits, contentHits...)
					}
				}
			case content.IsArray():
				contentIdx := -1
				content.ForEach(func(_, block gjson.Result) bool {
					contentIdx++
					if block.Get("type").String() != "text" {
						return true
					}
					t := block.Get("text")
					if !t.Exists() || t.Type != gjson.String {
						return true
					}
					normalized, textHits := normalizeSystemReminderScopedText(t.String())
					if normalized != t.String() {
						path := fmt.Sprintf("messages.%d.content.%d.text", msgIdx, contentIdx)
						if next, err := sjson.SetBytes(out, path, normalized); err == nil {
							out = next
							changed = true
							hits = append(hits, textHits...)
						}
					}
					return true
				})
			}
			return true
		})
	}
	if !changed {
		return body, nil, false
	}
	return out, hits, true
}

func refBillingHeader(body []byte, version string, sanitize3p bool) []byte {
	if len(body) == 0 || (version == "" && !sanitize3p) {
		return body
	}
	systemResult := gjson.GetBytes(body, "system")
	if !systemResult.Exists() || !systemResult.IsArray() {
		return body
	}
	replacement := ""
	if version != "" {
		replacement = "cc_version=" + version
	}
	fingerprintedReplacement := ""
	idx := 0
	systemResult.ForEach(func(_, item gjson.Result) bool {
		text := item.Get("text")
		if !text.Exists() || text.Type != gjson.String {
			idx++
			return true
		}
		rawText := text.String()
		if strings.HasPrefix(rawText, "x-anthropic-billing-header") {
			newText := rawText
			if version != "" {
				if fingerprintedReplacement == "" {
					fingerprintedReplacement = replacement + "." + ComputeClaudeCodeFingerprint(body, version)
				}
				newText = CcVersionWithFingerprintInBillingRe.ReplaceAllString(newText, fingerprintedReplacement)
				newText = CcVersionInBillingRe.ReplaceAllString(newText, replacement)
			}
			if sanitize3p {
				newText = ccThirdPartyEntrypointInBillingRe.ReplaceAllString(newText, "cc_entrypoint=cli$1")
			}
			if newText != rawText {
				if updated, err := sjson.SetBytes(body, fmt.Sprintf("system.%d.text", idx), newText); err == nil {
					body = updated
				}
			}
		}
		idx++
		return true
	})
	return body
}

func anthropicEdgeBodies() [][]byte {
	cc := func(ttl string) string {
		if ttl == "" {
			return `{"type":"ephemeral"}`
		}
		return `{"type":"ephemeral","ttl":"` + ttl + `"}`
	}
	mkBody := func(n int, ttlSeq string, withThinking bool) string {
		var sys, msg strings.Builder
		_, _ = sys.WriteString(`[`)
		for i := range 3 {
			if i > 0 {
				_ = sys.WriteByte(',')
			}
			_, _ = fmt.Fprintf(&sys, `{"type":"text","text":"s%d","cache_control":%s}`, i, cc(pickTTL(ttlSeq, i)))
		}
		_ = sys.WriteByte(']')
		_, _ = msg.WriteString(`[`)
		for i := range n {
			if i > 0 {
				_ = msg.WriteByte(',')
			}
			typ := "text"
			extra := ""
			if withThinking && i%5 == 0 {
				typ = "thinking"
				extra = `,"thinking":"t"`
			}
			_, _ = fmt.Fprintf(&msg, `{"type":"%s","text":"m%d","big":18446744073709551615%s,"cache_control":%s}`, typ, i, extra, cc(pickTTL(ttlSeq, i+3)))
		}
		_ = msg.WriteByte(']')
		return `{"model":"claude-sonnet-4-5","big":123456789012345678901234567890,"system":` + sys.String() +
			`,"tools":[{"name":"t0","cache_control":{"type":"ephemeral","ttl":"1h"}}],"messages":` + msg.String() + `}`
	}
	return [][]byte{
		nil,
		{},
		[]byte(`{}`), []byte(`{"tools":[],"system":[],"messages":[]}`),
		[]byte(mkBody(2, "", false)),
		[]byte(mkBody(6, "", true)),
		[]byte(mkBody(5, "1h", true)),
		[]byte(mkBody(1, "5m,1h,5m", true)),
		[]byte(`{"system":[{"type":"thinking","text":"x","cache_control":{"type":"ephemeral"}}],"messages":[]}`),
		[]byte(`{"\u0063ache_control":{"type":"ephemeral"},"messages":[{"role":"user","content":[{"type":"text","text":"Today’s date is 2026/12/31.","cache_control":{"type":"ephemeral","ttl":"\u0031h"}}]}]}`),
		[]byte(`{"system":[{"type":"text","text":"Today’s date is 2026/12/31. <>& 中 😀","cache_control":{"type":"ephemeral","ttl":"1h","ttl":"5m"}}]}`),
		[]byte(`{"system":[{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.3.abc; cc_entrypoint=claude-desktop-3p;"},{"type":"text","text":"x-anthropic-billing-header: cc_version=2.0.1; cc_entrypoint=claude-code-3p "}]},"messages":[{"role":"user","content":"hi"}]}`),
		[]byte(`{"cache_control":{"type":"ephemeral","ttl":"5m"},"messages":[{"role":"user","content":[{"type":"text","text":"a","cache_control":{"type":"ephemeral"}},{"type":"text","text":"b","cache_control":{"type":"ephemeral","ttl":"1h"}}]}]}`),
	}
}

func pickTTL(seq string, i int) string {
	if seq == "" {
		return ""
	}
	parts := strings.Split(seq, ",")
	return parts[i%len(parts)]
}

func randomAnthropicBody(seed uint64) []byte {
	next := func(n uint64) uint64 {
		seed = seed*6364136223846793005 + 1442695040888963407
		return (seed >> 32) % n
	}
	ttls := []string{"", `,"ttl":"5m"`, `,"ttl":"1h"`, `,"ttl":"\u0031h"`}
	types := []string{"text", "thinking", "image", "tool_use"}
	var b strings.Builder
	_, _ = b.WriteString(`{"system":[`)
	ns := next(6)
	for i := range int(ns) {
		if i > 0 {
			_ = b.WriteByte(',')
		}
		txt := `s`
		if next(4) == 0 {
			txt = `Today’s date is 2026/12/31.`
		}
		_, _ = fmt.Fprintf(&b, `{"type":"%s","text":"%s","cache_control":{"type":"ephemeral"%s}}`, types[next(4)], txt, ttls[next(4)])
	}
	_, _ = b.WriteString(`],"tools":[`)
	nt := next(5)
	for i := range int(nt) {
		if i > 0 {
			_ = b.WriteByte(',')
		}
		_, _ = fmt.Fprintf(&b, `{"name":"tool_%d","cache_control":{"type":"ephemeral"%s}}`, i, ttls[next(4)])
	}
	_, _ = b.WriteString(`],"messages":[`)
	nm := next(8)
	for i := range int(nm) {
		if i > 0 {
			_ = b.WriteByte(',')
		}
		_, _ = b.WriteString(`{"role":"user","content":[`)
		nb := next(5)
		for j := range int(nb) {
			if j > 0 {
				_ = b.WriteByte(',')
			}
			txt := `line`
			if next(5) == 0 {
				txt = `<system-reminder>Today’s date is 2026/12/31.</system-reminder>`
			}
			_, _ = fmt.Fprintf(&b, `{"type":"%s","text":"%s","big":9007199254740993,"cache_control":{"type":"ephemeral"%s}}`, types[next(4)], txt, ttls[next(4)])
		}
		_, _ = b.WriteString(`]}`)
	}
	_ = b.WriteByte(']')
	if next(3) == 0 {
		_, _ = b.WriteString(`,"cache_control":{"type":"ephemeral"`)
		if next(2) == 0 {
			_, _ = b.WriteString(`,"ttl":"1h"`)
		}
		_ = b.WriteByte('}')
	}
	if next(4) == 0 {
		_, _ = b.WriteString(`,"metadata":{"user_id":"18446744073709551615"}`)
	}
	_ = b.WriteByte('}')
	return []byte(b.String())
}

func TestAnthropicBodyRewritesDifferential(t *testing.T) {
	bodies := anthropicEdgeBodies()
	for i := range 2500 {
		bodies = append(bodies, randomAnthropicBody(uint64(i+1)))
	}
	for i, body := range bodies {
		got := EnforceCacheControlLimit(body)
		want := refEnforceCacheControlLimit(body)
		require.True(t, bytes.Equal(got, want), "enforce case %d\nwant %s\ngot  %s", i, want, got)

		gotSys, gotMod := NormalizeClaudeOAuthSystemBody(body)
		wantSys, wantMod := refNormalizeSystem(body)
		require.Equal(t, wantMod, gotMod, "system modified case %d", i)
		require.True(t, bytes.Equal(gotSys, wantSys), "system case %d\nwant %s\ngot  %s", i, wantSys, gotSys)

		for _, ttl := range []string{"1h", "5m", ""} {
			gotF := ForceEphemeralCacheControlTTL(body, ttl)
			wantF := refForceTTL(body, ttl)
			require.True(t, bytes.Equal(gotF, wantF), "force ttl %q case %d\nwant %s\ngot  %s", ttl, i, wantF, gotF)
		}
		gotS := StripEphemeralCacheControlTTL(body)
		wantS := refStripTTL(body)
		require.True(t, bytes.Equal(gotS, wantS), "strip case %d\nwant %s\ngot  %s", i, wantS, gotS)

		gotD, gotHits, gotChanged := NormalizeDateline(body)
		wantD, wantHits, wantChanged := refNormalizeDateline(body)
		require.Equal(t, wantChanged, gotChanged)
		require.Equal(t, wantHits, gotHits)
		require.True(t, bytes.Equal(gotD, wantD), "dateline case %d\nwant %s\ngot  %s", i, wantD, gotD)

		gotB := rewriteBillingHeaderBlocks(body, "2.1.99", true)
		wantB := refBillingHeader(body, "2.1.99", true)
		require.True(t, bytes.Equal(gotB, wantB), "billing case %d\nwant %s\ngot  %s", i, wantB, gotB)
	}
	big := []byte(`{"system":[{"type":"text","text":"Today's date is 2026-01-01.","cache_control":{"type":"ephemeral","ttl":"5m"}}],"messages":[{"role":"user","content":[{"type":"text","text":"x","cache_control":{"type":"ephemeral","ttl":"1h"}}]}],"u":18446744073709551615,"i":-9223372036854775808}`)
	require.Contains(t, string(EnforceCacheControlLimit(big)), "18446744073709551615")
	require.Contains(t, string(EnforceCacheControlLimit(big)), "-9223372036854775808")
}

func benchmarkAnthropicBody() []byte {
	var b strings.Builder
	b.Grow(36 * 1024)
	_, _ = b.WriteString(`{"model":"claude-sonnet-4-5","max_tokens":8192,"system":[` +
		`{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.5.abc; cc_entrypoint=cli;","cache_control":{"type":"ephemeral"}},` +
		`{"type":"text","text":"You are Claude Code. Today's date is 2026-12-30.","cache_control":{"type":"ephemeral"}}],"tools":[`)
	for i := range 12 {
		if i > 0 {
			_ = b.WriteByte(',')
		}
		_, _ = fmt.Fprintf(&b, `{"name":"tool_%d","description":"%s","input_schema":{"type":"object","maximum":9007199254740993}}`, i, strings.Repeat("desc ", 40))
	}
	_, _ = b.WriteString(`],"messages":[`)
	for i := range 40 {
		if i > 0 {
			_ = b.WriteByte(',')
		}
		_, _ = fmt.Fprintf(&b, `{"role":"user","content":[{"type":"text","text":"<system-reminder>Today’s date is 2026/12/30. %s</system-reminder>"}]}`, strings.Repeat("ctx ", 40))
	}
	_, _ = b.WriteString(`]}`)
	return []byte(b.String())
}

func refRequestNeedsBeta(body []byte) bool {
	tools := gjson.GetBytes(body, "tools")
	if tools.Exists() && tools.IsArray() && len(tools.Array()) > 0 {
		return true
	}
	thinkingType := gjson.GetBytes(body, "thinking.type").String()
	return strings.EqualFold(thinkingType, "enabled") || strings.EqualFold(thinkingType, "adaptive")
}

func refToolNamesList(body []byte) []string {
	tools := gjson.GetBytes(body, "tools")
	if !tools.IsArray() {
		return nil
	}
	var names []string
	for _, t := range tools.Array() {
		if ShouldMimicToolName(t.Get("type").String()) {
			names = append(names, t.Get("name").String())
		}
	}
	return names
}

func BenchmarkAnthropicRequestBodyRewrites(b *testing.B) {
	body := benchmarkAnthropicBody()
	b.Run("enforce/precheck", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(body)))
		for b.Loop() {
			out := EnforceCacheControlLimit(body)
			if len(out) == 0 {
				b.Fatal("empty")
			}
		}
	})
	b.Run("enforce/reference", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(body)))
		for b.Loop() {
			out := refEnforceCacheControlLimit(body)
			if len(out) == 0 {
				b.Fatal("empty")
			}
		}
	})
	b.Run("helpers/dateline", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(body)))
		for b.Loop() {
			_, _, _ = NormalizeDateline(body)
		}
	})
	b.Run("helpers/dateline_ref", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(body)))
		for b.Loop() {
			_, _, _ = refNormalizeDateline(body)
		}
	})
	b.Run("helpers/billing", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(body)))
		for b.Loop() {
			_ = rewriteBillingHeaderBlocks(body, "2.1.99", false)
		}
	})
	b.Run("helpers/billing_ref", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(body)))
		for b.Loop() {
			_ = refBillingHeader(body, "2.1.99", false)
		}
	})
	b.Run("helpers/force_ttl", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(body)))
		for b.Loop() {
			_ = ForceEphemeralCacheControlTTL(body, "5m")
		}
	})
	b.Run("helpers/force_ttl_ref", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(body)))
		for b.Loop() {
			_ = refForceTTL(body, "5m")
		}
	})
	b.Run("beta_and_names/new", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(body)))
		for b.Loop() {
			if RequestNeedsBetaFeatures(body) {
				_ = toolsNamesForBench(body)
			}
		}
	})
	b.Run("beta_and_names/ref", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(body)))
		for b.Loop() {
			if refRequestNeedsBeta(body) {
				_ = refToolNamesList(body)
			}
		}
	})
}

func toolsNamesForBench(body []byte) []string {
	tools := parseAnthropicBodyView(body).Get("tools")
	var names []string
	tools.ForEach(func(_, t gjson.Result) bool {
		if ShouldMimicToolName(t.Get("type").String()) {
			names = append(names, t.Get("name").String())
		}
		return true
	})
	return names
}
