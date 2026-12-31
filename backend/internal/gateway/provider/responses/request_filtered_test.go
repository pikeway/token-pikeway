package responses

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/gateway/compact"
	"github.com/TokenFlux/TokenRouter/internal/gateway/failover"
	"github.com/TokenFlux/TokenRouter/internal/upstream/openai"
)

// request_filtered_test.go covers RunHTTP filtered signal matching, redirects,
// and single-attempt replay suppression on the alternate leg.

const filteredTestEnvelope = `{"error":{"code":"request_rejected","type":"new_api_error","param":"","message":"请求被策略拒绝 (code: request_filtered) (request id: example123)"}}`

func filteredRunOptions(t *testing.T, rf *RequestFilteredOptions, status int, responseBody string, requests *int) HTTPOptions {
	t.Helper()
	terminal := errors.New("terminal presenter called")
	return HTTPOptions{
		Exchange: openai.HTTPExchangeOptions{
			RequestContext: func(ctx context.Context) (context.Context, context.CancelFunc) { return ctx, func() {} },
			Build: func(ctx context.Context, body []byte) (*http.Request, error) {
				return http.NewRequestWithContext(ctx, http.MethodPost, "https://a.example/v1/responses", strings.NewReader(string(body)))
			},
			ApplyHeaders:   func(http.Header) {},
			Latency:        func(time.Duration) {},
			TransportError: func(err error) error { return err },
			Do: func(*http.Request) (*http.Response, error) {
				*requests++
				return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(responseBody))}, nil
			},
		},
		ReadErrorBody:          func(resp *http.Response) []byte { b, _ := io.ReadAll(resp.Body); return b },
		ReadErrorBodyWithError: func(resp *http.Response) ([]byte, error) { return io.ReadAll(resp.Body) },
		ShouldFailover:         func(int, string, []byte) bool { return false },
		HTTPFailover: func(*http.Response, []byte, string, string) error {
			t.Fatal("HTTPFailover must not run for filtered signal")
			return nil
		},
		ErrorResponse:   func(*http.Response, []byte, string) error { return terminal },
		RequestFiltered: rf,
	}
}

func TestRunHTTPRequestFilteredSignal(t *testing.T) {
	baseBody := `{"model":"gpt-5.1","input":"hello"}`
	for _, tc := range []struct {
		name       string
		rf         *RequestFilteredOptions
		body       string
		respBody   string
		wantAction failover.NextProviderAction
		wantReason bool
	}{
		{
			name: "trusted signal allows switch",
			rf:   &RequestFilteredOptions{Host: "a.example", MaxErrorBodyBytes: 1 << 20, ReplaySafe: func([]byte) bool { return true }},
			body: baseBody, respBody: filteredTestEnvelope, wantAction: failover.NextProviderRetry, wantReason: true,
		},
		{
			name: "structured request_filtered",
			rf:   &RequestFilteredOptions{Host: "a.example", MaxErrorBodyBytes: 1 << 20, ReplaySafe: func([]byte) bool { return true }},
			body: baseBody, respBody: `{"error":{"code":"request_filtered"}}`, wantAction: failover.NextProviderRetry, wantReason: true,
		},
		{
			name: "replay unsafe stops switching",
			rf:   &RequestFilteredOptions{Host: "a.example", MaxErrorBodyBytes: 1 << 20, ReplaySafe: func([]byte) bool { return false }},
			body: baseBody, respBody: filteredTestEnvelope, wantAction: failover.NextProviderStop, wantReason: true,
		},
		{
			name: "image intent stops switching",
			rf:   &RequestFilteredOptions{Host: "a.example", ImageIntent: true, MaxErrorBodyBytes: 1 << 20, ReplaySafe: func([]byte) bool { return true }},
			body: baseBody, respBody: filteredTestEnvelope, wantAction: failover.NextProviderStop, wantReason: true,
		},
		{
			name: "administrator passthrough rule owns response",
			rf: &RequestFilteredOptions{
				Host: "a.example", MaxErrorBodyBytes: 1 << 20, ReplaySafe: func([]byte) bool { return true },
				PassthroughRuleMatched: func([]byte) bool { return true },
			},
			body: baseBody, respBody: filteredTestEnvelope,
		},
		{
			name: "different inner code not signal",
			rf:   &RequestFilteredOptions{Host: "a.example", MaxErrorBodyBytes: 1 << 20, ReplaySafe: func([]byte) bool { return true }},
			body: baseBody, respBody: `{"error":{"code":"request_rejected","type":"new_api_error","param":"","message":"请求被策略拒绝 (code: content_filter)"}}`,
		},
		{
			name: "cyber policy body not signal",
			rf:   &RequestFilteredOptions{Host: "a.example", MaxErrorBodyBytes: 1 << 20, ReplaySafe: func([]byte) bool { return true }},
			body: baseBody, respBody: `{"error":{"code":"cyber_policy","message":"Request filtered"}}`,
		},
		{
			name: "body reaching read limit is not signal",
			rf:   &RequestFilteredOptions{Host: "a.example", MaxErrorBodyBytes: int64(len(filteredTestEnvelope)), ReplaySafe: func([]byte) bool { return true }},
			body: baseBody, respBody: filteredTestEnvelope,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := 0
			options := filteredRunOptions(t, tc.rf, http.StatusBadRequest, tc.respBody, &requests)
			result, err := RunHTTP(context.Background(), HTTPInput{Body: []byte(tc.body)}, options)
			require.Nil(t, result)
			require.Error(t, err)
			require.Equal(t, 1, requests)
			if !tc.wantReason {
				require.NotContains(t, err.Error(), "failover")
				var failoverErr *failover.UpstreamFailoverError
				require.False(t, errors.As(err, &failoverErr), "non-signal error must reach terminal presenter")
				return
			}
			failoverErr, ok := errors.AsType[*failover.UpstreamFailoverError](err)
			require.True(t, ok)
			require.Equal(t, failover.OpenAIRequestFilteredReason, failoverErr.Reason)
			require.Equal(t, 400, failoverErr.StatusCode)
			require.Equal(t, failover.GatewayFailureScopeRequest, failoverErr.Scope)
			require.False(t, failoverErr.RetryableOnSameProvider)
			require.Equal(t, tc.wantAction, failoverErr.NextProviderAction)
			require.Empty(t, failoverErr.ResponseBody)
			require.Empty(t, failoverErr.ResponseHeaders)
		})
	}
}

