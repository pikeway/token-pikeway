package httpapi

import (
	"bufio"
	"context"
	"net"
	"sync/atomic"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
)

// client_keepalive.go sends Ping frames to an idle Responses WebSocket client.
// A client may wait minutes for the first upstream event or between turns, and
// proxies in front of the gateway close a connection that stays silent.
//
// A Ping is sent only while nothing is being written. The WebSocket library
// closes a connection whose control frame stays blocked for five seconds, which
// would cut off a slow client that is still receiving a large message.

// pongWait bounds how long one Ping waits for its answer.
const pongWait = 5 * time.Second

// idleTrackingWriter hands the WebSocket library a connection that records its writes.
type idleTrackingWriter struct {
	gin.ResponseWriter
	conn *idleTrackingConn // hijacked connection, nil before Hijack
}

// idleTrackingConn records when the last write finished and whether one is running.
type idleTrackingConn struct {
	net.Conn
	writing   atomic.Int32 // running writes
	lastWrite atomic.Int64 // Unix nanoseconds
}

// Hijack takes over the connection and routes buffered output through the tracker.
func (w *idleTrackingWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, buffer, err := w.ResponseWriter.Hijack()
	if err != nil {
		return nil, nil, err
	}
	w.conn = &idleTrackingConn{Conn: conn}
	w.conn.lastWrite.Store(time.Now().UnixNano())
	buffer.Writer.Reset(w.conn)
	return w.conn, buffer, nil
}

// Write forwards p and marks the connection busy until it returns.
func (c *idleTrackingConn) Write(p []byte) (int, error) {
	c.writing.Add(1)
	defer func() {
		c.lastWrite.Store(time.Now().UnixNano())
		c.writing.Add(-1)
	}()
	return c.Conn.Write(p)
}

// idleFor returns how long nothing has been written, or zero during a write.
func (c *idleTrackingConn) idleFor() time.Duration {
	if c.writing.Load() > 0 {
		return 0
	}
	return time.Since(time.Unix(0, c.lastWrite.Load()))
}

// keepClientAlive pings conn after every interval without output until ctx ends.
// A missing Pong is ignored: between turns the gateway may not be reading, and
// the turn's own timeouts decide when a silent client is gone.
func keepClientAlive(ctx context.Context, conn *coderws.Conn, tracker *idleTrackingConn, interval time.Duration) {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		if tracker.idleFor() >= interval {
			pingCtx, cancel := context.WithTimeout(ctx, min(interval, pongWait))
			_ = conn.Ping(pingCtx)
			cancel()
		}
		timer.Reset(max(interval-tracker.idleFor(), time.Millisecond))
	}
}
