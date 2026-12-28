package openai

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// TestAlphaSearchNeedsCompletedResponse accepts only a completed stream, since
// the caller bills every accepted one as a search.
func TestAlphaSearchNeedsCompletedResponse(t *testing.T) {
	const delta = "data: {\"type\":\"response.output_text.delta\",\"delta\":\"partial\"}\n\n"
	for _, end := range []string{
		"",
		"data: {\"type\":\"error\",\"message\":\"no\"}\n\n",
		"data: {\"type\":\"response.failed\",\"response\":{\"status\":\"failed\"}}\n\n",
		"data: {\"type\":\"response.incomplete\",\"response\":{\"status\":\"incomplete\"}}\n\n",
		"data: {\"type\":\"response.completed\"}\n\n",
		"data: {\"type\":\"response.completed\",\"response\":{\"status\":\"failed\"}}\n\n",
	} {
		_, err := OpenAIAlphaSearchResponseFromResponsesSSE([]byte(delta + end))
		require.Error(t, err, end)
	}
	body, err := OpenAIAlphaSearchResponseFromResponsesSSE([]byte(delta + "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n"))
	require.NoError(t, err)
	require.Equal(t, "partial", gjson.GetBytes(body, "output").String())
}
