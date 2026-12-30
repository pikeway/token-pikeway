package generatecontent

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// tool_pairing_scenario_test.go covers functionCall and functionResponse correlation when
// clients omit identifiers or spread one round of parallel calls over several
// contents entries.

// TestDecodeRequestPairsToolWaves checks the call each functionResponse answers.
// Responses are listed in wire order as the ordinal of the call they must carry
// the identifier of, or -1 when they answer none of the calls.
func TestDecodeRequestPairsToolWaves(t *testing.T) {
	const (
		callA   = `{"functionCall":{"name":"lookup","args":{"q":"a"}}}`
		callB   = `{"functionCall":{"name":"lookup","args":{"q":"b"}}}`
		other   = `{"functionCall":{"name":"fetch","args":{}}}`
		callID1 = `{"functionCall":{"id":"id-1","name":"lookup","args":{"q":"a"}}}`

		result   = `{"functionResponse":{"name":"lookup","response":{"ok":true}}}`
		fetched  = `{"functionResponse":{"name":"fetch","response":{"ok":true}}}`
		resultX  = `{"functionResponse":{"id":"id-x","name":"lookup","response":{"ok":true}}}`
		resultY  = `{"functionResponse":{"id":"id-y","name":"lookup","response":{"ok":true}}}`
		resultID = `{"functionResponse":{"id":"id-1","name":"lookup","response":{"ok":true}}}`
		text     = `{"text":"hello"}`
	)
	model := func(parts string) string { return `{"role":"model","parts":[` + parts + `]}` }
	user := func(parts string) string { return `{"role":"user","parts":[` + parts + `]}` }

	for _, tt := range []struct {
		name     string
		contents string
		answers  []int
		callIDs  map[int]string // calls whose identifier the wire determines
	}{
		{
			name:     "results split over user contents",
			contents: model(callA+","+callB) + "," + user(result) + "," + user(result),
			answers:  []int{0, 1},
		},
		{
			name:     "calls split over model contents",
			contents: model(callA) + "," + model(other) + "," + user(fetched+","+result),
			answers:  []int{1, 0},
		},
		{
			name:     "calls and results both split",
			contents: model(callA) + "," + model(callB) + "," + user(result) + "," + user(result),
			answers:  []int{0, 1},
		},
		{
			name:     "call adopts the identifier of its result",
			contents: model(callA) + "," + user(resultX),
			answers:  []int{0},
			callIDs:  map[int]string{0: "id-x"},
		},
		{
			name:     "parallel calls adopt identifiers in order",
			contents: model(callA+","+callB) + "," + user(resultX+","+resultY),
			answers:  []int{0, 1},
			callIDs:  map[int]string{0: "id-x", 1: "id-y"},
		},
		{
			name:     "a later explicit result keeps its call from earlier nameless ones",
			contents: model(callID1+","+callB) + "," + user(result) + "," + user(resultID),
			answers:  []int{1, 0},
			callIDs:  map[int]string{0: "id-1"},
		},
		{
			name:     "a declared call identifier is never replaced",
			contents: model(callID1) + "," + user(resultX),
			answers:  []int{-1},
			callIDs:  map[int]string{0: "id-1"},
		},
		{
			name:     "a repeated result does not take over a second call",
			contents: model(callID1+","+callB) + "," + user(resultID+","+resultID+","+result),
			answers:  []int{0, 0, 1},
		},
		{
			name:     "a repeated result is adopted once",
			contents: model(callA+","+callB) + "," + user(resultX+","+resultX+","+result),
			answers:  []int{0, 0, 1},
			callIDs:  map[int]string{0: "id-x"},
		},
		{
			name:     "a late result does not take over a call of the next wave",
			contents: model(callID1) + "," + user(text) + "," + model(callB) + "," + user(resultID+","+result),
			answers:  []int{0, 1},
		},
		{
			name:     "calls of an earlier wave stay out of the next one",
			contents: model(callA) + "," + user(text) + "," + model(callB) + "," + user(result),
			answers:  []int{1},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req, err := DecodeRequest([]byte(`{"contents":[` + tt.contents + `]}`))
			require.NoError(t, err)
			require.NoError(t, ir.Validate(req))

			calls, results := toolIDs(req)
			require.Len(t, results, len(tt.answers))
			seen := map[string]bool{}
			for _, id := range calls {
				require.NotEmpty(t, id)
				require.False(t, seen[id], "call identifier %q is used twice", id)
				seen[id] = true
			}
			for i, want := range tt.callIDs {
				require.Equal(t, want, calls[i])
			}
			for i, want := range tt.answers {
				if want < 0 {
					require.NotContains(t, calls, results[i])
					return // encoding drops a result that answers no call
				}
				require.Equal(t, calls[want], results[i], "result %d", i)
			}

			// The encoded request must keep every result attached to a call.
			encoded, _, err := EncodeRequest(req, ir.Dialect{})
			require.NoError(t, err)
			again, err := DecodeRequest(encoded)
			require.NoError(t, err)
			calls, results = toolIDs(again)
			for _, id := range results {
				require.Contains(t, calls, id)
			}
		})
	}
}

// toolIDs lists the identifiers of all calls and all results in wire order.
func toolIDs(req *ir.Request) (calls, results []string) {
	for _, message := range req.Messages {
		for _, part := range message.Parts {
			switch part.Kind {
			case ir.PartToolCall:
				calls = append(calls, part.Call.CallID)
			case ir.PartToolResult:
				results = append(results, part.Result.CallID)
			}
		}
	}
	return calls, results
}
