package session

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// history_delivery_test.go covers history_delivery.go.

// TestDeliveredIdentifiers lists the identifiers each event hands out.
func TestDeliveredIdentifiers(t *testing.T) {
	const output = `"output":[{"type":"message","id":"msg_1"},{"type":"function_call","id":"fc_1","call_id":"call_1"}]`
	for _, tc := range []struct {
		name    string
		extract func([]byte) []string
		event   string
		want    []string
	}{
		{"finished item", DeliveredItemIDs, `{"type":"response.output_item.done","item":{"id":"fc_1","call_id":"call_1"}}`, []string{"fc_1", "call_1"}},
		{"completed response", DeliveredItemIDs, `{"type":"response.completed","response":{` + output + `}}`, []string{"msg_1", "fc_1", "call_1"}},
		{"plain response", DeliveredItemIDs, `{"object":"response",` + output + `}`, []string{"msg_1", "fc_1", "call_1"}},
		{"compaction", DeliveredItemIDs, `{"object":"response.compaction",` + output + `}`, nil},
		{"text about output", DeliveredItemIDs, `{"type":"response.output_text.delta","item_id":"msg_1","delta":"\"output\""}`, nil},
		{"message start", DeliveredMessageID, `{"type":"message_start","message":{"id":"msg_1"}}`, []string{"msg_1"}},
		{"plain message", DeliveredMessageID, `{"type":"message","id":"msg_1"}`, []string{"msg_1"}},
		{"message delta", DeliveredMessageID, `{"type":"message_delta","id":"msg_1"}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, tc.extract([]byte(tc.event)))
		})
	}
}

// TestHistoryScannerAcrossWrites feeds each answer whole and byte by byte. The
// identifiers are the same however the answer is split.
func TestHistoryScannerAcrossWrites(t *testing.T) {
	const event = `{"type":"response.output_item.done","item":{"id":"msg_1"}}`
	for name, answer := range map[string]string{
		"stream":            "event: response.output_item.done\ndata: " + event + "\n\ndata: [DONE]\n\n",
		"stream after ping": ": ping\n\r\ndata:" + event + "\r\n\r\n",
		"plain":             "\n" + `{"object":"response","output":[{"id":"msg_1"}]}` + "\n",
	} {
		for _, size := range []int{1, 7, len(answer)} {
			var got []string
			scanner := NewHistoryScanner(DeliveredItemIDs, func(ids []string) { got = append(got, ids...) })
			for rest := answer; rest != ""; {
				n := min(size, len(rest))
				scanner.Write([]byte(rest[:n]))
				rest = rest[n:]
			}
			require.Equal(t, []string{"msg_1"}, got, "%s in parts of %d", name, size)
		}
	}
}

// TestHistoryScannerSkipsOversizedEvents drops one event beyond the buffer limit
// and still reads the next one.
func TestHistoryScannerSkipsOversizedEvents(t *testing.T) {
	var got []string
	scanner := NewHistoryScanner(DeliveredItemIDs, func(ids []string) { got = append(got, ids...) })
	scanner.Write([]byte(`data: {"type":"response.output_item.done","item":{"id":"ig_1","result":"`))
	chunk := []byte(strings.Repeat("A", 1<<20))
	for range maxObservedEventBytes>>20 + 1 {
		scanner.Write(chunk)
	}
	require.Empty(t, scanner.pending)
	scanner.Write([]byte("\"}}\n\ndata: {\"type\":\"response.output_item.done\",\"item\":{\"id\":\"msg_1\"}}\n\n"))
	require.Equal(t, []string{"msg_1"}, got)
}