func TestRunHTTPRequestFilteredReadErrorAndRedirect(t *testing.T) {
	t.Run("partial read error stops switching", func(t *testing.T) {
		requests := 0
		rf := &RequestFilteredOptions{Host: "a.example", MaxErrorBodyBytes: 1 << 20, ReplaySafe: func([]byte) bool { return true }}
		options := filteredRunOptions(t, rf, http.StatusBadRequest, filteredTestEnvelope, &requests)
		options.ReadErrorBodyWithError = func(resp *http.Response) ([]byte, error) {
			b, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			return b, io.ErrUnexpectedEOF
		}
		_, err := RunHTTP(context.Background(), HTTPInput{Body: []byte(`{"model":"gpt-5.1","input":"hello"}`)}, options)
		failoverErr, ok := errors.AsType[*failover.UpstreamFailoverError](err)
		require.True(t, ok)
		require.Equal(t, failover.OpenAIRequestFilteredReason, failoverErr.Reason)
		require.Equal(t, failover.NextProviderStop, failoverErr.NextProviderAction)
		require.Equal(t, 1, requests)
	})

	for _, tc := range []struct {
		name       string
		alternate  bool
		wantStatus int
		wantReason bool
	}{
		{"source 307 returns 502 without switch", false, 502, false},
		{"alternate 307 returns filtered failure", true, 400, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := 0
			rf := &RequestFilteredOptions{Host: "a.example", Alternate: tc.alternate, ReplaySafe: func([]byte) bool { return true }}
			options := filteredRunOptions(t, rf, http.StatusTemporaryRedirect, ``, &requests)
			_, err := RunHTTP(context.Background(), HTTPInput{Body: []byte(`{"model":"gpt-5.1","input":"hello"}`)}, options)
			failoverErr, ok := errors.AsType[*failover.UpstreamFailoverError](err)
			require.True(t, ok)
			require.Equal(t, tc.wantStatus, failoverErr.StatusCode)
			require.Equal(t, failover.NextProviderStop, failoverErr.NextProviderAction)
			if tc.wantReason {
				require.Equal(t, failover.OpenAIRequestFilteredReason, failoverErr.Reason)
			} else {
				require.Empty(t, failoverErr.Reason)
			}
			require.Equal(t, 1, requests)
		})
	}
}

