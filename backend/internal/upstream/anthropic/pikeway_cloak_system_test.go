package anthropic

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
)

func TestRelocateOAuthCallerSystemModernPlacement(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		messages   string
		wantCount  int
		wantSysIdx int
		wantRoles  []string
	}{
		{
			name:       "single terminal user",
			messages:   `[{"role":"user","content":"request"}]`,
			wantCount:  2,
			wantSysIdx: 1,
			wantRoles:  []string{"user", "system"},
		},
		{
			name:       "leading user run after first user run",
			messages:   `[{"role":"user","content":"prompt"},{"role":"user","content":"context"},{"role":"assistant","content":"answer"},{"role":"user","content":"follow-up"}]`,
			wantCount:  5,
			wantSysIdx: 2,
			wantRoles:  []string{"user", "user", "system", "assistant", "user"},
		},
		{
			name:       "trailing user run goes to end",
			messages:   `[{"role":"user","content":"first"},{"role":"user","content":"second"}]`,
			wantCount:  3,
			wantSysIdx: 2,
			wantRoles:  []string{"user", "user", "system"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(`{"model":"claude-opus-5","system":"caller guidance","messages":` + tc.messages + `}`)
			out, err := RelocateOAuthCallerSystem(body)
			if err != nil {
				t.Fatalf("err = %v", err)
			}
			if gjson.GetBytes(out, "system").Exists() {
				t.Fatalf("top-level system must be removed: %s", out)
			}
			msgs := gjson.GetBytes(out, "messages").Array()
			if len(msgs) != tc.wantCount {
				t.Fatalf("message count = %d, want %d: %s", len(msgs), tc.wantCount, out)
			}
			for i, wantRole := range tc.wantRoles {
				if msgs[i].Get("role").String() != wantRole {
					t.Fatalf("messages[%d].role = %s, want %s", i, msgs[i].Get("role").String(), wantRole)
				}
			}
			sm := msgs[tc.wantSysIdx]
			if sm.Get("content.0.text").String() != "caller guidance" {
				t.Fatalf("relocated text = %q", sm.Get("content.0.text").String())
			}
			if got := sm.Get("content.0.cache_control.type").String(); got != "ephemeral" {
				t.Fatalf("default relocated cache_control.type = %q, want ephemeral", got)
			}
			// Original messages raw bytes unchanged.
			origMsgRaw := gjson.GetBytes(body, "messages.0").Raw
			if !strings.Contains(string(out), origMsgRaw) {
				t.Fatalf("original message raw bytes changed: %s", out)
			}
			// Idempotent when applied again (system already absent).
			again, err := RelocateOAuthCallerSystem(out)
			if err != nil || !bytes.Equal(again, out) {
				t.Fatalf("relocation not idempotent: err=%v", err)
			}
		})
	}
}

func TestRelocateOAuthCallerSystemMultiBlockAndCacheControl(t *testing.T) {
	t.Parallel()

	systemRaw := `[
		{"type":"text","text":"first guidance","cache_control":{"type":"ephemeral","ttl":"1h","scope":"global"}},
		{"type":"text","text":"second guidance"},
		{"type":"text","text":"   "},
		{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.280; cch=00000;"},
		{"type":"text","text":"You are Claude Code, Anthropic's official CLI for Claude."}
	]`
	body := []byte(`{"model":"claude-opus-5","system":` + systemRaw + `,"messages":[{"role":"user","content":"hi"},{"role":"assistant","content":[{"type":"text","text":"hello <raw>"}]},{"role":"user","content":"next"}],"metadata":{"user_id":"u123"}}`)

	// Non-explicit mode: two relocated role=system messages after leading user run (index 1), ephemeral cc.
	out, err := RelocateOAuthCallerSystem(body)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	msgs := gjson.GetBytes(out, "messages").Array()
	if len(msgs) != 5 {
		t.Fatalf("messages len = %d, want 5: %s", len(msgs), out)
	}
	if msgs[1].Get("content.0.text").String() != "first guidance" || msgs[2].Get("content.0.text").String() != "second guidance" {
		t.Fatalf("blocks merged or reordered: %s", out)
	}
	if msgs[1].Get("content.0.cache_control.ttl").Exists() {
		t.Fatalf("non-explicit mode should not copy caller ttl")
	}
	if !strings.Contains(string(out), `"content":[{"type":"text","text":"hello <raw>"}]}`) {
		t.Fatalf("assistant message bytes altered: %s", out)
	}
	if !strings.Contains(string(out), `"metadata":{"user_id":"u123"}`) {
		t.Fatalf("metadata bytes altered: %s", out)
	}

	// Explicit prompt cache mode preserves original ephemeral cache_control raw bytes including ttl/scope.
	withExplicit, _ := json.Marshal(map[string]any{"mode": "explicit"})
	b2 := []byte(`{"model":"claude-opus-5","prompt_cache_options":` + string(withExplicit) + `,"system":` + systemRaw + `,"messages":[{"role":"user","content":"hi"}]}`)
	out2, err := RelocateOAuthCallerSystem(b2)
	if err != nil {
		t.Fatalf("explicit err = %v", err)
	}
	cc0 := gjson.GetBytes(out2, "messages.1.content.0.cache_control")
	if cc0.Get("ttl").String() != "1h" || cc0.Get("scope").String() != "global" {
		t.Fatalf("explicit mode lost caller cache_control fields: %s", cc0.Raw)
	}
	if gjson.GetBytes(out2, "messages.2.content.0.cache_control").Exists() {
		t.Fatalf("explicit mode must omit cache_control when caller had none")
	}
}

