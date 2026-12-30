package lifecycle

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestServeShutdownBudgetClosesAnActiveStream verifies that the configured budget
// controls forced closure independently of the already cancelled serving context.
func TestServeShutdownBudgetClosesAnActiveStream(t *testing.T) {
	address := make(chan string, 1)
	finished := make(chan struct{})
	server := &http.Server{
		Addr: "127.0.0.1:0",
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer close(finished)
			_, _ = io.WriteString(w, "started")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		}),
		BaseContext: func(listener net.Listener) context.Context {
			address <- listener.Addr().String()
			return context.Background()
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	t.Cleanup(func() { _ = server.Close() })
	served := make(chan error, 1)
	const budget = 100 * time.Millisecond
	go func() { served <- PikewayServeWithShutdownTimeout(ctx, server, budget) }()
	response, err := http.Get("http://" + <-address)
	require.NoError(t, err)
	t.Cleanup(func() { _ = response.Body.Close() })
	started := time.Now()
	cancel()
	select {
	case err := <-served:
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.GreaterOrEqual(t, time.Since(started), budget)
	case <-time.After(3 * time.Second):
		t.Fatal("HTTP shutdown ignored its configured budget")
	}
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("forced close did not cancel the active request")
	}
}
