package openai

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	wire "github.com/TokenFlux/TokenRouter/internal/protocol/openai"
	"github.com/TokenFlux/TokenRouter/internal/upstream"
)

// response_stream_test.go verifies CodexToolCorrector gating on
// ReadStreamingResponse (enabled only for CodexFailureTerminal on
// non-"response." events) and the OpenAI Responses RestoreClientTools error prefix.

const completedTextSSE = "data: {\"type\":\"response.output_text.delta\",\"delta\":\"hi\"}\n\n" +
	"event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"r\",\"status\":\"completed\",\"usage\":{\"input_tokens\":3,\"output_tokens\":4}}}\n\n"

type streamTestSink struct {
	buf bytes.Buffer
}

// hangingBody serves data and then blocks until Close, like an upstream that
// keeps a connection open. A panic value replaces the block.
type hangingBody struct {
	data   io.Reader
	closed chan struct{}
	panics bool
}

func (*streamTestSink) Begin(upstream.OutputHead) error { return nil }

func (s *streamTestSink) Emit(ev upstream.OutputEvent) error {
	_, _ = s.buf.Write(ev.Data)
	return nil
}

func newBaseStreamOptions(corrector *CodexToolCorrector, codex bool) StreamOptions {
	committed := false
	return StreamOptions{
		CodexFailureTerminal: codex,
		MaxLineSize:          1024 * 1024,
		Observe:              func([]byte, string) {},
		Logf:                 func(string, ...any) {},
		PrepareHeaders: func(_ http.Header, _ bool, _ http.Header) http.Header {
			return nil
		},
		WriteLocalStreamError: func([]byte) (int, error) { return 0, nil },
		IsCommitted:           func() bool { return committed },
		WriteRejection:        func(int, string, string) { committed = true },
		ClientOutputStarted:   func(started bool) bool { return started },
		ClearDisconnect:       func() {},
		RecordDisconnect:      func(error, string) {},
		TerminalSideEffects:   func(StreamFailure, http.Header, string) {},
		Failover:              func(string, []byte, string) error { return nil },
		FailoverWithModel:     func(string, StreamFailure, string, http.Header) error { return nil },
		MarkSafeFailover:      func(error) {},
		RecordError:           func(string, StreamFailure, bool) {},
		CompactFallback:       func([]byte, string) error { return nil },
		ErrorRule:             func(StreamFailure) (int, string, string, bool) { return 0, "", "", false },
		CapacitySuppressed:    func(string, string) {},
		MarkCyber:             func(CyberObservation) {},
		ToolCorrector:         corrector,
		RestoreClientTools:    func(b []byte) ([]byte, error) { return b, nil },
		RestoreNamespace:      func(b []byte) ([]byte, error) { return b, nil },
		RestoreToolNames:      func(b []byte, _ string) []byte { return b },
		EmptyCompleted:        func(string) error { return nil },
		StreamTimeout:         func(string) {},
		IdleCooldown:          func() {},
		IdleFailover:          func(time.Duration) error { return nil },
		FirstOutputError:      func(time.Time, string, string, time.Duration, string, http.Header) error { return nil },
		BuildOpenAIResponseFailedSSE: func(string, string, []byte, string) string {
			return ""
		},
		WrapOpenAIUpstreamWarningIfCyber: func(_ int, _ []byte, _ string, err error) error {
			return err
		},
		TruncateString:                      func(s string, _ int) string { return s },
		OpenAIStreamEventIsTerminalWithType: wire.OpenAIStreamEventIsTerminalWithType,
	}
}

