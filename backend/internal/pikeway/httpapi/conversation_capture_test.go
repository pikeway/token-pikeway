package httpapi

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/pikeway"
)

type captureStore struct {
	pikeway.ConversationStore
	entries []*pikeway.ConversationEntry
}

func (s *captureStore) Save(_ context.Context, e *pikeway.ConversationEntry) error {
	s.entries = append(s.entries, e)
	return nil
}

func (s *captureStore) DeleteBefore(context.Context, time.Time) (int64, error) { return 0, nil }

func (s *captureStore) Usage(context.Context) (pikeway.ConversationUsage, error) {
	return pikeway.ConversationUsage{}, nil
}

type captureSettings map[string]string

func (s captureSettings) GetMultiple(context.Context, []string) (map[string]string, error) {
	return s, nil
}

func (s captureSettings) Set(_ context.Context, key, value string) error {
	s[key] = value
	return nil
}

func TestConversationMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	store := &captureStore{}
	log := pikeway.NewConversationLog(store, captureSettings{})
	r := gin.New()
	r.Use(ConversationMiddleware(log, func(c *gin.Context) int64 { return c.GetInt64("provider") }, func(c *gin.Context) { c.Next() }))
	r.POST("/v1/messages", func(c *gin.Context) {
		// Even rewrites before body capture must not change the header snapshot.
		c.Request.Header["X-Session-Id"][0] = "rewritten"
		c.Request.Header.Set("X-Upstream-Only", "injected")
		body := []byte(`{"a":1}`)
		CaptureConversation(c, CapturedRequest{RequestID: "r", UserID: 2, APIKeyID: 3, GroupID: 7, Protocol: "p", Model: "m", Body: body})
		body[0] = 'X' // a later rewrite must not reach the log
		c.Set("provider", int64(4))
		c.Writer.WriteHeader(http.StatusTeapot)
		_, _ = c.Writer.Write([]byte("one "))
		c.Writer.Flush()
		_, _ = c.Writer.WriteString("two")
	})
	r.POST("/other", func(c *gin.Context) { c.String(200, "x") })
	send := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "http://gateway.test"+path, nil)
		req.Header.Set("X-Session-Id", "original")
		req.Header["X-Custom"] = []string{"first", "second"}
		req.Header.Set("Authorization", "Bearer sk-0123456789abcdefWXYZ")
		req.Header.Set("Cookie", "a=b")
		r.ServeHTTP(rec, req)
		return rec
	}

	require.Equal(t, "one two", send("/v1/messages").Body.String()) // switched off
	require.NoError(t, log.SaveSettings(t.Context(), pikeway.ConversationSettings{Enabled: true, RetentionDays: 1, MaxGB: 1}))
	rec := send("/v1/messages")
	require.Equal(t, "one two", rec.Body.String())
	require.Equal(t, http.StatusTeapot, rec.Code)
	send("/other") // nothing captured, nothing recorded
	require.NoError(t, log.Start(t.Context()))
	require.NoError(t, log.Stop(t.Context()))

	require.Len(t, store.entries, 1)
	e := store.entries[0]
	require.Equal(t, `{"a":1}`, string(e.Request))
	require.Equal(t, "one two", string(e.Response))
	require.Equal(t, []int64{2, 3, 7, 4}, []int64{e.UserID, e.APIKeyID, e.GroupID, e.ProviderID})
	require.Equal(t, http.StatusTeapot, e.Status)
	require.Equal(t, "/v1/messages", e.Path)
	require.JSONEq(t, `{"Host":["gateway.test"],"X-Session-Id":["original"],"X-Custom":["first","second"],
		"Authorization":["***WXYZ"],"Cookie":["***"]}`, e.RequestHeaders)
}

func TestConversationHeadersKeepPromotedFields(t *testing.T) {
	r, err := http.ReadRequest(bufio.NewReader(strings.NewReader("POST /v1/messages HTTP/1.1\r\n" +
		"Host: gateway.test\r\nTransfer-Encoding: chunked\r\nTrailer: X-Checksum, X-Digest\r\n" +
		"X-Custom: first\r\nX-Custom: second\r\n\r\n0\r\n\r\n")))
	require.NoError(t, err)
	defer func() { _ = r.Body.Close() }()
	require.JSONEq(t, `{"Host":["gateway.test"],"Transfer-Encoding":["chunked"],
		"Trailer":["X-Checksum, X-Digest"],"X-Custom":["first","second"]}`, conversationHeaders(r))
	require.NotContains(t, r.Header, "Host") // the request itself is unchanged
}
