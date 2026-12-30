package harness_regression

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/gateway/failover"
	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
)

// harness_error_boundary_scenario_test.go covers gateway/httpapi/text_failure.go,
// gateway/httpapi/failover_projection.go, gateway/httpapi/openai_failover_error.go
// and gateway/failover/request.go (capability 14).

// attempts scripts the upstream result of each attempt and counts exchanges.
type attempts struct {
	outcomes  []error
	providers []int64
}

func (a *attempts) SelectRequest(_ context.Context, excluded map[int64]struct{}, pin int64) (failover.Attempt[int64], error) {
	id := pin
	for next := int64(1); id == 0; next++ {
		if _, skip := excluded[next]; !skip {
			id = next
		}
	}
	return failover.Attempt[int64]{Target: id, ProviderID: id, Available: true}, nil
}

func (*attempts) AcquireRequest(context.Context, int64) (func(), bool) { return func() {}, true }

func (a *attempts) ExchangeRequest(_ context.Context, id int64) error {
	a.providers = append(a.providers, id)
	if len(a.providers) > len(a.outcomes) {
		return nil
	}
	return a.outcomes[len(a.providers)-1]
}

func (*attempts) FinishRequest(_ context.Context, _ int64, err error) (*failover.FailureInfo, error) {
	if failure, ok := errors.AsType[*failover.UpstreamFailoverError](err); ok {
		return failure.RetryFailure(), err
	}
	return nil, err
}

func newErrorContext(t *testing.T) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/test", nil)
	return c, recorder
}

// TestErrorFormat_PerProtocol writes one upstream failure in the error shape
// each client library parses.
func TestErrorFormat_PerProtocol(t *testing.T) {
	failures := []struct {
		name           string
		upstreamStatus int
		status         int
		anthropicType  string
		openaiType     string
		googleStatus   string
	}{
		{"rate limit", http.StatusTooManyRequests, http.StatusTooManyRequests, "rate_limit_error", "rate_limit_error", "RESOURCE_EXHAUSTED"},
		{"overloaded", 529, http.StatusServiceUnavailable, "overloaded_error", "upstream_error", "INTERNAL"},
		{"rejected provider credential", http.StatusUnauthorized, http.StatusBadGateway, "upstream_error", "upstream_error", "INTERNAL"},
	}
	for _, failure := range failures {
		for _, client := range textProtocols {
			t.Run(failure.name+"/"+string(client), func(t *testing.T) {
				c, recorder := newErrorContext(t)
				gatewayhttp.WriteTextFailure(c, client, nil, &failover.UpstreamFailoverError{
					Platform: "openai", StatusCode: failure.upstreamStatus,
					ResponseBody: []byte(`{"error":{"message":"provider secret sk-live-123","type":"x"}}`),
				}, false)
				require.Equal(t, failure.status, recorder.Code, recorder.Body.String())
				require.Contains(t, recorder.Header().Get("Content-Type"), "application/json")
				require.NotContains(t, recorder.Body.String(), "sk-live-123")

				body := gjson.Parse(recorder.Body.String())
				require.NotEmpty(t, body.Get("error.message").String())
				switch client {
				case messagesProtocol:
					require.Equal(t, "error", body.Get("type").String())
					require.Equal(t, failure.anthropicType, body.Get("error.type").String())
				case geminiProtocol:
					require.EqualValues(t, failure.status, body.Get("error.code").Int())
					require.Equal(t, failure.googleStatus, body.Get("error.status").String())
				default:
					require.False(t, body.Get("type").Exists(), "only Anthropic wraps errors in a type")
					require.Equal(t, failure.openaiType, body.Get("error.type").String())
				}
			})
		}
	}
	t.Run("after the stream started", func(t *testing.T) {
		for client, event := range map[protocol.ProtocolID]string{messagesProtocol: "event: error", responsesProtocol: "response.failed", chatProtocol: `"error"`} {
			c, recorder := newErrorContext(t)
			c.Header("Content-Type", "text/event-stream")
			gatewayhttp.WriteTextFailure(c, client, nil, &failover.UpstreamFailoverError{Platform: "openai", StatusCode: http.StatusBadGateway}, true)
			require.Contains(t, recorder.Body.String(), event, client)
			require.Contains(t, recorder.Body.String(), "data: ", client)
		}
	})
}

