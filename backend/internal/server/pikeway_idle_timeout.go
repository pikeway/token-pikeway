package server

import (
	"bufio"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"time"
)

// pikeway_idle_timeout.go bounds single body reads and response writes.
// Generation streams and large uploads may take any total time, so the shared
// listener has no ReadTimeout or WriteTimeout. A client that stalls would then hold
// its request, the provider slot and the buffered data forever. The handlers here
// set a connection deadline for each read or write and clear it afterwards, so time
// spent waiting for the upstream or inside the handler is never counted.

// withRequestBodyIdleTimeout fails a body read that receives no bytes for timeout.
// Every read starts a new deadline, so slow uploads that progress are not cut off.
func withRequestBodyIdleTimeout(next http.Handler, timeout time.Duration) http.Handler {
	if timeout <= 0 {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body == nil || r.Body == http.NoBody {
			next.ServeHTTP(w, r)
			return
		}
		body := &idleTimeoutBody{ReadCloser: r.Body, controller: http.NewResponseController(w), timeout: timeout, http1: r.ProtoMajor == 1}
		if body.http1 {
			body.arm()
		}
		// Copy the request like http.MaxBytesHandler, because net/http inspects the
		// original body to decide whether the connection can be reused.
		request := *r
		request.Body = body
		next.ServeHTTP(w, &request)
	})
}

// idleTimeoutBody renews the read deadline of its connection or stream around
// every read.
//
// An HTTP/2 stream deadline fires without a pending read, so it exists only during
// one. An HTTP/1 deadline affects reads alone and stays while the body is
// unfinished, because net/http drains an unread body itself before it sends an
// early response and must not wait for a stalled client there.
type idleTimeoutBody struct {
	io.ReadCloser
	controller *http.ResponseController // deadline access of the original writer
	timeout    time.Duration            // longest wait for new bytes
	http1      bool                     // deadline stays set between reads
	expired    error                    // sticky timeout for later readers
}

// arm starts a new deadline and reports whether the writer supports one.
func (b *idleTimeoutBody) arm() bool {
	return b.controller.SetReadDeadline(time.Now().Add(b.timeout)) == nil
}

// Read waits at most timeout for new bytes. After a timeout the expired deadline
// stays, so the server closes the connection instead of draining the body.
func (b *idleTimeoutBody) Read(p []byte) (int, error) {
	if b.expired != nil {
		return 0, b.expired
	}
	if len(p) == 0 || !b.arm() {
		return b.ReadCloser.Read(p)
	}
	n, err := b.ReadCloser.Read(p)
	switch {
	case errors.Is(err, os.ErrDeadlineExceeded):
		b.expired = err
	case err == nil && b.http1:
		b.arm()
	default:
		// After EOF net/http reads in the background to notice a disconnect, and
		// that read must not inherit a deadline.
		_ = b.controller.SetReadDeadline(time.Time{})
	}
	return n, err
}

// withResponseWriteTimeout ends a response when one write or flush is not accepted
// for timeout. A failed write also cancels the request context through net/http.
func withResponseWriteTimeout(next http.Handler, timeout time.Duration) http.Handler {
	if timeout <= 0 {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writer := &writeTimeoutWriter{ResponseWriter: w, controller: http.NewResponseController(w), timeout: timeout}
		// A kept-alive connection still has the deadline of its previous response,
		// which must not reach the interim "100 Continue" answer.
		writer.clear()
		next.ServeHTTP(writer, r)
		// net/http flushes the rest of the response after the handler returns.
		if !writer.hijacked {
			writer.arm()
		}
	})
}

// writeTimeoutWriter sets a write deadline around every blocking writer method.
// It keeps the optional interfaces that Gin and WebSocket upgrades expect.
type writeTimeoutWriter struct {
	http.ResponseWriter
	controller *http.ResponseController // deadline access of the original writer
	timeout    time.Duration            // longest wait for one write
	hijacked   bool                     // connection belongs to a WebSocket handler
}

func (w *writeTimeoutWriter) arm()   { _ = w.controller.SetWriteDeadline(time.Now().Add(w.timeout)) }
func (w *writeTimeoutWriter) clear() { _ = w.controller.SetWriteDeadline(time.Time{}) }

// Unwrap lets http.ResponseController reach the original writer.
func (w *writeTimeoutWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *writeTimeoutWriter) Write(p []byte) (int, error) {
	w.arm()
	defer w.clear()
	return w.ResponseWriter.Write(p)
}

// WriteString keeps the string fast path of the original writer.
func (w *writeTimeoutWriter) WriteString(s string) (int, error) {
	w.arm()
	defer w.clear()
	return io.WriteString(w.ResponseWriter, s)
}

func (w *writeTimeoutWriter) WriteHeader(status int) {
	w.arm()
	defer w.clear()
	w.ResponseWriter.WriteHeader(status)
}

// FlushError bounds the flush, which is where a full client window blocks.
func (w *writeTimeoutWriter) FlushError() error {
	w.arm()
	defer w.clear()
	return w.controller.Flush()
}

func (w *writeTimeoutWriter) Flush() { _ = w.FlushError() }

// Hijack hands the connection over; its new owner sets its own deadlines.
func (w *writeTimeoutWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, buffer, err := w.controller.Hijack()
	w.hijacked = err == nil
	return conn, buffer, err
}

// CloseNotify satisfies the legacy interface that Gin asserts on its writer.
func (w *writeTimeoutWriter) CloseNotify() <-chan bool {
	if notifier, ok := w.ResponseWriter.(http.CloseNotifier); ok { //nolint:staticcheck // Gin still asserts CloseNotifier.
		return notifier.CloseNotify()
	}
	return make(chan bool)
}
