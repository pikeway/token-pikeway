package session

import (
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/require"
)

// TestCompactionSeedLinksResponseToNextRequest requires that the item in a
// compaction answer, buffered or streamed, yields the seed of the request that
// sends it back.
func TestCompactionSeedLinksResponseToNextRequest(t *testing.T) {
	next := OpenAICompactionSeed([]byte(`{"model":"m","input":[
		{"type":"compaction","encrypted_content":"old"},
		{"type":"compaction","encrypted_content":"new"},
		{"role":"user","content":"go on"}]}`))
	require.NotEmpty(t, next)

	for name, body := range map[string]string{
		"compact endpoint": `{"id":"resp_1","object":"response.compaction","output":[{"type":"message","role":"user"},{"id":"cmp_1","type":"compaction","encrypted_content":"new"}]}`,
		"item event":       "event: response.output_item.done\ndata: {\"type\":\"response.output_item.done\",\"item\":{\"type\":\"compaction\",\"encrypted_content\":\"new\"}}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"output\":[]}}\n\n",
		"terminal event":   "data: {\"type\":\"response.completed\",\"response\":{\"output\":[{\"type\":\"compaction_summary\",\"encrypted_content\":\"new\"}]}}\r\n\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			var seen []string
			reader := ObserveCompactionResponse(io.NopCloser(iotest.OneByteReader(strings.NewReader(body))), func(seed string) { seen = append(seen, seed) })
			got, err := io.ReadAll(reader)
			require.NoError(t, err)
			require.Equal(t, body, string(got))
			require.Empty(t, seen, "the seed is reported when the body is closed")
			require.NoError(t, reader.Close())
			require.NoError(t, reader.Close())
			require.Equal(t, []string{next}, seen)
		})
	}
}

// TestCompactionSeedNeedsCiphertext requires no identity from requests without
// a usable compaction item.
func TestCompactionSeedNeedsCiphertext(t *testing.T) {
	for _, body := range []string{
		``,
		`{"input":"compaction"}`,
		`{"input":[{"type":"compaction"}]}`,
		`{"input":[{"type":"compaction_trigger"}]}`,
		`{"input":[{"role":"user","content":"explain compaction"}]}`,
	} {
		require.Empty(t, OpenAICompactionSeed([]byte(body)), body)
	}
}

// TestObserveCompactionResponseIgnoresOversizedBody requires that the limit
// drops the observation, not the bytes.
func TestObserveCompactionResponseIgnoresOversizedBody(t *testing.T) {
	body := `{"output":[{"type":"compaction","encrypted_content":"` + strings.Repeat("a", maxObservedCompactionBytes) + `"}]}`
	reader := ObserveCompactionResponse(io.NopCloser(strings.NewReader(body)), func(string) { t.Error("oversized response observed") })
	n, err := io.Copy(io.Discard, reader)
	require.NoError(t, err)
	require.EqualValues(t, len(body), n)
	require.NoError(t, reader.Close())
}