// TestRunHTTPRequestFilteredAlternateSuppressesRepairs proves the merge anti-reentry
// rule: on an alternate leg every provider-internal repair (including account-bound
// history repair inside rejected-field normalization) is disabled, while the same
// input on a source leg still uses its ordinary one-time local repair.
func TestRunHTTPRequestFilteredAlternateSuppressesRepairs(t *testing.T) {
	cases := []struct {
		name     string
		body     string
		status   int
		respBody string
		setup    func(*HTTPOptions, *int)
	}{
		{
			name:     "account-bound history repair",
			body:     `{"model":"gpt-5.1","input":[{"type":"reasoning","encrypted_content":"opaque"},{"role":"user","content":"hi"}]}`,
			status:   400,
			respBody: `{"error":{"message":"This request contains account-bound history or file references; remove them"}}`,
		},
		{
			name:     "rejected field repair",
			body:     `{"model":"gpt-5.1","input":"hi","max_output_tokens":32}`,
			status:   400,
			respBody: `{"error":{"code":"unknown_parameter","param":"max_output_tokens","message":"Unknown parameter: max_output_tokens"}}`,
		},
		{
			name:     "invalid encrypted content repair",
			body:     `{"model":"gpt-5.1","input":[{"type":"reasoning","encrypted_content":"opaque"},{"role":"user","content":"hi"}]}`,
			status:   400,
			respBody: `{"error":{"code":"invalid_encrypted_content","message":"invalid encrypted content"}}`,
			setup: func(o *HTTPOptions, calls *int) {
				o.RetryEncrypted = func(body []byte) ([]byte, bool, error) { *calls++; return body, true, nil }
			},
		},
		{
			name:     "agent task recovery",
			body:     `{"model":"gpt-5.1","input":"hi"}`,
			status:   400,
			respBody: `{"error":{"code":"invalid_agent_task","message":"task not found"}}`,
			setup: func(o *HTTPOptions, calls *int) {
				o.IsAgentIdentity = func(context.Context) bool { return true }
				o.InvalidAgentTask = func(int, []byte) bool { return true }
				o.RecoverAgentTask = func(context.Context) error { *calls++; return nil }
			},
		},
		{
			name:     "compact http fallback",
			body:     `{"model":"gpt-5.1","input":"hi"}`,
			status:   400,
			respBody: `{"error":{"message":"compact failed"}}`,
			setup: func(o *HTTPOptions, calls *int) {
				o.CompactRetry = func(_ []byte, _ int, _ string, _ []byte, tried bool) ([]byte, string, bool) {
					if tried {
						return nil, "", false
					}
					*calls++
					return []byte(`{"model":"gpt-5.1","input":"hi"}`), "gpt-5.1", true
				}
				o.ErrorDetails = func([]byte) (string, string) { return "compact failed", "compact_error" }
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, alternate := range []bool{false, true} {
				requests, repairs := 0, 0
				rf := &RequestFilteredOptions{Host: "b.example", Alternate: alternate, MaxErrorBodyBytes: 1 << 20, ReplaySafe: func([]byte) bool { return true }}
				options := filteredRunOptions(t, rf, tc.status, tc.respBody, &requests)
				if tc.setup != nil {
					tc.setup(&options, &repairs)
				}
				_, err := RunHTTP(context.Background(), HTTPInput{Body: []byte(tc.body)}, options)
				require.Error(t, err)
				if alternate {
					require.Equal(t, 1, requests, "alternate leg must issue exactly one HTTP exchange")
					require.Zero(t, repairs, "alternate leg must not run any local repair")
				} else {
					require.Equal(t, 2, requests, "source leg still attempts its local repair once")
				}
			}
		})
	}
}

func TestRunHTTPRequestFilteredAlternateBlocksReaderAndTransportReplay(t *testing.T) {
	t.Run("reader compact recovery suppressed", func(t *testing.T) {
		requests, compactCalls := 0, 0
		options := filteredRunOptions(t, &RequestFilteredOptions{Host: "b.example", Alternate: true}, http.StatusOK, `{"error":{"message":"compact rejected"}}`, &requests)
		options.NonStreamOptions = func() openai.NonStreamOptions {
			return openai.NonStreamOptions{ReadBody: func(io.Reader) ([]byte, error) {
				return nil, &compact.Failure{Message: "compact unsupported", Payload: []byte(`{"error":{"message":"compact unsupported"}}`)}
			}}
		}
		options.CompactRetry = func([]byte, int, string, []byte, bool) ([]byte, string, bool) {
			compactCalls++
			return []byte(`{"model":"gpt-5.1","input":"x"}`), "gpt-5.1", true
		}
		options.CompactErrorResponse = func(resp *http.Response, signal CompactFailure) (*http.Response, []byte) {
			return &http.Response{StatusCode: 400, Header: make(http.Header)}, signal.Payload
		}
		_, err := RunHTTP(context.Background(), HTTPInput{Body: []byte(`{"model":"gpt-5.1","input":"x"}`)}, options)
		require.Error(t, err)
		require.Equal(t, 1, requests)
		require.Zero(t, compactCalls)
	})

	t.Run("ErrStreamReplay loop suppressed", func(t *testing.T) {
		requests := 0
		options := filteredRunOptions(t, &RequestFilteredOptions{Host: "b.example", Alternate: true}, http.StatusOK, `{}`, &requests)
		options.Exchange.Do = func(*http.Request) (*http.Response, error) {
			requests++
			return nil, openai.ErrStreamReplay
		}
		_, err := RunHTTP(context.Background(), HTTPInput{Body: []byte(`{"model":"gpt-5.1","input":"x"}`)}, options)
		require.ErrorIs(t, err, openai.ErrStreamReplay)
		require.Equal(t, 1, requests)
	})

	t.Run("connection reset replay suppressed", func(t *testing.T) {
		requests := 0
		options := filteredRunOptions(t, &RequestFilteredOptions{Host: "b.example", Alternate: true}, http.StatusOK, `{}`, &requests)
		transportFailure := fmt.Errorf("read response: %w", syscall.ECONNRESET)
		options.Exchange.Do = func(*http.Request) (*http.Response, error) {
			requests++
			return nil, transportFailure
		}
		_, err := RunHTTP(context.Background(), HTTPInput{Body: []byte(`{"model":"gpt-5.1","input":"x"}`)}, options)
		require.ErrorIs(t, err, transportFailure)
		require.Equal(t, 1, requests)
	})
}