func TestRelocateOAuthCallerSystemLegacyModels(t *testing.T) {
	t.Parallel()

	for _, model := range []string{"claude-opus-4-6", "anthropic/Claude-3-5-Haiku-20241022", "claude-haiku-4-5-20251001"} {
		t.Run(model, func(t *testing.T) {
			body := []byte(`{"model":"` + model + `","system":[{"type":"text","text":"first guidance"},{"type":"text","text":"second guidance\n"}],"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"res"},{"type":"text","text":"hi"}]},{"role":"assistant","content":"ok"}]}`)
			out, err := RelocateOAuthCallerSystem(body)
			if err != nil {
				t.Fatalf("err = %v", err)
			}
			if gjson.GetBytes(out, "system").Exists() {
				t.Fatalf("legacy top-level system not removed: %s", out)
			}
			// Messages length unchanged (no role=system insertion on legacy models).
			if got := gjson.GetBytes(out, "messages.#").Int(); got != 2 {
				t.Fatalf("message count = %d, want 2: %s", got, out)
			}
			content := gjson.GetBytes(out, "messages.0.content").Array()
			if len(content) != 4 {
				t.Fatalf("content blocks = %d, want 4: %s", len(content), out)
			}
			if content[0].Get("type").String() != "tool_result" {
				t.Fatalf("tool_result must stay first: %s", content[0].Raw)
			}
			want0 := "<system-reminder>\nfirst guidance\n</system-reminder>"
			if content[1].Get("text").String() != want0 {
				t.Fatalf("reminder 0 = %q, want %q", content[1].Get("text").String(), want0)
			}
			// Text already ending in newline does not gain an extra newline before closing tag.
			want1 := "<system-reminder>\nsecond guidance\n</system-reminder>"
			if content[2].Get("text").String() != want1 {
				t.Fatalf("reminder 1 = %q, want %q", content[2].Get("text").String(), want1)
			}
			if content[3].Get("text").String() != "hi" {
				t.Fatalf("user text displaced: %q", content[3].Get("text").String())
			}

			// String content + existing identical reminder dedup on array content.
			dedupBody := []byte(`{"model":"` + model + `","system":"first guidance","messages":[{"role":"user","content":[{"type":"text","text":` + string(pikewayClaudeCloakJSONString("<system-reminder>\nfirst guidance\n</system-reminder>")) + `}]}]}`)
			dedupOut, err := RelocateOAuthCallerSystem(dedupBody)
			if err != nil {
				t.Fatalf("dedup err = %v", err)
			}
			if got := strings.Count(string(dedupOut), "<system-reminder>"); got != 1 {
				t.Fatalf("identical reminder not deduplicated: %s", dedupOut)
			}
		})
	}
}

