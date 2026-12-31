package vertex

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCachedContentAddresses(t *testing.T) {
	target, resource, err := CachedContentCollection("p-1", "us-central1", "gemini-3.8-flash")
	require.NoError(t, err)
	require.Equal(t, "https://us-central1-aiplatform.googleapis.com/v1/projects/p-1/locations/us-central1/cachedContents", target)
	require.Equal(t, "projects/p-1/locations/us-central1/publishers/google/models/gemini-3.8-flash", resource)
	_, _, err = CachedContentCollection("p-1", "evil.example/", "m")
	require.Error(t, err)

	target, err = CachedContentURL("projects/1/locations/global/cachedContents/9")
	require.NoError(t, err)
	require.Equal(t, "https://aiplatform.googleapis.com/v1/projects/1/locations/global/cachedContents/9", target)
	_, err = CachedContentURL("cachedContents/9")
	require.Error(t, err)
}
