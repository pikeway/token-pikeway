package traffichook

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// event_frame_test.go checks event framing independently of network writes.

// TestNextFrameSplitsCompleteFrames keeps incomplete input for the next write.
func TestNextFrameSplitsCompleteFrames(t *testing.T) {
	frame, rest := NextFrame([]byte("event: a\r\ndata: {}\r\n\r\ndata: {\"b\""))
	require.Equal(t, "event: a\r\ndata: {}\r\n\r\n", string(frame))
	require.Equal(t, "data: {\"b\"", string(rest))
	frame, rest = NextFrame(rest)
	require.Nil(t, frame)
	require.Equal(t, "data: {\"b\"", string(rest))
	frame, rest = NextFrame([]byte("\n"))
	require.Equal(t, "\n", string(frame))
	require.Empty(t, rest)
}

// TestReadFrameSelectsReadableEvents exposes model events only.
func TestReadFrameSelectsReadableEvents(t *testing.T) {
	name, body, ok := ReadFrame([]byte("event: response.created\nid: 3\ndata: {\"type\":\ndata: \"response.created\"}\n\n"))
	require.True(t, ok)
	require.Equal(t, "response.created", name)
	require.Equal(t, "{\"type\":\n\"response.created\"}", string(body))
	for _, frame := range []string{
		": keepalive\n\n",
		"data: [DONE]\n\n",
		"event: ping\ndata: {\"type\":\"ping\"}\n\n",
		"data: {\"type\":\"keepalive\"}\n\n",
		"event: error\ndata: {\"error\":{\"message\":\"no\"}}\n\n",
		"data: {broken\n\n",
		"event: only-name\n\n",
	} {
		_, _, ok := ReadFrame([]byte(frame))
		require.False(t, ok, frame)
	}
}

// TestWriteFrameReplacesPayload keeps the other fields and writes one data line.
func TestWriteFrameReplacesPayload(t *testing.T) {
	frame, err := WriteFrame([]byte("event: a\nid: 3\ndata: {\"x\":\ndata: 1}\n\n"), []byte("{\n \"x\": 2\n}"))
	require.NoError(t, err)
	require.Equal(t, "event: a\nid: 3\ndata: {\"x\":2}\n\n", string(frame))
	_, err = WriteFrame([]byte("data: {}\n\n"), []byte("{"))
	require.Error(t, err)
}
