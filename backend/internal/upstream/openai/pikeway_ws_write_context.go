package openai

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// pikeway_ws_write_context.go releases request values retained by an idle
// coder connection after writing while preserving cancellation during the write.

type pikewayWSWriteContext struct {
	request atomic.Pointer[context.Context]
}

func (c *pikewayWSWriteContext) current() context.Context {
	if value := c.request.Load(); value != nil {
		return *value
	}
	return context.Background()
}

func (c *pikewayWSWriteContext) Deadline() (time.Time, bool) { return c.current().Deadline() }
func (c *pikewayWSWriteContext) Done() <-chan struct{}       { return c.current().Done() }
func (c *pikewayWSWriteContext) Err() error                  { return c.current().Err() }
func (c *pikewayWSWriteContext) Value(key any) any           { return c.current().Value(key) }

func pikewayWriteWSJSON(ctx context.Context, conn *websocket.Conn, value any) error {
	writeContext := &pikewayWSWriteContext{}
	writeContext.request.Store(&ctx)
	defer writeContext.request.Store(nil)
	return wsjson.Write(writeContext, conn, value)
}
