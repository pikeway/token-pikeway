package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/ops"
)

// pikeway_provider_errors_test.go checks registered read-only metadata, bounded
// inputs and disabled-monitoring nulls through the actual HTTP envelope.
func TestPikewayProviderErrorsHTTP(t *testing.T) {
	op := ManagementOperations["ops.pikeway_provider_errors.query"]
	require.Same(t, pikewayProviderErrorsOperation, op)
	require.True(t, op.ReadOnly)
	require.NotNil(t, op.Output)
	router := gin.New()
	handler := NewOpsHandler(ops.NewOpsService(nil, nil, &ops.Options{}, nil, nil, nil, nil, nil))
	registerPikewayProviderErrorRoutes(router.Group("/api/v1/admin/ops"), handler)
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`{"provider_ids":[7],"days":2}`, 200},
		{`{"provider_ids":[],"days":1}`, 400},
		{`{"provider_ids":[0],"days":1}`, 400},
		{`{"provider_ids":[7],"days":91}`, 400},
	} {
		request := httptest.NewRequest(http.MethodPost, op.Path, strings.NewReader(tc.body))
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		require.Equal(t, tc.status, recorder.Code)
		if tc.status == 200 {
			require.Contains(t, recorder.Body.String(), `"monitoring_disabled"`)
			require.Contains(t, recorder.Body.String(), `"today_failed_attempts":null`)
			require.Contains(t, recorder.Body.String(), `"failed_attempts":null`)
		}
	}
}
