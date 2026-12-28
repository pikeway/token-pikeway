package server

import (
	"bufio"
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/http2"
)

// newIdleServer serves handler on POST / with one-second read and write limits.
func newIdleServer(t *testing.T, handler gin.HandlerFunc) string {
	t.Helper()
	router := gin.New()
	router.POST("/", handler)
	addr, stop := serveIngressTestServer(t, ProvideHTTPServer(Options{
		RequestBodyIdleTimeout: 1, ResponseWriteTimeout: 1, MaxRequestBodySize: 1 << 20, H2C: H2COptions{Enabled: true, MaxConcurrentStreams: 5},
	}, router))
	t.Cleanup(stop)
	return addr
}

// dialRaw opens a TCP connection and sends raw HTTP/1 text.
func dialRaw(t *testing.T, addr, text string) net.Conn {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, time.Second)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(15*time.Second)))
	_, err = io.WriteString(conn, text)
	require.NoError(t, err)
	return conn
}

// TestStalledUploadTimesOut sends half a body and waits. The read fails with a
// deadline error, also for a second reader, and the response still arrives.
func TestStalledUploadTimesOut(t *testing.T) {
	addr := newIdleServer(t, func(c *gin.Context) {
		_, first := io.ReadAll(c.Request.Body)
		_, second := io.ReadAll(c.Request.Body)
		if os.IsTimeout(first) && os.IsTimeout(second) {
			c.Status(http.StatusRequestTimeout)
		}
	})
	conn := dialRaw(t, addr, "POST / HTTP/1.1\r\nHost: test\r\nContent-Length: 10\r\n\r\nhalf")
	response, err := http.ReadResponse(bufio.NewReader(conn), nil)
	require.NoError(t, err)
	defer func() { _ = response.Body.Close() }()
	require.Equal(t, http.StatusRequestTimeout, response.StatusCode)
}

// TestSlowUploadAndLongThinkingAreAllowed sends a body in pieces for longer than the
// limit, and the handler then works longer than both limits. The request context
// stays valid, and the kept-alive connection serves another request.
func TestSlowUploadAndLongThinkingAreAllowed(t *testing.T) {
	addr := newIdleServer(t, func(c *gin.Context) {
		body, err := io.ReadAll(c.Request.Body)
		time.Sleep(1300 * time.Millisecond)
		if err != nil || c.Request.Context().Err() != nil {
			c.Status(http.StatusInternalServerError)
			return
		}
		c.String(http.StatusOK, string(body))
		c.Writer.Flush()
	})
	conn := dialRaw(t, addr, "")
	reader := bufio.NewReader(conn)
	for range 2 {
		_, err := io.WriteString(conn, "POST / HTTP/1.1\r\nHost: test\r\nExpect: 100-continue\r\nContent-Length: 3\r\n\r\n")
		require.NoError(t, err)
		status, err := reader.ReadString('\n')
		require.NoError(t, err)
		require.Contains(t, status, "100 Continue")
		_, err = reader.ReadString('\n')
		require.NoError(t, err)
		for _, piece := range []string{"a", "b", "c"} {
			time.Sleep(500 * time.Millisecond)
			_, err := io.WriteString(conn, piece)
			require.NoError(t, err)
		}
		response, err := http.ReadResponse(reader, nil)
		require.NoError(t, err)
		body, err := io.ReadAll(response.Body)
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, response.StatusCode)
		require.Equal(t, "abc", string(body))
		time.Sleep(1100 * time.Millisecond)
	}
}

// TestUnreadResponseIsAborted streams to a client that never reads. The write fails
// and cancels the request instead of blocking forever.
func TestUnreadResponseIsAborted(t *testing.T) {
	done := make(chan error, 1)
	addr := newIdleServer(t, func(c *gin.Context) {
		block := strings.Repeat("x", 1<<20)
		var err error
		for i := 0; i < 64 && err == nil; i++ {
			_, err = c.Writer.WriteString(block)
		}
		done <- context.Cause(c.Request.Context())
	})
	dialRaw(t, addr, "POST / HTTP/1.1\r\nHost: test\r\nContent-Length: 0\r\n\r\n")
	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(10 * time.Second):
		t.Fatal("write to a stalled client did not end")
	}
}

// TestStalledHTTP2UploadTimesOut repeats the stalled upload on a cleartext HTTP/2
// stream, where the deadline belongs to the stream.
func TestStalledHTTP2UploadTimesOut(t *testing.T) {
	failed := make(chan error, 1)
	addr := newIdleServer(t, func(c *gin.Context) {
		_, err := io.ReadAll(c.Request.Body)
		failed <- err
		c.Status(http.StatusRequestTimeout)
	})
	transport := &http2.Transport{AllowHTTP: true, DialTLSContext: func(ctx context.Context, network, addr string, _ *tls.Config) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, network, addr)
	}}
	t.Cleanup(transport.CloseIdleConnections)
	reader, writer := io.Pipe()
	t.Cleanup(func() { _ = writer.Close() })
	go func() { _, _ = io.WriteString(writer, "half") }()
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+addr+"/", reader)
	require.NoError(t, err)
	go func() {
		if response, err := transport.RoundTrip(request); err == nil {
			_ = response.Body.Close()
		}
	}()
	select {
	case err := <-failed:
		require.ErrorIs(t, err, os.ErrDeadlineExceeded)
	case <-time.After(10 * time.Second):
		t.Fatal("stalled HTTP/2 upload did not end")
	}
}
