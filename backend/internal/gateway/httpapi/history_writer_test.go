package httpapi

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/gateway/session"
)

// history_writer_test.go covers history_writer.go.

// TestObserveDeliveredHistory reports identifiers before the client gets the
// bytes, forwards the answer unchanged and then restores the writer.
func TestObserveDeliveredHistory(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	original := c.Writer
	var seen []string
	var sentBefore []int
	restore := ObserveDeliveredHistory(c, session.NewHistoryScanner(session.DeliveredItemIDs, func(ids []string) {
		seen = append(seen, ids...)
		sentBefore = append(sentBefore, recorder.Body.Len())
	}))
	const first = "data: {\"type\":\"response.output_item.done\",\"item\":{\"id\":\"msg_1\"}}\n\n"
	const second = "data: {\"type\":\"response.output_item.done\",\"item\":{\"id\":\"msg_2\"}}\n\n"
	_, err := c.Writer.Write([]byte(first))
	require.NoError(t, err)
	_, err = io.WriteString(c.Writer, second)
	require.NoError(t, err)
	require.NoError(t, http.NewResponseController(c.Writer).Flush())
	restore()

	require.Equal(t, []string{"msg_1", "msg_2"}, seen)
	require.Equal(t, []int{0, len(first)}, sentBefore)
	require.Equal(t, first+second, recorder.Body.String())
	require.True(t, recorder.Flushed)
	require.Same(t, original, c.Writer)
}
