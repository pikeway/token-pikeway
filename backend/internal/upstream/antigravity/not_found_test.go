package antigravity

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIsTransientNotFound(t *testing.T) {
	const message = `"message":"Requested entity was not found."`
	for name, tc := range map[string]struct {
		status int
		body   string
		want   bool
	}{
		"generic":          {404, `{"error":{"code":404,` + message + `,"status":"NOT_FOUND"}}`, true},
		"array":            {404, `[{"error":{"code":404,` + message + `,"status":"NOT_FOUND"}}]`, true},
		"wrapped_rpc_code": {502, `{"response":{"error":{"code":5,` + message + `}}}`, true},
		"standard_reason":  {404, `{"error":{` + message + `,"errors":[{"reason":"notFound"}]}}`, true},
		"stated_reason":    {404, `{"error":{"code":404,` + message + `,"details":[{"reason":"SERVICE_DISABLED"}]}}`, false},
		"model_named":      {404, `{"error":{"code":404,"message":"Model gemini-x was not found."}}`, false},
		"other_code":       {502, `{"error":{"code":503,` + message + `}}`, false},
		"other_status":     {404, `{"error":{"code":404,` + message + `,"status":"PERMISSION_DENIED"}}`, false},
		"typed":            {404, `{"error":{"type":"not_found_error",` + message + `}}`, false},
		"no_code":          {502, `{"error":{` + message + `}}`, false},
		"not_json":         {404, `not found`, false},
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, tc.want, IsTransientNotFound(tc.status, []byte(tc.body)))
		})
	}
}
