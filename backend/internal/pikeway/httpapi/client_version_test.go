package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/pikeway"
)

// client_version_test.go verifies registered HTTP routes without importing settings persistence.

type clientVersionHTTPService struct {
	value   pikeway.ClientVersionView
	updates int
}

func (s *clientVersionHTTPService) Refresh(context.Context) error       { return nil }
func (s *clientVersionHTTPService) Snapshot() pikeway.ClientVersionView { return s.value }
func (s *clientVersionHTTPService) Update(_ context.Context, input pikeway.ClientVersionInput) (pikeway.ClientVersionView, error) {
	if input.Manual != nil && *input.Manual == "invalid" {
		return pikeway.ClientVersionView{}, pikeway.ErrClientVersion
	}
	s.updates++
	if input.Manual != nil {
		s.value.Manual = *input.Manual
		s.value.Effective = *input.Manual
	}
	if input.AutoSync != nil {
		s.value.AutoSync = *input.AutoSync
	}
	return s.value, nil
}

func TestClientVersionHTTPValidationAndReadback(t *testing.T) {
	service := &clientVersionHTTPService{value: pikeway.ClientVersionView{Synced: "2.1.400", Effective: "2.1.400", AutoSync: true}}
	h := &ClientVersionHandler{service: service}
	router := gin.New()
	RegisterClientVersionRoutes(router.Group("/api/v1/admin"), h)
	for _, op := range []string{"client_version.get", "client_version.update"} {
		require.NotNil(t, ManagementOperations[op].Output)
	}
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`{"claude_code_client_version":"invalid"}`, 400},
		{`{"claude_code_client_version":"2.1.346","claude_code_version_auto_sync_enabled":false,"claude_code_client_version_synced":"9.9.9"}`, 200},
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/client-version/claude", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, req)
		require.Equal(t, tc.status, w.Code)
	}
	require.Equal(t, 1, service.updates)
	require.Equal(t, "2.1.400", service.value.Synced)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/admin/client-version/claude", nil))
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), `"effective_version":"2.1.346"`)
	require.Contains(t, w.Body.String(), `"claude_code_version_auto_sync_enabled":false`)
}
