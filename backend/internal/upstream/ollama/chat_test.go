package ollama

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNormalizeRequestRebuildsHistoryOnce(t *testing.T) {
	body := `{"model":"m", "messages":[{"role":"user","content":"a, ]"}, {"role":"assistant","reasoning_content":"r\\n1","n":1.50},{"role":"assistant","reasoning_content":"x","thinking":"kept"},{"role":"assistant","reasoning":null,"reasoning_content":"r2"}],"stream":true}`
	want := `{"model":"m", "messages":[{"role":"user","content":"a, ]"},{"role":"assistant","reasoning_content":"r\\n1","n":1.50,"reasoning":"r\\n1"},{"role":"assistant","reasoning_content":"x","thinking":"kept"},{"role":"assistant","reasoning":"r2","reasoning_content":"r2"}],"stream":true}`
	require.Equal(t, want, string(NormalizeOllamaCloudChatCompletionsRequest([]byte(body))))

	// Memory must stay linear in the body, not in body size times messages.
	turn := `{"role":"assistant","reasoning_content":"` + strings.Repeat("r", 1000) + `"}`
	long := []byte(`{"messages":[` + strings.Repeat(turn+",", 499) + turn + `]}`)
	result := testing.Benchmark(func(b *testing.B) {
		for b.Loop() {
			NormalizeOllamaCloudChatCompletionsRequest(long)
		}
	})
	require.Less(t, result.AllocedBytesPerOp(), int64(40*len(long)))
}
