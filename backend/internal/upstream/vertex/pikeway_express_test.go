package vertex

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// pikeway_express_test.go verifies projectless Vertex URL actions and escaping.

func TestPikewayVertexExpressURL(t *testing.T) {
	for _, action := range []string{"generateContent", "streamGenerateContent", "countTokens"} {
		target, err := BuildVertexGeminiExpressURL(" model/name ", action, action == "streamGenerateContent")
		require.NoError(t, err)
		expected := "https://aiplatform.googleapis.com/v1/publishers/google/models/model%2Fname:" + action
		if action == "streamGenerateContent" {
			expected += "?alt=sse"
		}
		require.Equal(t, expected, target)
	}
	for _, tc := range []struct{ model, action string }{{"", "generateContent"}, {"model", "delete"}, {"model", ""}} {
		_, err := BuildVertexGeminiExpressURL(tc.model, tc.action, false)
		require.Error(t, err)
	}
	// A missing project remains invalid for the SA endpoint builder.
	_, err := BuildVertexGeminiURL("", "global", "model", "generateContent", false)
	require.ErrorContains(t, err, "project_id")
}
