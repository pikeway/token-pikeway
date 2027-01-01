package session

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
)

// resource_reference_test.go covers resource_reference.go against the owner
// store that history_reference_test.go prepares.

// resourceAuthorization is one request checked for user 7, who received the
// resources named *_own. Its group shares vs_shared and files/shared.
type resourceAuthorization struct {
	name  string
	body  string
	want  string // forwarded body; empty for an unchanged one
	label string // denied field
}

// newResourceOwners returns owners with the records resourceAuthorization
// expects.
func newResourceOwners(t *testing.T) (*HistoryOwners, HistoryCaller) {
	t.Helper()
	owners, caller := newHistoryOwners(t)
	require.NoError(t, owners.Record(t.Context(), caller, []string{"file_own", "cntr_own", "audio_own", "files/own"}))
	caller.Shared = []string{"vs_shared", "https://generativelanguage.googleapis.com/v1beta/files/shared"}
	return owners, caller
}

// TestAuthorizeResources checks every place that names an upstream resource.
func TestAuthorizeResources(t *testing.T) {
	const gemini = "https://generativelanguage.googleapis.com/v1beta/files/"
	for _, tc := range []resourceAuthorization{
		// Resources that belong to the caller or to the whole group.
		{name: "owned file", body: `{"input":[{"content":[{"type":"input_file","file_id":"file_own"}]}]}`},
		{name: "owned container", body: `{"tools":[{"type":"code_interpreter","container":"cntr_own"}]}`},
		{name: "owned container object", body: `{"container":{"id":"cntr_own"}}`},
		{name: "owned audio", body: `{"messages":[{"role":"assistant","audio":{"id":"audio_own"}}]}`},
		{name: "owned file address", body: `{"contents":[{"parts":[{"fileData":{"fileUri":"` + gemini + `own"}}]}]}`},
		{name: "shared vector store", body: `{"tools":[{"type":"file_search","vector_store_ids":["vs_shared"]}]}`},
		{name: "shared file address", body: `{"contents":[{"parts":[{"fileData":{"fileUri":"` + gemini + `shared"}}]}]}`},

		// Values that name nothing stored in an account.
		{name: "empty fields", body: `{"container":null,"input":[{"file_id":null},{"file_id":""}],"tools":[{"vector_store_ids":[]}]}`},
		{name: "new container", body: `{"tools":[{"type":"code_interpreter","container":{"type":"auto","file_ids":[]}}]}`},
		{name: "public addresses", body: `{"input":[{"image_url":"https://example.com/files/a.png"},{"image_url":{"url":"data:image/png;base64,AAAA"}}]}`},
		{name: "prompt text", body: `{"prompt":"file_id"}`},
		{name: "audio options", body: `{"audio":{"voice":"alloy","format":"mp3"}}`},
		{name: "built-in skills", body: `{"container":{"skills":[{"type":"anthropic","skill_id":"pptx"}]},"tools":[{"skills":[{"type":"skill_reference","skill_id":"openai-spreadsheets"}]}]}`},
		{name: "tool schema", body: `{"tools":[{"type":"function","parameters":{"properties":{"file_id":{"type":"string"}},"required":["file_id"]}}]}`},
		{name: "function declaration", body: `{"tools":[{"functionDeclarations":[{"parameters":{"properties":{"file_id":{}}},"response":{"properties":{"file_id":{}}}}]}]}`},
		{name: "tool arguments", body: `{"messages":[{"content":[{"type":"tool_use","input":{"file_id":"file_other"}}]}]}`},
		{name: "function call", body: `{"contents":[{"parts":[{"functionCall":{"args":{"file_id":"file_other"}}},{"functionResponse":{"response":{"file_id":"file_other"}}}]}]}`},
		{name: "text about a file", body: `{"input":"files/readme.md and \"file_id\": \"file_other\""}`},

		// Resources of somebody else.
		{name: "file in a message", body: `{"input":[{"content":[{"type":"input_image","file_id":"file_other"}]}]}`, label: "file_id"},
		{name: "file in a tool output", body: `{"input":[{"type":"function_call_output","output":[{"type":"input_file","file_id":"file_other"}]}]}`, label: "file_id"},
		{name: "file source", body: `{"messages":[{"content":[{"type":"tool_result","content":[{"type":"document","source":{"type":"file","file_id":"file_other"}}]}]}]}`, label: "file_id"},
		{name: "upload into a container", body: `{"messages":[{"content":[{"type":"container_upload","file_id":"file_other"}]}]}`, label: "file_id"},
		{name: "image mask", body: `{"tools":[{"type":"image_generation","input_image_mask":{"file_id":"file_other"}}]}`, label: "file_id"},
		{name: "files of a new container", body: `{"tools":[{"container":{"type":"auto","file_ids":["file_own","file_other"]}}]}`, label: "file_ids"},
		{name: "container", body: `{"container":"cntr_other"}`, label: "container"},
		{name: "container object", body: `{"container":{"id":"cntr_other","skills":[]}}`, label: "container"},
		{name: "container of a shell", body: `{"tools":[{"type":"shell","environment":{"type":"container_reference","container_id":"cntr_other"}}]}`, label: "container_id"},
		{name: "vector store", body: `{"tools":[{"type":"file_search","vector_store_ids":["vs_shared","vs_other"]}]}`, label: "vector_store_ids"},
		{name: "vector store of a nested tool", body: `{"input":[{"type":"additional_tools","tools":[{"type":"namespace","tools":[{"vector_store_ids":["vs_other"]}]}]}]}`, label: "vector_store_ids"},
		{name: "collection", body: `{"tools":[{"collection_ids":["collection_other"]}]}`, label: "collection_ids"},
		{name: "file search store", body: `{"tools":[{"fileSearch":{"fileSearchStoreNames":["fileSearchStores/other"]}}]}`, label: "fileSearchStoreNames"},
		{name: "file search store in snake case", body: `{"tools":[{"file_search":{"file_search_store_names":["fileSearchStores/other"]}}]}`, label: "fileSearchStoreNames"},
		{name: "uploaded skill", body: `{"container":{"skills":[{"type":"custom","skill_id":"skill_other"}]}}`, label: "skill_id"},
		{name: "stored prompt", body: `{"prompt":{"id":"pmpt_other"}}`, label: "prompt"},
		{name: "file in a prompt variable", body: `{"prompt":{"variables":{"doc":{"type":"input_file","file_id":"file_other"}}}}`, label: "file_id"},
		{name: "audio", body: `{"messages":[{"role":"assistant","audio":{"id":"audio_other"}}]}`, label: "audio"},
		{name: "custom voice", body: `{"audio":{"voice":{"id":"voice_other"}}}`, label: "voice"},
		{name: "file address", body: `{"contents":[{"parts":[{"fileData":{"fileUri":"` + gemini + `other"}}]}]}`, label: "file URI"},
		{name: "file address in another case", body: `{"input":[{"image_url":"HTTPS://GenerativeLanguage.googleapis.com/v1beta/files/other"}]}`, label: "file URI"},
		{name: "escaped file address", body: `{"input":[{"image_url":"https:\/\/generativelanguage.googleapis.com\/v1beta\/files\/other"}]}`, label: "file URI"},
		{name: "relative file address", body: `{"input":[{"image_url":{"url":" files/other"}}]}`, label: "file URI"},
		{name: "file address in a list", body: `{"images":["files/other"]}`, label: "file URI"},
		{name: "Moonshot file", body: `{"messages":[{"content":[{"type":"video_url","video_url":{"url":"ms://other"}}]}]}`, label: "file URI"},
		{name: "another spelling", body: `{"input":[{"source":{"File_ID":"file_other"}}]}`, label: "file_id"},
		{name: "escaped field", body: `{"input":[{"file_id":"file_other"}]}`, label: "file_id"},
		{name: "unexpected shape", body: `{"container":["cntr_own"]}`, label: "container"},
		{name: "input called a tool argument", body: `{"type":"tool_use","input":[{"file_id":"file_other"}]}`, label: "file_id"},

		// Descriptions in replayed answers.
		{
			name: "replayed citations",
			body: `{"input":[{"content":[{"text":"x","annotations":[{"type":"file_citation","file_id":"file_other"},{"type":"container_file_citation","container_id":"cntr_own","file_id":"file_own"}]}]}]}`,
			want: `{"input":[{"content":[{"text":"x","annotations":[{"type":"container_file_citation","container_id":"cntr_own","file_id":"file_own"}]}]}]}`,
		},
		{
			name: "replayed search",
			body: `{"input":[{"type":"file_search_call","results":[{"file_id":"file_other","text":"found"}]}]}`,
			want: `{"input":[{"type":"file_search_call","results":[{"text":"found"}]}]}`,
		},
		{
			name: "replayed code execution",
			body: `{"messages":[{"content":[{"type":"bash_code_execution_tool_result","content":{"stdout":"x","content":[{"type":"bash_code_execution_output","file_id":"file_other"}]}}]}]}`,
			want: `{"messages":[{"content":[{"type":"bash_code_execution_tool_result","content":{"stdout":"x","content":[]}}]}]}`,
		},
		{
			name: "replayed interpreter call",
			body: `{"input":[{"type":"code_interpreter_call","container_id":"cntr_other","code":"1"},{"type":"shell_call","environment":{"container_id":"cntr_other"}}]}`,
			want: `{"input":[{"type":"code_interpreter_call","container_id":"cntr_unavailable","code":"1"},{"type":"shell_call","environment":{"container_id":"cntr_unavailable"}}]}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			owners, caller := newResourceOwners(t)
			forwarded, denial := owners.AuthorizeResources(t.Context(), caller, []byte(tc.body))
			if tc.label != "" {
				require.NotNil(t, denial)
				require.Equal(t, tc.label+" is not available for this user", denial.Message)
				require.Equal(t, historyStateCode, denial.Code)
				require.LessOrEqual(t, len(denial.Message), 123, "a WebSocket close reason holds 123 bytes")
				return
			}
			require.Nil(t, denial)
			if tc.want == "" {
				require.Equal(t, tc.body, string(forwarded))
				return
			}
			require.JSONEq(t, tc.want, string(forwarded))
		})
	}
}

// TestAuthorizeResourcesByOwner repeats one request for other callers. A group
// that shares everything accepts any resource.
func TestAuthorizeResourcesByOwner(t *testing.T) {
	owners, caller := newResourceOwners(t)
	body := []byte(`{"input":[{"file_id":"file_own"}]}`)
	for name, tc := range map[string]struct {
		owners *HistoryOwners
		caller HistoryCaller
		owned  bool
	}{
		"same user, other key": {owners, HistoryCaller{GroupID: 1, UserID: 7, KeyID: 9}, true},
		"other user":           {owners, HistoryCaller{GroupID: 1, UserID: 17, KeyID: 18}, false},
		"other group":          {owners, HistoryCaller{GroupID: 2, UserID: 7, KeyID: 8}, false},
		"sharing group":        {nil, HistoryCaller{GroupID: 2, UserID: 17, KeyID: 18, Shared: []string{"*"}}, true},
		"own connection":       {nil, HistoryCaller{Connection: func(id string) bool { return id == "file_own" }}, true},
		"no owners":            {nil, caller, false},
	} {
		t.Run(name, func(t *testing.T) {
			_, denial := tc.owners.Authorize(t.Context(), tc.caller, protocol.ProtocolOpenAIResponses, body)
			require.Equal(t, tc.owned, denial == nil)
		})
	}
}

// TestAuthorizeResourcesFailsClosed denies a resource whose lookup fails.
func TestAuthorizeResourcesFailsClosed(t *testing.T) {
	owners := &HistoryOwners{Store: NewOpenAIWSStateStore(brokenOwnerCache{})}
	_, denial := owners.AuthorizeResources(t.Context(), HistoryCaller{GroupID: 1, UserID: 7, KeyID: 8}, []byte(`{"container":"cntr_1"}`))
	require.NotNil(t, denial)
	require.ErrorContains(t, denial.Cause, "cache down")
	require.NotContains(t, denial.Message, "cache")
}

// BenchmarkAuthorizeResources measures requests that name no resource: a long
// conversation and a large inline image.
func BenchmarkAuthorizeResources(b *testing.B) {
	message := `{"type":"message","role":"user","content":[{"type":"input_text","text":"` + strings.Repeat(`word \"quoted\" and\n`, 50) + `"}]},`
	for name, body := range map[string]string{
		"conversation": `{"model":"gpt-5","input":[` + strings.Repeat(message, 1000) + `{}]}`,
		"image":        `{"model":"gpt-5","input":[{"content":[{"type":"input_image","image_url":"data:image/png;base64,` + strings.Repeat("A", 4<<20) + `"}]}]}`,
	} {
		b.Run(name, func(b *testing.B) {
			b.SetBytes(int64(len(body)))
			for b.Loop() {
				_, _ = (*HistoryOwners)(nil).AuthorizeResources(b.Context(), HistoryCaller{}, []byte(body))
			}
		})
	}
}
