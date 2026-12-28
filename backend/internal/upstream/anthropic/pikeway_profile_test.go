package anthropic

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

// pikeway_profile_test.go checks the profile request and that errors stay clean.

func TestFetchProfilePlan(t *testing.T) {
	status := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer tok", r.Header.Get("Authorization"))
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"account":{"email":"a@b.c"},"organization":{"organization_type":"claude_max","rate_limit_tier":"default_claude_max_20x"}}`))
	}))
	defer server.Close()
	orgType, tier, err := fetchProfilePlan(context.Background(), server.Client(), server.URL, "tok")
	require.NoError(t, err)
	require.Equal(t, "claude_max", orgType)
	require.Equal(t, "default_claude_max_20x", tier)

	status = http.StatusForbidden
	_, _, err = fetchProfilePlan(context.Background(), server.Client(), server.URL, "tok")
	require.EqualError(t, err, "oauth profile: HTTP 403")
}
