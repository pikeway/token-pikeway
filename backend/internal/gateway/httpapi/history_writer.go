package httpapi

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/TokenFlux/TokenRouter/internal/gateway/session"
)

// history_writer.go shows an HTTP answer to a history scanner while it is
// written. Watching the client side covers every upstream route with one hook:
// native, passthrough, converted and buffered answers all pass this writer.

// historyWriter forwards everything to the wrapped writer after scanning it.
type historyWriter struct {
	gin.ResponseWriter
	scanner *session.HistoryScanner
}

// ObserveDeliveredHistory lets scanner see each part of the answer before the
// client does. The returned function restores the writer and must run before the
// handler returns.
func ObserveDeliveredHistory(c *gin.Context, scanner *session.HistoryScanner) func() {
	original := c.Writer
	observer := &historyWriter{ResponseWriter: original, scanner: scanner}
	c.Writer = observer
	return func() {
		if c.Writer == gin.ResponseWriter(observer) {
			c.Writer = original
		}
	}
}

// Write scans data and forwards it.
func (w *historyWriter) Write(data []byte) (int, error) {
	w.scanner.Write(data)
	return w.ResponseWriter.Write(data)
}

// WriteString scans text and forwards it.
func (w *historyWriter) WriteString(text string) (int, error) {
	w.scanner.Write([]byte(text))
	return w.ResponseWriter.WriteString(text)
}

// Unwrap exposes the wrapped writer to http.ResponseController.
func (w *historyWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
