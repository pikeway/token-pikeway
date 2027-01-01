package anthropic

import (
	"slices"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
)

func pikewayCloakTopKeys(t *testing.T, raw []byte) []string {
	t.Helper()
	if !gjson.ValidBytes(raw) {
		t.Fatalf("invalid JSON: %s", string(raw))
	}
	var keys []string
	gjson.ParseBytes(raw).ForEach(func(k, _ gjson.Result) bool {
		keys = append(keys, k.String())
		return true
	})
	return keys
}

func TestOrderClaudeCloakTopLevelKeys(t *testing.T) {
	t.Parallel()

	t.Run("reorders full native key set into Claude Code order", func(t *testing.T) {
		raw := []byte(`{"stream":true,"diagnostics":{"previous_message_id":null},"output_config":{"effort":"low"},"context_management":{"edits":[]},"thinking":{"type":"adaptive"},"max_tokens":64,"metadata":{"user_id":"u"},"tools":[],"system":[{"type":"text","text":"s"}],"messages":[{"role":"user","content":"hi"}],"model":"claude-sonnet-5-5"}`)
		out := OrderClaudeCloakTopLevelKeys(raw)
		got := pikewayCloakTopKeys(t, out)
		want := []string{"model", "messages", "system", "tools", "metadata", "max_tokens", "thinking", "context_management", "output_config", "diagnostics", "stream"}
		if !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("unknown fields keep relative order between output_config and diagnostics", func(t *testing.T) {
		raw := []byte(`{"z_custom":1,"stream":false,"model":"m","output_config":{"effort":"low"},"a_custom":2,"system":[],"messages":[],"tools":[],"max_tokens":1,"metadata":{},"thinking":{},"context_management":{}}`)
		out := OrderClaudeCloakTopLevelKeys(raw)
		want := []string{"model", "messages", "system", "tools", "metadata", "max_tokens", "thinking", "context_management", "output_config", "z_custom", "a_custom", "stream"}
		if got := pikewayCloakTopKeys(t, out); !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("stream and non-stream use identical field order rule", func(t *testing.T) {
		base := `"model":"m","system":"s","messages":[],"metadata":{},"max_tokens":10,"tools":[],"thinking":{"type":"disabled"}`
		outStream := OrderClaudeCloakTopLevelKeys([]byte(`{"stream":true,` + base + `}`))
		outNonStream := OrderClaudeCloakTopLevelKeys([]byte(`{"stream":false,` + base + `}`))
		wantKeys := []string{"model", "messages", "system", "tools", "metadata", "max_tokens", "thinking", "stream"}
		if got := pikewayCloakTopKeys(t, outStream); !slices.Equal(got, wantKeys) {
			t.Fatalf("unexpected stream key order: %v (%s)", got, outStream)
		}
		if got := pikewayCloakTopKeys(t, outNonStream); !slices.Equal(got, wantKeys) {
			t.Fatalf("unexpected non-stream key order: %v (%s)", got, outNonStream)
		}
	})

	t.Run("preserves large numbers HTML and escaped key raw bytes", func(t *testing.T) {
		big := "1234567890123456789012345678901234567890"
		raw := []byte(`{"stream":true,"model":"m","custom_num":` + big + `,"html":"<tag>&\"\\u003c\"","system":"<sys> & <b>"}`)
		out := OrderClaudeCloakTopLevelKeys(raw)
		if !slices.Contains(pikewayCloakTopKeys(t, out), "custom_num") {
			t.Fatalf("missing custom_num: %s", out)
		}
		s := string(out)
		wantSub := `"custom_num":` + big
		if !strings.Contains(s, wantSub) || !strings.Contains(s, `"<tag>&\"\\u003c\""`) || !strings.Contains(s, `"<sys> & <b>"`) {
			t.Fatalf("raw value bytes changed: %s", s)
		}
		esc := []byte(`{"model":"m","stream":true,"\"q":1,"a\u0062":2,"messages":[]}`)
		outEsc := OrderClaudeCloakTopLevelKeys(esc)
		wantKeys := []string{"model", "messages", `"q`, "ab", "stream"}
		if got := pikewayCloakTopKeys(t, outEsc); !slices.Equal(got, wantKeys) {
			t.Fatalf("got %v, want %v (json=%s)", got, wantKeys, outEsc)
		}
	})

	t.Run("escaped key raw spelling retained verbatim", func(t *testing.T) {
		raw := []byte(`{"stream":true,"model":"m","a\u0062":2}`)
		out := string(OrderClaudeCloakTopLevelKeys(raw))
		if !strings.Contains(out, `"a\u0062":2`) {
			t.Fatalf("raw key escape re-encoded: %s", out)
		}
	})

	t.Run("already ordered payload is byte-identical fast path", func(t *testing.T) {
		orig := `{"model":"m","messages":[],"system":[{"type":"text","text":"<tag> & ok"}],"tools":[],"metadata":{},"max_tokens":64,"diagnostics":{"previous_message_id":null},"stream":true}`
		in := []byte(orig)
		out := OrderClaudeCloakTopLevelKeys(in)
		if string(out) != orig {
			t.Fatalf("already ordered body changed:\n got: %s\nwant: %s", string(out), orig)
		}
	})

	t.Run("leaves duplicate empty-key malformed or non-object payloads untouched", func(t *testing.T) {
		for _, raw := range []string{
			`{"max_tokens":1,"metadata":{"user_id":"a"},"metadata":{"user_id":"b"},"model":"m"}`,
			`{"max_tokens":1,"":true,"model":"m"}`,
			`{"max_tokens":1,"model":"m"`,
			`[1,2,3]`,
			``,
			`{"max_tokens":1} {"model":"m"}`,
		} {
			in := []byte(raw)
			out := OrderClaudeCloakTopLevelKeys(in)
			if string(out) != raw {
				t.Fatalf("body changed for unsafe/non-object input:\n got: %s\nwant: %s", string(out), raw)
			}
		}
	})
}

func TestMoveClaudeCloakTopLevelKeyBefore(t *testing.T) {
	t.Parallel()

	t.Run("moves diagnostics immediately before stream preserving client order", func(t *testing.T) {
		raw := []byte(`{"model":"m","max_tokens":64,"output_config":{"effort":"low"},"stream":true,"diagnostics":{"previous_message_id":null}}`)
		out := MoveClaudeCloakTopLevelKeyBefore(raw, "diagnostics", "stream")
		want := []string{"model", "max_tokens", "output_config", "diagnostics", "stream"}
		if got := pikewayCloakTopKeys(t, out); !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("moves diagnostics before stream when stream is first key", func(t *testing.T) {
		raw := []byte(`{"stream":true,"model":"m","diagnostics":{"previous_message_id":null}}`)
		out := MoveClaudeCloakTopLevelKeyBefore(raw, "diagnostics", "stream")
		want := []string{"diagnostics", "stream", "model"}
		if got := pikewayCloakTopKeys(t, out); !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("preserves fields when leading-quote key follows stream", func(t *testing.T) {
		raw := []byte(`{"model":"m","stream":true,"\"q":1,"messages":[],"diagnostics":{"previous_message_id":null}}`)
		out := MoveClaudeCloakTopLevelKeyBefore(raw, "diagnostics", "stream")
		want := []string{"model", "diagnostics", "stream", `"q`, "messages"}
		if got := pikewayCloakTopKeys(t, out); !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v (json=%s)", got, want, out)
		}
	})

	t.Run("is byte-identical no-op when already before or absent", func(t *testing.T) {
		for _, raw := range []string{
			`{"model":"m","diagnostics":{"previous_message_id":"old"},"max_tokens":64,"stream":true}`,
			`{"model":"m","output_config":{"effort":"low"},"diagnostics":{"previous_message_id":null}}`,
			`{"model":"m","stream":true}`,
		} {
			if got := string(MoveClaudeCloakTopLevelKeyBefore([]byte(raw), "diagnostics", "stream")); got != raw {
				t.Fatalf("no-op input changed:\n got: %s\nwant: %s", got, raw)
			}
		}
	})

	t.Run("leaves duplicate-key malformed and empty-arg inputs untouched", func(t *testing.T) {
		dup := `{"model":"m","stream":true,"stream":false,"diagnostics":{"previous_message_id":null}}`
		if got := string(MoveClaudeCloakTopLevelKeyBefore([]byte(dup), "diagnostics", "stream")); got != dup {
			t.Fatalf("dup changed: %s", got)
		}
		malformed := `{"model":"m","stream":true,"diagnostics":{"previous_message_id":null}`
		if got := string(MoveClaudeCloakTopLevelKeyBefore([]byte(malformed), "diagnostics", "stream")); got != malformed {
			t.Fatalf("malformed changed: %s", got)
		}
		simple := `{"model":"m","stream":true,"diagnostics":{"previous_message_id":null}}`
		if got := string(MoveClaudeCloakTopLevelKeyBefore([]byte(simple), "diagnostics", "")); got != simple {
			t.Fatalf("empty beforeKey changed: %s", got)
		}
	})
}

func TestEnsureClaudeCloakSDKCLIEmptyTools(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		body     string
		wantKeys []string
	}{
		{
			name:     "system then messages without metadata",
			body:     `{"model":"claude-opus-5-5","system":[{"type":"text","text":"be concise"}],"messages":[{"role":"user","content":"hi"}],"max_tokens":64}`,
			wantKeys: []string{"model", "system", "tools", "messages", "max_tokens"},
		},
		{
			name:     "messages then system then metadata",
			body:     `{"model":"claude-opus-5-5","messages":[{"role":"user","content":"hi"}],"system":"be concise","metadata":{"user_id":"caller-id"},"max_tokens":64}`,
			wantKeys: []string{"model", "messages", "system", "tools", "metadata", "max_tokens"},
		},
		{
			name:     "metadata before system",
			body:     `{"model":"claude-opus-5-5","metadata":{"user_id":"caller-id"},"messages":[{"role":"user","content":"hi"}],"system":"be concise","max_tokens":64}`,
			wantKeys: []string{"model", "messages", "system", "tools", "metadata", "max_tokens"},
		},
		{
			name:     "system already last without metadata appends at end",
			body:     `{"model":"m","messages":[],"max_tokens":64,"system":"s"}`,
			wantKeys: []string{"model", "messages", "max_tokens", "system", "tools"},
		},
		{
			name:     "missing system appends tools at end",
			body:     `{"model":"m","messages":[],"max_tokens":64}`,
			wantKeys: []string{"model", "messages", "max_tokens", "tools"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := EnsureClaudeCloakSDKCLIEmptyTools([]byte(tc.body), "SDK-CLI")
			if got := pikewayCloakTopKeys(t, out); !slices.Equal(got, tc.wantKeys) {
				t.Fatalf("keys = %v, want %v (body=%s)", got, tc.wantKeys, out)
			}
			if tools := gjson.GetBytes(out, "tools"); !tools.IsArray() || tools.Raw != "[]" {
				t.Fatalf("tools = %q, want []", tools.Raw)
			}
		})
	}

	t.Run("explicit tools including empty array and null are preserved", func(t *testing.T) {
		for _, body := range []string{
			`{"model":"m","system":"s","tools":[{"name":"echo"}],"metadata":{}}`,
			`{"model":"m","system":"s","tools":[],"metadata":{}}`,
			`{"model":"m","system":"s","tools":null,"metadata":{}}`,
		} {
			in := []byte(body)
			if out := EnsureClaudeCloakSDKCLIEmptyTools(in, "sdk-cli"); string(out) != body {
				t.Fatalf("explicit tools body changed: got %s want %s", out, body)
			}
		}
	})

	t.Run("non sdk-cli entrypoint leaves body unchanged", func(t *testing.T) {
		body := `{"model":"m","system":"s","messages":[]}`
		for _, ep := range []string{"", "cli", "sdk-ts"} {
			if out := EnsureClaudeCloakSDKCLIEmptyTools([]byte(body), ep); string(out) != body {
				t.Fatalf("entrypoint %q changed body: %s", ep, out)
			}
		}
	})

	t.Run("byte fidelity of other values and duplicate metadata retention", func(t *testing.T) {
		body := []byte(`{"max_tokens":9999999999999999999999999,"system":"a<b>&c","metadata":{"user_id":"1"},"metadata":{"user_id":"2"}}`)
		out := EnsureClaudeCloakSDKCLIEmptyTools(body, "sdk-cli")
		if !gjson.ValidBytes(out) {
			t.Fatalf("output invalid JSON: %s", out)
		}
		s := string(out)
		if !strings.Contains(s, `"max_tokens":9999999999999999999999999`) || !strings.Contains(s, `"a<b>&c"`) {
			t.Fatalf("raw bytes altered: %s", s)
		}
		// Duplicate metadata must survive so upstream duplicate validation still applies.
		if strings.Count(s, `"metadata":`) != 2 {
			t.Fatalf("duplicate metadata collapsed: %s", s)
		}
		if gjson.GetBytes(out, "tools").Raw != "[]" {
			t.Fatalf("tools missing on duplicate metadata body: %s", s)
		}
	})
}
