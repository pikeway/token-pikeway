package httpapi

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// TestRestoreClientInstructions replaces the gateway's instructions in objects
// and events, and touches nothing else.
func TestRestoreClientInstructions(t *testing.T) {
	restore := func(request, payload string) string {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		if request != "" {
			RememberClientInstructions(c, []byte(request))
		}
		return string(RestoreClientInstructions(c, []byte(payload)))
	}
	const echo = `{"type":"response.created","response":{"id":"r","instructions":"gateway"}}`
	require.Equal(t, `{"type":"response.created","response":{"id":"r","instructions":null}}`, restore(`{}`, echo))
	require.Equal(t, `{"type":"response.created","response":{"id":"r","instructions":""}}`, restore(`{"instructions":""}`, echo))
	require.Equal(t, `{"id":"r","instructions":["a","b"]}`, restore("{\"instructions\":[\"a\",\n \"b\"]}", `{"id":"r","instructions":"gateway"}`))
	for _, unchanged := range []string{`{"id":"r"}`, `{"instructions":"a"}`, `{"type":"response.output_text.delta","delta":"\"instructions\""}`} {
		require.Equal(t, unchanged, restore(`{"instructions":"a"}`, unchanged))
	}
	require.Equal(t, echo, restore("", echo))
}
