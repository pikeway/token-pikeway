package responses

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/gateway/compact"
	"github.com/TokenFlux/TokenRouter/internal/upstream/openai"
)

// trackedBody counts network-body closes performed by the HTTP recovery runner.
type trackedBody struct {
	io.Reader     // supplied failure payload
	closes    int // recorded close attempts
}

// Close records one cleanup attempt and succeeds for this body fixture.
func (b *trackedBody) Close() error { b.closes++; return nil }

// TestRunHTTPRecoveryBoundaries returns repeated HTTP rejection fixtures for
// agent, ciphertext, and ordinary failures. It protects one recovery per
// applicable budget, ciphertext lineage marking, terminal errors, and closure
// of each network body before retry.
func TestRunHTTPRecoveryBoundaries(t *testing.T) {
	for _, kind := range []string{"agent", "encrypted", "plain"} {
		t.Run(kind, func(t *testing.T) {
			bodies := []*trackedBody{}
			requests, recoveries, lineages := 0, 0, 0
			terminal := errors.New("original upstream failure")
			options := HTTPOptions{
				Exchange: openai.HTTPExchangeOptions{
					RequestContext: func(ctx context.Context) (context.Context, context.CancelFunc) { return ctx, func() {} },
					Build: func(ctx context.Context, body []byte) (*http.Request, error) {
						return http.NewRequestWithContext(ctx, http.MethodPost, "http://fixture.invalid/responses", strings.NewReader(string(body)))
					},
					ApplyHeaders: func(http.Header) {}, Latency: func(time.Duration) {}, TransportError: func(err error) error { return err },
					Do: func(*http.Request) (*http.Response, error) {
						requests++
						b := &trackedBody{Reader: strings.NewReader(`{"error":{"message":"rejected"}}`)}
						bodies = append(bodies, b)
						return &http.Response{StatusCode: http.StatusBadRequest, Header: make(http.Header), Body: b}, nil
					},
				},
				// Fixture bodies wrap strings.Reader, whose reads have no transport
				// failures; recovery assertions therefore inspect bytes and close
				// counts.
				ReadErrorBody:    func(resp *http.Response) []byte { b, _ := io.ReadAll(resp.Body); return b },
				IsAgentIdentity:  func(context.Context) bool { return kind == "agent" },
				InvalidAgentTask: func(int, []byte) bool { return true },
				RecoverAgentTask: func(context.Context) error { recoveries++; return nil },
				RedactErrorBody:  func(_ context.Context, b []byte) []byte { return b },
				ErrorDetails: func([]byte) (string, string) {
					if kind == "encrypted" {
						return "rejected", "invalid_encrypted_content"
					}
					return "rejected", ""
				},
				RetryEncrypted: func([]byte) ([]byte, bool, error) {
					recoveries++
					return []byte(`{"model":"gpt-5","input":[]}`), true, nil
				},
				MarkInvalidLineage: func([]byte, string) { lineages++ },
				CompactRetry:       func([]byte, int, string, []byte, bool) ([]byte, string, bool) { return nil, "", false },
				ShouldFailover:     func(int, string, []byte) bool { return false },
				ErrorResponse:      func(*http.Response, []byte, string) error { return terminal },
				Log:                func(string, ...any) {},
			}
			result, err := RunHTTP(context.Background(), HTTPInput{Body: []byte(`{"model":"gpt-5"}`)}, options)
			require.Nil(t, result)
			require.ErrorIs(t, err, terminal)
			expected := 2
			if kind == "plain" {
				expected = 1
			}
			require.Equal(t, expected, requests)
			if kind == "plain" {
				require.Zero(t, recoveries)
			} else {
				require.Equal(t, 1, recoveries)
			}
			if kind == "encrypted" {
				require.Equal(t, 1, lineages)
			} else {
				require.Zero(t, lineages)
			}
			for _, b := range bodies {
				require.Equal(t, 1, b.closes, "实际网络响应体在恢复前关闭")
			}
		})
	}
}

// TestRunHTTPLineageEvidenceFollowsHistoryRepair rejects account-bound history first
// and ciphertext second. The evidence must hold the repaired history only, because
// the removed items had no part in the second rejection.
func TestRunHTTPLineageEvidenceFollowsHistoryRepair(t *testing.T) {
	rejections := []string{
		`{"error":{"message":"This request contains account-bound history or file references"}}`,
		`{"error":{"code":"invalid_encrypted_content","message":"rejected"}}`,
		`{"error":{"message":"final"}}`,
	}
	terminal := errors.New("terminal")
	body := `{"model":"gpt-5","input":[{"type":"reasoning","id":"rs_1","encrypted_content":"old"},{"type":"message","role":"user","content":"hi"}]}`
	var sent []string
	var evidence string
	_, err := RunHTTP(context.Background(), HTTPInput{Body: []byte(body), LineageEntryBody: []byte(body)}, HTTPOptions{
		Exchange: openai.HTTPExchangeOptions{
			RequestContext: func(ctx context.Context) (context.Context, context.CancelFunc) { return ctx, func() {} },
			Build: func(ctx context.Context, body []byte) (*http.Request, error) {
				sent = append(sent, string(body))
				return http.NewRequestWithContext(ctx, http.MethodPost, "http://fixture.invalid/responses", strings.NewReader(string(body)))
			},
			ApplyHeaders: func(http.Header) {}, Latency: func(time.Duration) {}, TransportError: func(err error) error { return err },
			Do: func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusBadRequest, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(rejections[len(sent)-1]))}, nil
			},
		},
		ReadErrorBody: func(resp *http.Response) []byte { b, _ := io.ReadAll(resp.Body); return b },
		RetryEncrypted: func([]byte) ([]byte, bool, error) {
			return []byte(`{"model":"gpt-5","input":[]}`), true, nil
		},
		MarkInvalidLineage: func(body []byte, _ string) { evidence = string(body) },
		ShouldFailover:     func(int, string, []byte) bool { return false },
		ErrorResponse:      func(*http.Response, []byte, string) error { return terminal },
	})
	require.ErrorIs(t, err, terminal)
	require.Len(t, sent, 3)
	require.Equal(t, sent[1], evidence)
	require.NotContains(t, evidence, "old")
}

