package messages

import (
	"bytes"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/requestdebug"
)

// mimic_lazy_scenario_test.go verifies deferred mimic diagnostic lines run only for
// Claude Code scope errors and benchmark deferred versus eager construction.

type mimicPresentBoundary struct {
	HTTPBoundary
}

func (mimicPresentBoundary) Present() bool { return true }

func TestScopeDiagnosticLazyMimicLine(t *testing.T) {
	calls := 0
	state := &AttemptState{}
	state.mimicDebugLazy = func() string {
		calls++
		return "compact diagnostic line"
	}
	e := &errorExchange{output: mimicPresentBoundary{}, state: state}

	e.ScopeDiagnostic("invalid model", 400, "req-1")
	require.Equal(t, 0, calls, "non-scope errors must not build the line")

	const scopeMsg = "OAuth token only authorized for use with Claude Code and cannot be used for other API requests"
	e.ScopeDiagnostic(scopeMsg, 403, "req-2")
	e.ScopeDiagnostic(scopeMsg, 403, "req-3")
	require.Equal(t, 1, calls, "lazy line is built once and cached")
	require.Equal(t, "compact diagnostic line", state.MimicDebug)
}

func BenchmarkMimicDiagnosticConstruction(b *testing.B) {
	body := []byte(`{"system":[{"type":"text","text":"` + string(bytes.Repeat([]byte("prompt "), 4000)) + `"}],"metadata":{"user_id":"user_123"}}`)
	req, err := http.NewRequest(http.MethodPost, "https://api.anthropic.com/v1/messages", nil)
	require.NoError(b, err)
	req.Header.Set("User-Agent", "claude-cli/2.1.5 (external, cli)")
	req.Header.Set("anthropic-beta", "claude-code-20250219")

	b.Run("lazy_not_needed", func(b *testing.B) {
		b.ReportAllocs()
		state := &AttemptState{}
		for b.Loop() {
			state.mimicDebugLazy = func() string {
				return requestdebug.CaptureLine(req, body, nil, "oauth", true)
			}
		}
	})
	b.Run("eager_reference", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			line := requestdebug.CaptureLine(req, body, nil, "oauth", true)
			if line == "" {
				b.Fatal("empty")
			}
		}
	})
}
