package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// TestAbortGoogleError checks that an authentication failure has the error shape
// of the called API: Interactions clients expect a string code.
func TestAbortGoogleError(t *testing.T) {
	for path, want := range map[string]string{
		"/v1beta/models/gemini-2.5-pro:generateContent": `401`,
		"/v1beta/interactions":                          `"authentication"`,
		"/v1beta/interactions/v1_a/cancel":              `"authentication"`,
	} {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, path, nil)
		AbortGoogleError(c, http.StatusUnauthorized, "Invalid API key")
		require.True(t, c.IsAborted())
		require.Equal(t, http.StatusUnauthorized, recorder.Code)
		require.Equal(t, want, gjson.Get(recorder.Body.String(), "error.code").Raw)
		require.Equal(t, "Invalid API key", gjson.Get(recorder.Body.String(), "error.message").String())
	}
}
