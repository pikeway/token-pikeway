package google

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestVertexLocations checks the host of each location kind and the global fallback
// for a model that a multi-region does not serve.
func TestVertexLocations(t *testing.T) {
	require.Equal(t, "aiplatform.googleapis.com", VertexAPIHost("global"))
	require.Equal(t, "aiplatform.eu.rep.googleapis.com", VertexAPIHost("eu"))
	require.Equal(t, "us-central1-aiplatform.googleapis.com", VertexAPIHost("us-central1"))

	require.Equal(t, "us", VertexGeminiLocation("us", "gemini-3.7-flash"))
	require.Equal(t, "global", VertexGeminiLocation("us", "gemini-2.5-pro"))
	require.Equal(t, "us-central1", VertexGeminiLocation("us-central1", "gemini-2.5-pro"))
}

// TestServiceAccountTokenErrorAccountNotFound separates a deleted service account
// from invalid_grant causes that can be temporary.
func TestServiceAccountTokenErrorAccountNotFound(t *testing.T) {
	gone := ServiceAccountTokenError{StatusCode: 400, Code: "invalid_grant", Description: "Invalid grant: account not found"}
	require.True(t, gone.AccountNotFound())
	skew := ServiceAccountTokenError{StatusCode: 400, Code: "invalid_grant", Description: "Invalid JWT: Token must be a short-lived token"}
	require.False(t, skew.AccountNotFound())
}
