package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// pikeway_client_headers_test.go checks the real update entry before any settings service exists.

func TestPikewaySettingsHTTPRejectsRawUserAgentControls(t *testing.T) {
	for _, raw := range []string{"\ncodex/1.2.3", "codex/1.2.3\r", "codex/1.2.3\r\nX-Test: value", "\vcodex/1.2.3", "codex/1.2.3\x00", "codex/1.2.3\x7f"} {
		body, err := json.Marshal(map[string]string{"openai_codex_user_agent": raw})
		require.NoError(t, err)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPut, "/settings", bytes.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		(&Handler{}).UpdateSettings(c)
		require.Equal(t, http.StatusBadRequest, w.Code)
		require.Contains(t, w.Body.String(), "control characters")
	}
	for _, raw := range []string{" \tcodex/1.2.3\t ", ""} {
		w, source := runNavigationSettingsUpdate(t, map[string]any{"openai_codex_user_agent": raw})
		require.NotEqual(t, http.StatusBadRequest, w.Code)
		require.NotNil(t, source.prepared, "valid input must reach settings preparation")
	}
}
