package upstream

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestMarkLocalTokenCount separates a tokenizer result from the placeholder
// used when nothing could count the request.
func TestMarkLocalTokenCount(t *testing.T) {
	header := http.Header{}
	MarkLocalTokenCount(header, true)
	require.Equal(t, TokenCountEstimated, header.Get(TokenCountSourceHeader))
	MarkLocalTokenCount(header, false)
	require.Equal(t, TokenCountMinimum, header.Get(TokenCountSourceHeader))
}