// TestErrorFormat_RetryAfter relays usable delays and drops the rest.
func TestErrorFormat_RetryAfter(t *testing.T) {
	soon := time.Now().Add(time.Hour).UTC().Format(http.TimeFormat)
	for _, tt := range []struct {
		name, value, want string
	}{
		{"seconds", "30", "30"},
		{"padded", " 30 ", "30"},
		{"date", soon, soon},
		{"one week", "604800", "604800"},
		{"longer than a week", "604801", ""},
		{"far date", time.Now().Add(30 * 24 * time.Hour).UTC().Format(http.TimeFormat), ""},
		{"negative", "-1", ""},
		{"text", "soon", ""},
		{"header injection", "30\r\nX-Admin: 1", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, recorder := newErrorContext(t)
			gatewayhttp.CopyFailoverRetryAfter(c, http.Header{"Retry-After": {tt.value}})
			require.Equal(t, tt.want, recorder.Header().Get("Retry-After"))
		})
	}
	for _, client := range textProtocols {
		t.Run("rate limit reaches "+string(client), func(t *testing.T) {
			c, recorder := newErrorContext(t)
			gatewayhttp.WriteTextFailure(c, client, nil, &failover.UpstreamFailoverError{
				Platform: "openai", StatusCode: http.StatusTooManyRequests, ResponseHeaders: http.Header{"Retry-After": {"17"}},
			}, false)
			require.Equal(t, http.StatusTooManyRequests, recorder.Code)
			require.Equal(t, "17", recorder.Header().Get("Retry-After"))
		})
	}
}

// TestErrorFormat_IdempotencyProtection repeats a request only while the
// upstream cannot have acted on it.
func TestErrorFormat_IdempotencyProtection(t *testing.T) {
	overloaded := &failover.UpstreamFailoverError{StatusCode: http.StatusServiceUnavailable}
	unknown := &failover.UpstreamFailoverError{StatusCode: http.StatusBadGateway, NextProviderAction: failover.NextProviderStop, Reason: failover.WriteOutcomeUnknown}
	invalid := errors.New("invalid request")
	for _, tt := range []struct {
		name      string
		outcomes  []error
		switches  int
		providers []int64
		wantErr   error
	}{
		{"success is not repeated", nil, 3, []int64{1}, nil},
		{"a rejected attempt moves on once", []error{overloaded}, 3, []int64{1, 2}, nil},
		{"switches are bounded", []error{overloaded, overloaded, overloaded, overloaded}, 2, []int64{1, 2, 3}, overloaded},
		{"an unknown write outcome is final", []error{unknown}, 3, []int64{1}, unknown},
		{"a client error is final", []error{invalid}, 3, []int64{1}, invalid},
	} {
		t.Run(tt.name, func(t *testing.T) {
			run := &attempts{outcomes: tt.outcomes}
			err := failover.RunRequest(t.Context(), tt.switches, run)
			require.ErrorIs(t, err, tt.wantErr)
			require.Equal(t, tt.providers, run.providers)
		})
	}
	t.Run("the client is told to check first", func(t *testing.T) {
		c, recorder := newErrorContext(t)
		gatewayhttp.WriteTextFailure(c, responsesProtocol, nil, unknown, false)
		require.Equal(t, http.StatusBadGateway, recorder.Code)
		require.Equal(t, "write_outcome_unknown", gjson.Get(recorder.Body.String(), "error.type").String())
		require.Equal(t, gatewayhttp.UnknownWriteMessage, gjson.Get(recorder.Body.String(), "error.message").String())
	})
	t.Run("a delivered answer is not followed by an error", func(t *testing.T) {
		c, recorder := newErrorContext(t)
		c.JSON(http.StatusOK, gin.H{"id": "resp_1"})
		gatewayhttp.MarkResponseCommitted(c)
		gatewayhttp.WriteTextFailure(c, responsesProtocol, nil, overloaded, false)
		require.JSONEq(t, `{"id":"resp_1"}`, recorder.Body.String())
	})
}
