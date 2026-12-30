package lifecycle

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"
)

// pikeway_http.go drains active HTTP requests for a bounded, configurable budget.
// Listener shutdown completes before the caller starts draining background
// dependencies; expiry forces active connections closed and preserves the error.

// PikewayServeWithShutdownTimeout waits for active HTTP requests for the supplied
// budget before forcing connections closed. Nonpositive budgets retain the
// five-second default used by setup and application fixtures.
func PikewayServeWithShutdownTimeout(ctx context.Context, server *http.Server, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	var lc net.ListenConfig
	listener, err := lc.Listen(ctx, "tcp", server.Addr)
	if err != nil {
		return err
	}
	slog.Info("Server started", "addr", server.Addr)
	defer slog.Info("Server exited")
	result := make(chan error, 1)
	go func() { result <- server.Serve(listener) }()
	select {
	case err = <-result:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		slog.Info("Shutting down server...")
		// The application context is already cancelled. Keep request draining
		// independent from it and from the later background cleanup budget.
		shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		err = server.Shutdown(shutdownCtx)
		if err != nil {
			err = errors.Join(err, server.Close())
		}
		serveErr := <-result
		if !errors.Is(serveErr, http.ErrServerClosed) {
			err = errors.Join(err, serveErr)
		}
		return err
	}
}
