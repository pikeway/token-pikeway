package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// TestAbortGoogleError checks that an authentication failure has the error shape
// of the called API: Interactions clients expect a string code.
func TestAbortGoogleError(t *testing.T) {
	const text = `{"error":{"code":"authentication","message":"Invalid API key"}}`
	for path, want := range map[string]string{
		"/v1beta/models/gemini-2.5-pro:generateContent": `{"error":{"code":401,"message":"Invalid API key","status":"UNAUTHENTICATED"}}`,
		"/v1beta/interactions":                          text,
		"/v1beta/interactions/v1_a/cancel":              text,
	} {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, path, nil)
		AbortGoogleError(c, http.StatusUnauthorized, "Invalid API key")
		require.True(t, c.IsAborted())
		require.Equal(t, http.StatusUnauthorized, recorder.Code)
		require.JSONEq(t, want, recorder.Body.String())
	}
}