func TestReadStreamingResponse_ToolCorrectorGating(t *testing.T) {
	chatShapedSSE := "data: {\"tool_calls\":[{\"index\":0,\"function\":{\"name\":\"execute_bash\",\"arguments\":\"{}\"}}]}\n\n" +
		"event: response.completed\n" +
		"data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"status\":\"completed\"}}\n\n"

	// Non-Codex stream must not invoke CodexToolCorrector even on Chat-shaped payload.
	corrector := NewCodexToolCorrector()
	sink := &streamTestSink{}
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(chatShapedSSE))}
	_, err := ReadStreamingResponse(t.Context(), resp, upstream.NewOutputContext(sink), newBaseStreamOptions(corrector, false), time.Now(), "gpt-5", "gpt-5", "")
	require.NoError(t, err)
	require.Zero(t, corrector.totalCorrected.Load())
	require.Contains(t, sink.buf.String(), `"name":"execute_bash"`)

	// Codex stream must skip standard response.* events.
	responsesShapedSSE := "event: response.output_item.added\n" +
		"data: {\"type\":\"response.output_item.added\",\"tool_calls\":[{\"index\":0,\"function\":{\"name\":\"execute_bash\",\"arguments\":\"{}\"}}]}\n\n" +
		"event: response.completed\n" +
		"data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_2\",\"status\":\"completed\"}}\n\n"
	corrector2 := NewCodexToolCorrector()
	sink2 := &streamTestSink{}
	resp2 := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(responsesShapedSSE))}
	_, err = ReadStreamingResponse(t.Context(), resp2, upstream.NewOutputContext(sink2), newBaseStreamOptions(corrector2, true), time.Now(), "gpt-5", "gpt-5", "")
	require.NoError(t, err)
	require.Zero(t, corrector2.totalCorrected.Load())
	require.Contains(t, sink2.buf.String(), `"name":"execute_bash"`)

	// Codex stream applies CodexToolCorrector on non-response.* Chat-shaped events.
	corrector3 := NewCodexToolCorrector()
	sink3 := &streamTestSink{}
	resp3 := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(chatShapedSSE))}
	_, err = ReadStreamingResponse(t.Context(), resp3, upstream.NewOutputContext(sink3), newBaseStreamOptions(corrector3, true), time.Now(), "gpt-5", "gpt-5", "")
	require.NoError(t, err)
	require.Equal(t, int64(1), corrector3.totalCorrected.Load())
	require.Contains(t, sink3.buf.String(), `"name":"bash"`)

	// Nil ToolCorrector with CodexFailureTerminal=true must not panic.
	sink4 := &streamTestSink{}
	resp4 := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(chatShapedSSE))}
	_, err = ReadStreamingResponse(t.Context(), resp4, upstream.NewOutputContext(sink4), newBaseStreamOptions(nil, true), time.Now(), "gpt-5", "gpt-5", "")
	require.NoError(t, err)
}

func TestReadStreamingResponse_RestoreClientToolsErrorMessage(t *testing.T) {
	sseBody := "event: response.completed\n" +
		"data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_3\",\"status\":\"completed\"}}\n\n"
	opts := newBaseStreamOptions(nil, false)
	opts.RestoreClientTools = func([]byte) ([]byte, error) {
		return nil, errors.New("boom")
	}
	sink := &streamTestSink{}
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(sseBody))}
	_, err := ReadStreamingResponse(t.Context(), resp, upstream.NewOutputContext(sink), opts, time.Now(), "gpt-5", "gpt-5", "")
	require.Error(t, err)
	require.Contains(t, err.Error(), "restore OpenAI Responses client tool response: boom")
	require.NotContains(t, err.Error(), "Grok")
}

func (b *hangingBody) Read(p []byte) (int, error) {
	if n, err := b.data.Read(p); err == nil {
		return n, nil
	}
	if b.panics {
		panic("reader bug")
	}
	<-b.closed
	return 0, io.ErrClosedPipe
}

func (b *hangingBody) Close() error {
	select {
	case <-b.closed:
	default:
		close(b.closed)
	}
	return nil
}

func runHangingStream(t *testing.T, sse string, panics bool, opts StreamOptions) (string, *StreamingResult, error) {
	t.Helper()
	body := &hangingBody{data: strings.NewReader(sse), closed: make(chan struct{}), panics: panics}
	timeout := time.AfterFunc(5*time.Second, func() { _ = body.Close() })
	defer timeout.Stop()
	sink := &streamTestSink{}
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: body}
	started := time.Now()
	result, err := ReadStreamingResponse(t.Context(), resp, upstream.NewOutputContext(sink), opts, started, "gpt-5", "gpt-5", "")
	require.Less(t, time.Since(started), 4*time.Second)
	_ = body.Close()
	return sink.buf.String(), result, err
}

// TestReadStreamingResponse_EndsAtTerminalEvent finishes with complete usage
// although the upstream never closes, with and without the timed reader.
func TestReadStreamingResponse_EndsAtTerminalEvent(t *testing.T) {
	for _, interval := range []time.Duration{0, time.Minute} {
		for _, staged := range []bool{false, true} {
			opts := newBaseStreamOptions(nil, true)
			opts.StreamInterval, opts.StageFirstOutput = interval, staged
			out, result, err := runHangingStream(t, completedTextSSE, false, opts)
			require.NoError(t, err)
			require.Contains(t, out, "response.completed")
			require.True(t, strings.HasSuffix(out, "\n\n"))
			require.Equal(t, 4, result.Usage.OutputTokens)
		}
	}
}

