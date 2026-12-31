package openai

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestInsertResponsesLeadingDeveloperGuardBytes_InsertsAfterLeadingDevelopers
// injects a guard message into an input array starting with a developer message
// followed by a user message carrying an unmodeled field. A second call detects
// the marker and returns the first output byte-for-byte unchanged.
func TestInsertResponsesLeadingDeveloperGuardBytes_InsertsAfterLeadingDevelopers(t *testing.T) {
	raw := []byte(`{` +
		`"model":"gpt-5.4",` +
		`"extra_top":9007199254740993,` +
		`"input":[` +
		`{"type":"message","role":"developer","content":"lead-dev","custom_dev":1},` +
		`{"type":"message","role":"user","content":"hello","custom_id":9007199254740993}` +
		`]` +
		`}`)

	inserted, ok := InsertResponsesLeadingDeveloperGuardBytes(raw, "<guard>\nrules\n</guard>", "<guard>", "<legacy-guard>")
	require.True(t, ok)
	insertedStr := string(inserted)
	require.Regexp(t, `"lead-dev".*"<guard>\\nrules\\n</guard>".*"hello"`, insertedStr)
	require.Contains(t, insertedStr, `"custom_id":9007199254740993`)
	require.Contains(t, insertedStr, `"extra_top":9007199254740993`)

	again, okAgain := InsertResponsesLeadingDeveloperGuardBytes(inserted, "<guard>\nrules\n</guard>", "<guard>", "<legacy-guard>")
	require.False(t, okAgain)
	require.Equal(t, inserted, again)
}

// A configuration update applies to the items after it. The guard goes behind
// leading updates and tool declarations, also when developer messages surround
// them, and never behind the first conversation item.
func TestInsertResponsesLeadingDeveloperGuardBytes_KeepsSetupItemsFirst(t *testing.T) {
	const update = `{"type":"configuration_update","reasoning":{"effort":"high"}}`
	const tools = `{"type":"additional_tools","role":"developer","tools":[]}`
	const developer = `{"type":"message","role":"developer","content":"custom"}`
	const user = `{"type":"message","role":"user","content":"hi"}`
	const guard = `{"type":"message","role":"developer","content":[{"type":"input_text","text":"guard"}]}`
	for _, setup := range []string{update, tools + "," + update, update + "," + developer, developer + "," + update} {
		out, ok := InsertResponsesLeadingDeveloperGuardBytes([]byte(`{"input":[`+setup+`,`+user+`,`+update+`]}`), "guard", "guard")
		require.True(t, ok)
		require.JSONEq(t, `{"input":[`+setup+`,`+guard+`,`+user+`,`+update+`]}`, string(out))
	}
}