// TestRunHTTPTransportFailureDoesNotRecover makes request construction fail
// before a response exists. The runner must return that same failure and a nil
// result before HTTP recovery callbacks are needed.
func TestRunHTTPTransportFailureDoesNotRecover(t *testing.T) {
	failure := errors.New("transport canceled")
	options := HTTPOptions{Exchange: openai.HTTPExchangeOptions{
		RequestContext: func(ctx context.Context) (context.Context, context.CancelFunc) { return ctx, func() {} },
		Build:          func(context.Context, []byte) (*http.Request, error) { return nil, failure },
	}}
	result, err := RunHTTP(context.Background(), HTTPInput{}, options)
	require.Nil(t, result)
	require.ErrorIs(t, err, failure)
}

// TestRunHTTPNonStreamCompactRecoveryAndTerminalClassification verifies that
// buffered Compact reader failures close the failed attempt body before the
// next exchange, record CompactRetryObserved on retry, and route unrecovered
// Compact signals through CompactErrorResponse, ShouldFailover, and ErrorResponse.
func TestRunHTTPNonStreamCompactRecoveryAndTerminalClassification(t *testing.T) {
	for _, failoverEligible := range []bool{true, false} {
		name := "terminal_presenter"
		if failoverEligible {
			name = "compact_failover"
		}
		t.Run(name, func(t *testing.T) {
			var bodies []*trackedBody
			observedRetries := 0
			var observedModels []string
			failoverErr := errors.New("compact failover classified")
			presenterErr := errors.New("compact terminal presented")
			var presenterModel string

			options := HTTPOptions{
				Exchange: openai.HTTPExchangeOptions{
					RequestContext: func(ctx context.Context) (context.Context, context.CancelFunc) { return ctx, func() {} },
					Build: func(ctx context.Context, body []byte) (*http.Request, error) {
						return http.NewRequestWithContext(ctx, http.MethodPost, "http://fixture.invalid/responses", strings.NewReader(string(body)))
					},
					ApplyHeaders:   func(http.Header) {},
					Latency:        func(time.Duration) {},
					TransportError: func(err error) error { return err },
					Do: func(*http.Request) (*http.Response, error) {
						if len(bodies) > 0 {
							require.GreaterOrEqual(t, bodies[len(bodies)-1].closes, 1, "prior attempt body must close before next exchange")
						}
						b := &trackedBody{Reader: strings.NewReader(`{"error":{"message":"compact rejected"}}`)}
						bodies = append(bodies, b)
						return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: b}, nil
					},
				},
				NonStreamOptions: func() openai.NonStreamOptions {
					return openai.NonStreamOptions{
						ReadBody: func(io.Reader) ([]byte, error) {
							return nil, &compact.Failure{
								Message: "compact unsupported",
								Payload: []byte(`{"error":{"message":"compact unsupported"}}`),
							}
						},
					}
				},
				CompactRetry: func(_ []byte, _ int, _ string, _ []byte, tried bool) ([]byte, string, bool) {
					if tried {
						return nil, "", false
					}
					return []byte(`{"model":"gpt-5.1-codex"}`), "gpt-5.1-codex", true
				},
				CompactRetryObserved: func(*http.Response, []byte, string) {
					observedRetries++
				},
				ObserveUpstreamModel: func(model string) {
					observedModels = append(observedModels, model)
				},
				CompactErrorResponse: func(_ *http.Response, signal CompactFailure) (*http.Response, []byte) {
					return &http.Response{
						StatusCode: http.StatusBadRequest,
						Header:     make(http.Header),
					}, signal.Payload
				},
				ShouldFailover: func(int, string, []byte) bool {
					return failoverEligible
				},
				CompactFailover: func(*http.Response, []byte, string, string) error {
					return failoverErr
				},
				ErrorResponse: func(_ *http.Response, _ []byte, model string) error {
					presenterModel = model
					return presenterErr
				},
			}

			result, err := RunHTTP(context.Background(), HTTPInput{
				Body:          []byte(`{"model":"gpt-5"}`),
				BillingModel:  "gpt-5-billing",
				UpstreamModel: "gpt-5",
			}, options)
			require.Nil(t, result)
			require.Len(t, bodies, 2)
			require.Equal(t, 1, observedRetries)
			require.Equal(t, []string{"gpt-5.1-codex"}, observedModels)
			for i, b := range bodies {
				require.GreaterOrEqual(t, b.closes, 1, "attempt %d body must close", i)
			}
			if failoverEligible {
				require.ErrorIs(t, err, failoverErr)
			} else {
				require.ErrorIs(t, err, presenterErr)
				require.Equal(t, "gpt-5.1-codex", presenterModel)
			}
		})
	}
}

// TestRejectsEncryptedContent recognizes refused replay ciphertext without
// taking every signature error for one.
func TestRejectsEncryptedContent(t *testing.T) {
	require.True(t, rejectsEncryptedContent("invalid_encrypted_content", ""))
	require.True(t, rejectsEncryptedContent("thinking_signature_invalid", "the encrypted content for item rs_1 could not be verified"))
	require.False(t, rejectsEncryptedContent("thinking_signature_invalid", "invalid signature in thinking block"))
	require.False(t, rejectsEncryptedContent("invalid_value", "encrypted content could not be verified"))
}