// TestReadStreamingResponse_ReaderPanic turns a panic of the background reader
// into this stream's read error.
func TestReadStreamingResponse_ReaderPanic(t *testing.T) {
	opts := newBaseStreamOptions(nil, false)
	opts.StreamInterval = time.Minute
	_, _, err := runHangingStream(t, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"hi\"}\n\n", true, opts)
	require.ErrorIs(t, err, errSSEReaderPanic)
}

// TestReadStreamingResponse_IdleBeforeOutputFailsOver switches provider when a
// native stream stays silent, but reports a timeout once output was delivered.
func TestReadStreamingResponse_IdleBeforeOutputFailsOver(t *testing.T) {
	retry := errors.New("retry elsewhere")
	safe := false
	opts := newBaseStreamOptions(nil, false)
	opts.NativeOpenAI, opts.StageFirstOutput, opts.StreamInterval = true, true, 30*time.Millisecond
	opts.Failover = func(string, []byte, string) error { return retry }
	opts.MarkSafeFailover = func(err error) { safe = errors.Is(err, retry) }
	created := "data: {\"type\":\"response.created\",\"response\":{\"id\":\"r\"}}\n\ndata: {\"type\":\"codex.rate_limits\"}\n\n"
	out, _, err := runHangingStream(t, created, false, opts)
	require.ErrorIs(t, err, retry)
	require.True(t, safe)
	require.Empty(t, out)

	_, _, err = runHangingStream(t, created+"data: {\"type\":\"response.output_text.delta\",\"delta\":\"hi\"}\n\n", false, opts)
	require.EqualError(t, err, "stream data interval timeout")
}

// TestReadStreamingResponse_ForwardsKeepalive hands upstream keepalive events
// to the heartbeat writer without releasing the staged attempt.
func TestReadStreamingResponse_ForwardsKeepalive(t *testing.T) {
	var forwarded []string
	opts := newBaseStreamOptions(nil, false)
	opts.NativeOpenAI, opts.StageFirstOutput = true, true
	opts.ForwardKeepalive = func(data []byte) { forwarded = append(forwarded, string(data)) }
	sse := "event: keepalive\ndata: {\"type\":\"keepalive\",\"sequence_number\":1}\n\ndata: {\"type\":\"keepalive\"}\n\n"
	out, _, err := runHangingStream(t, sse+completedTextSSE, false, opts)
	require.NoError(t, err)
	require.Equal(t, []string{`{"type":"keepalive","sequence_number":1}`, `{"type":"keepalive"}`}, forwarded)
	require.NotContains(t, out, "keepalive")
}

// TestPrivateEventsReachOnlyCodex withholds events of the Codex backend from
// clients that parse a closed event list, while the gateway still observes them.
func TestPrivateEventsReachOnlyCodex(t *testing.T) {
	private := []string{"codex.rate_limits", "codex.response.metadata", "response.metadata", "responsesapi.websocket_timing"}
	var sse strings.Builder
	sse.WriteString("event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"r\"}}\n\n")
	for _, name := range private {
		sse.WriteString("event: " + name + "\ndata: {\"type\":\"" + name + "\"}\n\n")
	}
	sse.WriteString("event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"hi\"}\n\ndata: {\"type\":\"codex.rate_limits\"}\n\n" + completedTextSSE)

	for _, reader := range []string{"standard", "staged", "passthrough"} {
		for _, hide := range []bool{false, true} {
			var observed []string
			observe := func(_ []byte, eventType string) { observed = append(observed, eventType) }
			opts := newBaseStreamOptions(nil, false)
			opts.HidePrivateEvents, opts.Observe = hide, observe
			opts.NativeOpenAI, opts.StageFirstOutput = reader != "standard", reader == "staged"
			sink := &streamTestSink{}
			resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(sse.String()))}
			output := upstream.NewOutputContext(sink)
			var err error
			if reader == "passthrough" {
				_, err = ReadPassthroughStreaming(t.Context(), resp, output, PassthroughOptions{
					StreamOptions: opts,
					Headers:       func(http.Header, http.Header) {},
					ObserveModel:  observe,
					MissingUsage:  func(*http.Response, *wire.ForwardUsage, string, bool) {},
				}, time.Now(), "gpt-5", "gpt-5")
			} else {
				_, err = ReadStreamingResponse(t.Context(), resp, output, opts, time.Now(), "gpt-5", "gpt-5", "")
			}
			require.NoError(t, err, reader)
			require.Contains(t, sink.buf.String(), `"delta":"hi"`, reader)
			require.NotContains(t, sink.buf.String(), "\n\n\n", reader)
			for _, name := range private {
				require.Contains(t, observed, name, reader)
				require.Equal(t, !hide, strings.Contains(sink.buf.String(), name), "%s %s", reader, name)
			}
		}
	}
}
