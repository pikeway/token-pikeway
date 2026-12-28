package openai

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAccountBoundHistoryRetry(t *testing.T) {
	const rejection = `{"error":{"message":"This request contains account-bound history or file references that cannot be used here"}}`
	const reasoning = `{"type":"reasoning","id":"rs_1","encrypted_content":"x"}`
	const call = `{"type":"function_call","call_id":"c","name":"f","arguments":"{}"`
	for _, tc := range []struct {
		name, body, rejection, want string
	}{
		{"removes ciphertext and IDs", `{"input":[` + reasoning + `,` + call + `,"id":"fc_1"}],"tools":[{"type":"function","name":"f","parameters":{"properties":{"file_id":{"type":"string"}}}}],"n":1.50}`, rejection,
			`{"input":[` + call + `}],"tools":[{"type":"function","name":"f","parameters":{"properties":{"file_id":{"type":"string"}}}}],"n":1.50}`},
		{"nothing encrypted", `{"input":[` + call + `,"id":"fc_1"}]}`, rejection, ""},
		{"stored response", `{"previous_response_id":"resp_1","input":[` + reasoning + `,` + call + `}]}`, rejection, ""},
		{"file reference", `{"input":[` + reasoning + `,{"role":"user","content":[{"type":"input_file","file_id":"file_1"}]}]}`, rejection, ""},
		{"item reference", `{"input":[` + reasoning + `,{"type":"item_reference","id":"msg_1"}]}`, rejection, ""},
		{"only reasoning", `{"input":[` + reasoning + `]}`, rejection, ""},
		{"quoted text", `{"input":[` + reasoning + `,` + call + `}]}`, `{"error":{"message":"Bad input: this request contains account-bound history or file references"}}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, _, changed, err := NormalizeOpenAIResponsesRejectedFieldRetryBody(http.StatusBadRequest, []byte(tc.body), []byte(tc.rejection))
			require.NoError(t, err)
			require.Equal(t, tc.want != "", changed)
			if changed {
				require.JSONEq(t, tc.want, string(got))
				_, _, again, err := NormalizeOpenAIResponsesRejectedFieldRetryBody(http.StatusBadRequest, got, []byte(tc.rejection))
				require.NoError(t, err)
				require.False(t, again)
			}
		})
	}
}
