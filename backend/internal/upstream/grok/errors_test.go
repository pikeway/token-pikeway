package grok

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestFlatErrorBody reads xAI's top-level code and string error, keeps nested
// fields first, and never returns an unknown object as a message.
func TestFlatErrorBody(t *testing.T) {
	for _, tt := range []struct{ body, message, code string }{
		{`{"code":"invalid-argument","error":"Unsupported aspect ratio"}`, "Unsupported aspect ratio", "invalid-argument"},
		{`{"code":"outer","error":{"code":"inner","message":"nested"}}`, "nested", "inner"},
		{`{"code":400,"error":{"private":"value"}}`, "", "400"},
		{`{"message":"top"}`, "top", ""},
	} {
		require.Equal(t, tt.message, ErrorMessage([]byte(tt.body)), tt.body)
		require.Equal(t, tt.code, ErrorCode([]byte(tt.body)), tt.body)
	}
}
