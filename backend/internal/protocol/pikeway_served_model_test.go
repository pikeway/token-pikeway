package protocol

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPikewayServedModel(t *testing.T) {
	for _, name := range []string{"openai-model", "x-openai-model"} {
		require.Equal(t, "gpt-5.2", PikewayServedModel(func(asked string) string {
			if asked == name {
				return " gpt-5.2 "
			}
			return ""
		}))
	}
	require.Empty(t, PikewayServedModel(func(string) string { return "" }))
}

func TestPikewayOtherModel(t *testing.T) {
	for _, tc := range []struct {
		name, declared, served string
		want                   bool
	}{
		{"same", "gpt-5.5", "GPT-5.5", false},
		{"snapshot of the same model", "gpt-5.5", "gpt-5.5-2026-11-20", false},
		{"two snapshots", "gpt-5.5-2026-10-01", "gpt-5.5-2026-11-20", false},
		{"older model", "gpt-5.5", "gpt-5.2", true},
		{"smaller model", "gpt-5.5", "gpt-5.5-mini", true},
		{"nothing served", "gpt-5.5", "", false},
		{"nothing declared", "", "gpt-5.2", false},
	} {
		t.Run(tc.name, func(t *testing.T) { require.Equal(t, tc.want, PikewayOtherModel(tc.declared, tc.served)) })
	}
}

func TestResponseModelObserver_ServedModelInEventHeaders(t *testing.T) {
	const created = `{"type":"response.created","response":{"model":"gpt-5.5"}}`
	const done = `{"type":"response.completed","response":{"model":"gpt-5.5"}}`
	for _, tc := range []struct{ name, event, want string }{
		{"event headers", `{"type":"response.metadata","headers":{"OpenAI-Model":"gpt-5.2"}}`, "gpt-5.2"},
		{"response headers", `{"type":"response.in_progress","response":{"headers":{"x-openai-model":"gpt-5.2"}}}`, "gpt-5.2"},
		{"requested model", `{"type":"response.metadata","headers":{"openai-model":"gpt-5.5-2026-11-20"}}`, "gpt-5.5"},
		{"other headers", `{"type":"response.metadata","headers":{"x-request-id":"gpt-5.2"}}`, "gpt-5.5"},
		{"text quoting headers", `{"type":"response.output_text.delta","delta":"{\"headers\":{\"openai-model\":\"gpt-5.2\"}}"}`, "gpt-5.5"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var observer ResponseModelObserver
			observer.ObserveOpenAI([]byte(created), "response.created")
			observer.ObserveOpenAI([]byte(tc.event), "")
			observer.ObserveOpenAI([]byte(done), "response.completed")
			require.Equal(t, tc.want, observer.Model())
		})
	}
}
