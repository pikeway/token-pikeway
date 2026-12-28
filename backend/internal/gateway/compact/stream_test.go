package compact

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// TestStreamPayloadInjectsIDOnlyWhenRequired supplies a compact response with
// and without an existing ID. The generator stays unused for a supplied ID and
// is called once to populate a missing one.
func TestStreamPayloadInjectsIDOnlyWhenRequired(t *testing.T) {
	calls := 0
	id := func() string { calls++; return "resp_generated" }
	_, ok := StreamPayload([]byte(`{"id":"resp_existing","output":[]}`), id)
	require.True(t, ok)
	require.Zero(t, calls)
	result, ok := StreamPayload([]byte(`{"output":[]}`), id)
	require.True(t, ok)
	require.Equal(t, 1, calls)
	require.Contains(t, string(result), `"id":"resp_generated"`)
}

// TestStreamPayloadNumbersEventsAndDatesResponse checks the members strict
// Responses clients require on every generated event.
func TestStreamPayloadNumbersEventsAndDatesResponse(t *testing.T) {
	result, ok := StreamPayload([]byte(`{"id":"r","output":[{"type":"compaction"},{"type":"message"}]}`), nil)
	require.True(t, ok)
	for i, part := range strings.Split(strings.TrimSpace(string(result)), "\n\n") {
		_, data, _ := strings.Cut(part, "\ndata: ")
		require.True(t, gjson.Get(data, "sequence_number").Exists())
		require.Equal(t, int64(i), gjson.Get(data, "sequence_number").Int())
		if i == 2 {
			require.Positive(t, gjson.Get(data, "response.created_at").Int())
		}
	}
	result, ok = StreamPayload([]byte(`{"id":"r","created_at":7,"output":[]}`), nil)
	require.True(t, ok)
	require.Contains(t, string(result), `"created_at":7`)
}
