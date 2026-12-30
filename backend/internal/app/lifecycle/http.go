package lifecycle

import (
	"context"
	"net/http"
	"time"
)

// http.go runs the HTTP listener with the default shutdown budget. Application
// serving can supply its startup-configured drain budget through the same listener
// lifecycle without changing setup-server behavior.

// Serve listens at server.Addr and runs HTTP until serving ends or ctx is
// cancelled. Listener acquisition errors return before any serving goroutine
// starts, and ErrServerClosed is treated as expected termination.
func Serve(ctx context.Context, server *http.Server) error {
	return PikewayServeWithShutdownTimeout(ctx, server, 5*time.Second) // Pikeway: share the configurable drain path.
}
