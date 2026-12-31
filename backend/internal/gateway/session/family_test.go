package session

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestSessionInfoFamily checks which names link a session to its tree. Names
// carry the tenant, a session is never its own ancestor, and an inferred
// session leaves no name because no child can declare it.
func TestSessionInfoFamily(t *testing.T) {
	const key = "7"
	hint := func(id string) string { return "key:7|" + id }
	for name, test := range map[string]struct {
		header         map[string]string
		body           string
		meta           map[string]string
		own, ancestors []string
	}{
		"parent and root": {
			body: `{"session_id":"s","parent_session_id":"p","root_session_id":"r"}`, meta: map[string]string{MetaAPIKeyID: key},
			own: []string{hint("s")}, ancestors: []string{hint("p"), hint("r")},
		},
		"codex child thread": {
			header: map[string]string{"Session-Id": "s", "Thread-Id": "t", "X-Codex-Parent-Thread-Id": "p"}, meta: map[string]string{MetaAPIKeyID: key},
			own: []string{hint("s"), hint("t")}, ancestors: []string{hint("p")},
		},
		"no parent": {
			body: `{"session_id":"s"}`, meta: map[string]string{MetaAPIKeyID: key}, own: []string{hint("s")},
		},
		"no tenant": {body: `{"session_id":"s","parent_session_id":"p"}`},
		"inferred": {
			body: `{"parent_session_id":"p","messages":[{"role":"user","content":"hello"}]}`, meta: map[string]string{MetaAPIKeyID: key},
			ancestors: []string{hint("p")},
		},
	} {
		t.Run(name, func(t *testing.T) {
			header := http.Header{}
			for field, value := range test.header {
				header.Set(field, value)
			}
			own, ancestors := ExtractSessionInfo(header, []byte(test.body), test.meta).Family()
			require.Equal(t, test.own, own)
			require.Equal(t, test.ancestors, ancestors)
		})
	}
}