func TestRelocateOAuthCallerSystemBoundariesAdvisorAndCountingParity(t *testing.T) {
	t.Parallel()

	t.Run("empty system variants delete system and leave messages untouched", func(t *testing.T) {
		for _, sys := range []string{`""`, `[]`, `"   "`, `null`} {
			body := []byte(`{"model":"claude-opus-5","system":` + sys + `,"messages":[{"role":"user","content":"hi"}]}`)
			out, err := RelocateOAuthCallerSystem(body)
			if err != nil {
				t.Fatalf("err = %v", err)
			}
			if gjson.GetBytes(out, "system").Exists() {
				t.Fatalf("system still exists for %s: %s", sys, out)
			}
			if got := gjson.GetBytes(out, "messages.0.content").String(); got != "hi" {
				t.Fatalf("messages changed: %s", out)
			}
		}
		// Absent system is byte-identical.
		absent := []byte(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`)
		out, err := RelocateOAuthCallerSystem(absent)
		if err != nil || !bytes.Equal(out, absent) {
			t.Fatalf("absent system changed body: %s err=%v", out, err)
		}
		// Only filtered blocks (billing header) removed without inserting reminders.
		filtered := []byte(`{"model":"claude-opus-5","system":[{"type":"text","text":"x-anthropic-billing-header: cc_version=1.0;"}],"messages":[{"role":"user","content":"hi"}]}`)
		outF, err := RelocateOAuthCallerSystem(filtered)
		if err != nil || gjson.GetBytes(outF, "system").Exists() || gjson.GetBytes(outF, "messages.#").Int() != 1 {
			t.Fatalf("filtered-only system handling wrong: %s err=%v", outF, err)
		}
	})

	t.Run("advisor history keeps caller blocks in top-level system without message splice", func(t *testing.T) {
		body := []byte(`{
			"model":"claude-opus-5",
			"system":[{"type":"text","text":"first guidance"},{"type":"text","text":"second guidance"}],
			"messages":[
				{"role":"user","content":"hello"},
				{"role":"assistant","content":[{"type":"server_tool_use","id":"srvtoolu_adv1","name":"advisor","input":{}}]},
				{"role":"user","content":[{"type":"tool_result","tool_use_id":"srvtoolu_adv1","content":[{"type":"advisor_redacted_result","encrypted_content":"cipher"}]}]},
				{"role":"assistant","content":"advice"}
			]
		}`)
		out, err := RelocateOAuthCallerSystem(body)
		if err != nil {
			t.Fatalf("err = %v", err)
		}
		sysArr := gjson.GetBytes(out, "system").Array()
		if len(sysArr) != 2 || sysArr[0].Get("text").String() != "first guidance" || sysArr[1].Get("text").String() != "second guidance" {
			t.Fatalf("advisor top-level system = %s", out)
		}
		roles := []string{}
		for _, r := range gjson.GetBytes(out, "messages").Array() {
			roles = append(roles, r.Get("role").String())
		}
		if strings.Join(roles, ",") != "user,assistant,user,assistant" {
			t.Fatalf("messages roles changed: %s", out)
		}
	})

	t.Run("client tool named advisor does not block relocation", func(t *testing.T) {
		body := []byte(`{"model":"claude-opus-5","system":"guide","messages":[{"role":"user","content":"hi"},{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"advisor","input":{}}]}]}`)
		out, err := RelocateOAuthCallerSystem(body)
		if err != nil || gjson.GetBytes(out, "messages.#").Int() != 3 {
			t.Fatalf("client tool advisor should not block relocation: %s err=%v", out, err)
		}
	})

	t.Run("non-text system block returns error and original bytes", func(t *testing.T) {
		body := []byte(`{"model":"claude-opus-5","system":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AA=="}}],"messages":[{"role":"user","content":"hi"}]}`)
		out, err := RelocateOAuthCallerSystem(body)
		if err == nil || !bytes.Equal(out, body) {
			t.Fatalf("non-text system block must error and return original body, err=%v out=%s", err, out)
		}
	})

	t.Run("no first user message removes system without splicing messages", func(t *testing.T) {
		body := []byte(`{"model":"claude-opus-5","system":"guide","messages":[{"role":"assistant","content":"hello"}]}`)
		out, err := RelocateOAuthCallerSystem(body)
		if err != nil || gjson.GetBytes(out, "system").Exists() || gjson.GetBytes(out, "messages.#").Int() != 1 {
			t.Fatalf("no-user boundary mismatch: %s err=%v", out, err)
		}
	})

	t.Run("Messages and counting share identical relocated messages", func(t *testing.T) {
		orig := []byte(`{"model":"claude-opus-5","system":[{"type":"text","text":"custom rule A"},{"type":"text","text":"custom rule B"}],"messages":[{"role":"user","content":"hi"},{"role":"assistant","content":"ok"},{"role":"user","content":"next"}]}`)
		relocated, err := RelocateOAuthCallerSystem(orig)
		if err != nil {
			t.Fatalf("relocate err = %v", err)
		}
		countingBody := relocated
		// Messages path installs Claude Code top-level blocks after relocation; message list stays identical.
		messagesBody, ok := SetJSONRawBytes(relocated, "system", []byte(`[{"type":"text","text":"cc identity"}]`))
		if !ok {
			t.Fatal("failed to set top-level Messages system blocks")
		}
		cm := gjson.GetBytes(countingBody, "messages").Raw
		mm := gjson.GetBytes(messagesBody, "messages").Raw
		if cm != mm || cm == "" {
			t.Fatalf("Messages vs count_tokens messages differ:\n count=%s\n msgs=%s", cm, mm)
		}
	})
}
