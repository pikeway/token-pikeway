package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/infra/httpclient/tlsfingerprint"
	"github.com/TokenFlux/TokenRouter/internal/scheduler"
)

type countedRPM struct {
	scheduler.RPMCache
	counts map[int64]int
	err    error
}

func (c *countedRPM) IncrementRPM(_ context.Context, id int64) (int, error) {
	c.counts[id]++
	return c.counts[id], c.err
}

type failingTransport struct{ calls int }

func (f *failingTransport) Do(*http.Request, string, int64, int) (*http.Response, error) {
	f.calls++
	return nil, errors.New("down")
}

func (f *failingTransport) DoWithTLS(*http.Request, string, int64, int, *tlsfingerprint.Profile) (*http.Response, error) {
	f.calls++
	return nil, errors.New("down")
}

func TestPikewayCountingTransport(t *testing.T) {
	inner, rpm := &failingTransport{}, &countedRPM{counts: map[int64]int{}}
	transport := &pikewayCountingTransport{UpstreamTransport: inner, rpm: rpm}
	send := func(method, path string) {
		_, err := transport.Do(httptest.NewRequest(method, path, nil), "", 7, 1) //nolint:bodyclose // no response
		require.Error(t, err)
	}
	send("POST", "/v1internal:streamGenerateContent?alt=sse")
	_, err := transport.DoWithTLS(httptest.NewRequest("POST", "/v1/messages?beta=true", nil), "", 7, 1, nil) //nolint:bodyclose // no response
	require.Error(t, err)
	require.Equal(t, 2, rpm.counts[7], "failed requests count")

	send("POST", "/v1/messages/count_tokens")
	send("POST", "/v1internal:fetchAvailableModels")
	send("GET", "/v1/models")
	require.Equal(t, 2, rpm.counts[7])

	rpm.err = errors.New("redis down")
	send("POST", "/v1/responses")
	require.Equal(t, 6, inner.calls, "a counter failure does not stop the request")
}
