package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/routing/accessview"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// gateway_resource_reference_scenario_test.go names upstream files, containers,
// vector stores, skills, prompts and audio through the assembled gateway with two
// users who share one upstream account. It covers session/resource_reference.go,
// session/history_delivery.go, httpapi/history_reference.go and their callers in
// conversation/httpapi, counting/httpapi, generation/httpapi and gateway/ws.

// geminiVictimFile is the address of another user's file in the Gemini Files API.
const geminiVictimFile = "https://generativelanguage.googleapis.com/v1beta/files/victim"

// resourceTargets adds the remaining platform that accepts resource IDs.
func resourceTargets() []historyTarget {
	return append(historyTargets(), historyTarget{
		name: "grok", platform: capability.PlatformGrok, typ: capability.ProviderTypeAPIKey, model: "grok-4",
		protos: []protocol.ProtocolID{protocol.ProtocolOpenAIResponses, protocol.ProtocolOpenAIChatCompletions},
	})
}

// responsesResourceCases names one unowned resource in each Responses position.
// The path is left to the caller.
func responsesResourceCases() []historyCase {
	part := func(content string) string {
		return `{"model":"gpt-5","input":[{"type":"message","role":"user","content":[` + content + `]}]}`
	}
	tool := func(definition string) string {
		return `{"model":"gpt-5","input":"hi","tools":[` + definition + `]}`
	}
	return []historyCase{
		{name: "image", body: part(`{"type":"input_image","file_id":"file-victim"}`)},
		{name: "file", body: part(`{"type":"input_file","file_id":"file-victim"}`)},
		{name: "Gemini file address", body: part(`{"type":"input_file","file_url":"` + geminiVictimFile + `"}`)},
		{name: "Moonshot file address", body: part(`{"type":"input_image","image_url":"ms://victim"}`)},
		{name: "tool output", body: `{"model":"gpt-5","input":[{"type":"function_call","call_id":"call_1","name":"f","arguments":"{}"},{"type":"function_call_output","call_id":"call_1","output":[{"type":"input_file","file_id":"file-victim"}]}]}`},
		{name: "container", body: tool(`{"type":"code_interpreter","container":"cntr_victim"}`)},
		{name: "container files", body: tool(`{"type":"code_interpreter","container":{"type":"auto","file_ids":["file-victim"]}}`)},
		{name: "shell container", body: tool(`{"type":"shell","environment":{"type":"container_reference","container_id":"cntr_victim"}}`)},
		{name: "skill", body: tool(`{"type":"shell","environment":{"type":"container_auto","skills":[{"type":"skill_reference","skill_id":"skill_victim"}]}}`)},
		{name: "vector store", body: tool(`{"type":"file_search","vector_store_ids":["vs_victim"]}`)},
		{name: "collection", body: tool(`{"type":"collections_search","collection_ids":["collection_victim"]}`)},
		{name: "nested tool", body: tool(`{"type":"namespace","name":"n","tools":[{"type":"file_search","vector_store_ids":["vs_victim"]}]}`)},
		{name: "image mask", body: tool(`{"type":"image_generation","input_image_mask":{"file_id":"file-victim"}}`)},
		{name: "stored prompt", body: `{"model":"gpt-5","input":"hi","prompt":{"id":"pmpt_victim"}}`},
	}
}

// otherResourceCases names one unowned resource in each position of the
// remaining protocols.
func otherResourceCases() []historyCase {
	chat := func(message, options string) string {
		return `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"},` + message + `{"role":"user","content":"hi"}]` + options + `}`
	}
	cases := []historyCase{
		{name: "audio", path: "/v1/chat/completions", body: chat(`{"role":"assistant","audio":{"id":"audio_victim"}},`, "")},
		{name: "file", path: "/v1/chat/completions", body: chat(`{"role":"user","content":[{"type":"file","file":{"file_id":"file-victim"}}]},`, "")},
		{name: "Gemini file address", path: "/v1/chat/completions", body: chat(`{"role":"user","content":[{"type":"image_url","image_url":{"url":"`+geminiVictimFile+`"}}]},`, "")},
		{name: "container", path: "/v1/chat/completions", body: chat("", `,"tools":[{"type":"code_interpreter","container":"cntr_victim"}]`)},
		{name: "vector store", path: "/v1/chat/completions", body: chat("", `,"tools":[{"type":"file_search","vector_store_ids":["vs_victim"]}]`)},
		{name: "stored prompt", path: "/v1/chat/completions", body: chat("", `,"prompt":{"id":"pmpt_victim"}`)},
	}
	message := func(content, options string) string {
		return `{"model":"claude-sonnet-4-5","max_tokens":10,"messages":[{"role":"user","content":[` + content + `{"type":"text","text":"hi"}]}]` + options + `}`
	}
	for _, path := range []string{"/v1/messages", "/v1/messages/count_tokens"} {
		cases = append(cases,
			historyCase{name: "container", path: path, body: message("", `,"container":"container_victim"`)},
			historyCase{name: "container object", path: path, body: message("", `,"container":{"id":"container_victim"}`)},
			historyCase{name: "skill", path: path, body: message("", `,"container":{"skills":[{"type":"custom","skill_id":"skill_victim"}]}`)},
			historyCase{name: "image", path: path, body: message(`{"type":"image","source":{"type":"file","file_id":"file_victim"}},`, "")},
			historyCase{name: "document", path: path, body: message(`{"type":"document","source":{"type":"file","file_id":"file_victim"}},`, "")},
			historyCase{name: "upload into a container", path: path, body: message(`{"type":"container_upload","file_id":"file_victim"},`, "")},
			historyCase{name: "Gemini file address", path: path, body: message(`{"type":"image","source":{"type":"url","url":"`+geminiVictimFile+`"}},`, "")},
		)
	}
	for _, action := range []string{"generateContent", "streamGenerateContent", "countTokens"} {
		path := "/v1beta/models/gemini-2.5-pro:" + action
		cases = append(cases,
			historyCase{name: "file", path: path, body: `{"contents":[{"role":"user","parts":[{"fileData":{"mimeType":"image/png","fileUri":"` + geminiVictimFile + `"}}]}]}`},
			historyCase{name: "file in snake case", path: path, body: `{"contents":[{"role":"user","parts":[{"file_data":{"mime_type":"image/png","file_uri":"files/victim"}}]}]}`},
			historyCase{name: "file search store", path: path, body: `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"tools":[{"fileSearch":{"fileSearchStoreNames":["fileSearchStores/victim"]}}]}`},
		)
	}
	return cases
}

// requireResourceDenied checks the error that each protocol gives for a resource
// of somebody else.
func requireResourceDenied(t *testing.T, path string, status int, reply string) {
	t.Helper()
	require.Equal(t, http.StatusBadRequest, status, reply)
	require.Contains(t, gjson.Get(reply, "error.message").String(), "is not available for this user")
	require.NotContains(t, reply, "victim")
	switch {
	case strings.HasPrefix(path, "/v1beta/"):
		require.Equal(t, "INVALID_ARGUMENT", gjson.Get(reply, "error.status").String())
	case strings.HasPrefix(path, "/v1/messages"):
		require.Equal(t, "error", gjson.Get(reply, "type").String())
		require.Equal(t, "invalid_request_error", gjson.Get(reply, "error.type").String())
	default:
		require.Equal(t, "unsupported_response_state", gjson.Get(reply, "error.code").String())
	}
}

// TestResourcesOfOthersStayLocal sends each unowned resource through each HTTP
// entry to each kind of account. Neither the upstream, the usage log nor provider
// health sees the request.
func TestResourcesOfOthersStayLocal(t *testing.T) {
	cases := otherResourceCases()
	for _, path := range []string{"/v1/responses", "/v1/responses/compact", "/v1/responses/input_tokens"} {
		for _, c := range responsesResourceCases() {
			if strings.HasSuffix(path, "/compact") && c.name == "stored prompt" {
				continue // compaction builds its own body without the field
			}
			c.path = path
			cases = append(cases, c)
		}
	}
	for _, target := range resourceTargets() {
		t.Run(target.name, func(t *testing.T) {
			up := newHistoryUpstream(t)
			lab, gw := newHistoryLab(t, up, target)
			for _, c := range cases {
				t.Run(c.path+"/"+c.name, func(t *testing.T) {
					status, reply := postHistory(t, gw, labOtherUserAPIKey, c.path, c.body)
					require.Empty(t, up.take())
					requireResourceDenied(t, c.path, status, reply)
				})
			}
			require.Empty(t, lab.UsageLogs())
			require.False(t, lab.FeedbackSnapshot(700).HasFeedback)
		})
	}
}

// TestWebSocketResourcesOfOthersStayLocal sends each unowned resource as the
// first and as a later frame.
func TestWebSocketResourcesOfOthersStayLocal(t *testing.T) {
	for _, target := range historyTargets()[:5] {
		up := newHistoryUpstream(t)
		_, gw := newHistoryLab(t, up, target)
		for _, c := range responsesResourceCases() {
			if c.name == "image mask" {
				continue // the group does not allow images, which is checked first
			}
			if c.name == "stored prompt" && target.name == "openai_oauth" {
				continue // the field is removed for these accounts
			}
			for _, later := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/later=%t", target.name, c.name, later), func(t *testing.T) {
					conn := dialHistory(t, gw, labOtherUserAPIKey)
					if later {
						_, err := sendAndReadStage5WSTurn(t.Context(), conn, historyFrame(`{"model":"gpt-5","input":"first"}`))
						require.NoError(t, err)
					}
					up.take()
					_, err := sendAndReadStage5WSTurn(t.Context(), conn, historyFrame(c.body))
					requireHistoryClose(t, err, "is not available for this user")
					require.Empty(t, up.take())
				})
			}
		}
	}
}

// TestImageResourcesOfOthersStayLocal names files in image requests, as JSON and
// as a multipart form, for accounts with a native image route.
func TestImageResourcesOfOthersStayLocal(t *testing.T) {
	const png = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
	const edit = `{"model":"gpt-image-1","prompt":"x","images":[{"image_url":"` + png + `"`
	form := "--b\r\nContent-Disposition: form-data; name=\"model\"\r\n\r\ngpt-image-1\r\n" +
		"--b\r\nContent-Disposition: form-data; name=\"prompt\"\r\n\r\nx\r\n" +
		"--b\r\nContent-Disposition: form-data; name=\"image\"; filename=\"a.png\"\r\nContent-Type: image/png\r\n\r\nx\r\n" +
		"--b\r\nContent-Disposition: form-data; name=\"image_url\"\r\n\r\n" + geminiVictimFile + "\r\n--b--\r\n"
	for _, platform := range []string{capability.PlatformOpenAI, capability.PlatformGrok} {
		up := newHistoryUpstream(t)
		lab := newProtocolLabRouter(t, labOptions{
			Providers:        []labProvider{{ID: 700, Platform: platform, Type: capability.ProviderTypeAPIKey, BaseURL: up.URL, Models: []string{"gpt-image-1"}, EnabledProtocols: []protocol.ProtocolID{protocol.ProtocolImagesEdits, protocol.ProtocolImagesGenerations}}},
			AllowedProtocols: []protocol.ProtocolID{protocol.ProtocolImagesEdits, protocol.ProtocolImagesGenerations},
		})
		gw := httptest.NewServer(lab)
		t.Cleanup(gw.Close)
		for name, body := range map[string]string{
			"file beside an image": edit + `,"file_id":"file-victim"}]}`,
			"mask beside an image": edit + `}],"mask":{"image_url":"` + png + `","file_id":"file-victim"}}`,
			"extension field":      edit + `}],"input_image_mask":{"file_id":"file-victim"}}`,
			"Gemini file address":  `{"model":"gpt-image-1","prompt":"x","images":[{"image_url":"` + geminiVictimFile + `"}]}`,
			"multipart":            form,
		} {
			t.Run(platform+"/"+name, func(t *testing.T) {
				req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, gw.URL+"/v1/images/edits", strings.NewReader(body))
				require.NoError(t, err)
				req.Header.Set("Authorization", "Bearer "+labOtherUserAPIKey)
				req.Header.Set("Content-Type", "application/json")
				if name == "multipart" {
					req.Header.Set("Content-Type", "multipart/form-data; boundary=b")
				}
				status, reply := doHistory(t, gw, req)
				require.Empty(t, up.take())
				requireResourceDenied(t, req.URL.Path, status, reply)
			})
		}
		require.Empty(t, lab.UsageLogs())
	}
}

// TestDeliveredResourcesFollowTheUser receives a container, a generated file and
// audio, and names them from the same user's second key and from another user.
// Nothing is stored with the answers, which the resources outlive.
func TestDeliveredResourcesFollowTheUser(t *testing.T) {
	const (
		responses = `{"id":"resp_1","object":"response","created_at":1,"status":"completed","model":"gpt-5.4","output":[{"type":"code_interpreter_call","id":"ci_1","status":"completed","code":"1","container_id":"cntr_new","outputs":[]},{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"ok","annotations":[{"type":"container_file_citation","container_id":"cntr_new","file_id":"cfile_new","filename":"a","start_index":0,"end_index":1}]}]}],"usage":{"input_tokens":3,"output_tokens":2,"total_tokens":5}}`
		message   = `{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-5-20250929","container":{"id":"container_new","expires_at":"2027-01-01T00:00:00Z"},"content":[{"type":"bash_code_execution_tool_result","tool_use_id":"srvtoolu_1","content":{"type":"bash_code_execution_result","stdout":"","stderr":"","return_code":0,"content":[{"type":"bash_code_execution_output","file_id":"file_new"}]}},{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":2}}`
		chat      = `{"id":"chatcmpl_1","object":"chat.completion","created":1,"model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":null,"audio":{"id":"audio_new","data":"AAAA","transcript":"ok","expires_at":1}},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`
	)
	messageBody := func(options string) string {
		return `{"model":"claude-sonnet-4-5","max_tokens":10,"messages":[{"role":"user","content":"hi"}]` + options + `}`
	}
	for _, tc := range []struct {
		targets     []historyTarget
		path, reply string
		first, next string
		ids         []string
	}{
		{
			targets: historyTargets()[:2], path: "/v1/responses", reply: responses,
			first: `{"model":"gpt-5","store":false,"input":"hi"}`,
			next:  `{"model":"gpt-5","input":[{"role":"user","content":[{"type":"input_file","file_id":"cfile_new"}]}],"tools":[{"type":"code_interpreter","container":"cntr_new"}]}`,
			ids:   []string{"cntr_new", "cfile_new"},
		},
		{
			targets: historyTargets()[6:9], path: "/v1/messages", reply: message,
			first: messageBody(""),
			next:  `{"model":"claude-sonnet-4-5","max_tokens":10,"container":"container_new","messages":[{"role":"user","content":[{"type":"container_upload","file_id":"file_new"},{"type":"text","text":"hi"}]}]}`,
			ids:   []string{"container_new", "file_new"},
		},
		{
			targets: historyTargets()[5:6], path: "/v1/chat/completions", reply: chat,
			first: `{"model":"gpt-4o","modalities":["text","audio"],"audio":{"voice":"alloy","format":"pcm16"},"messages":[{"role":"user","content":"hi"}]}`,
			next:  `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"},{"role":"assistant","audio":{"id":"audio_new"}},{"role":"user","content":"hi"}]}`,
			ids:   []string{"audio_new"},
		},
	} {
		for _, target := range tc.targets {
			t.Run(target.name, func(t *testing.T) {
				up := newHistoryUpstream(t)
				up.reply = tc.reply
				_, gw := newHistoryLab(t, up, target)
				status, reply := postHistory(t, gw, clientLabSyntheticAPIKey, tc.path, tc.first)
				require.Equal(t, http.StatusOK, status, reply)
				for _, id := range tc.ids {
					require.Contains(t, reply, id)
				}
				up.take()

				status, reply = postHistory(t, gw, labSecondAPIKey, tc.path, tc.next)
				require.Equal(t, http.StatusOK, status, reply)
				sent := up.take()
				for _, id := range tc.ids {
					require.Contains(t, sent, id)
				}

				status, reply = postHistory(t, gw, labOtherUserAPIKey, tc.path, tc.next)
				requireResourceDenied(t, tc.path, status, reply)
				unknownStatus, unknown := postHistory(t, gw, labOtherUserAPIKey, tc.path, strings.ReplaceAll(tc.next, "_new", "_unknown"))
				require.Equal(t, unknownStatus, status)
				require.JSONEq(t, unknown, reply)
				require.Empty(t, up.take())
			})
		}
	}
}

// TestGroupSharesUpstreamResources lets an administrator give one vector store to
// all users of a group. Other resources stay unavailable, and a disabled policy
// shares nothing.
func TestGroupSharesUpstreamResources(t *testing.T) {
	const body = `{"model":"gpt-5","input":"hi","tools":[{"type":"file_search","vector_store_ids":["vs_team"]}]}`
	up := newHistoryUpstream(t)
	lab, gw := newHistoryLab(t, up, historyTargets()[0])
	status, reply := postHistory(t, gw, labOtherUserAPIKey, "/v1/responses", body)
	requireResourceDenied(t, "/v1/responses", status, reply)

	for _, shared := range []string{"vs_team", "*"} {
		lab.group.RoutingPolicy = accessview.GroupRoutingPolicy{Enabled: true, FeaturesConfig: accessview.GroupFeaturesConfig{"shared_upstream_resources": []any{shared}}}
		status, reply = postHistory(t, gw, labOtherUserAPIKey, "/v1/responses", body)
		require.Equal(t, http.StatusOK, status, reply)
		require.Contains(t, up.take(), "vs_team")
		status, _ = postHistory(t, gw, labOtherUserAPIKey, "/v1/responses", strings.ReplaceAll(body, "vs_team", "vs_victim"))
		require.Equal(t, shared == "*", status == http.StatusOK)
		up.take()
	}

	lab.group.RoutingPolicy.Enabled = false
	status, reply = postHistory(t, gw, labOtherUserAPIKey, "/v1/responses", body)
	requireResourceDenied(t, "/v1/responses", status, reply)
}

// TestReplayedAnswersLoseForeignResources replays answers that describe the
// resources of an expired session. The request succeeds without naming them.
func TestReplayedAnswersLoseForeignResources(t *testing.T) {
	const (
		cited       = `{"model":"gpt-5","input":[{"type":"message","role":"assistant","id":"msg_x","status":"completed","content":[{"type":"output_text","text":"see file","annotations":[{"type":"container_file_citation","container_id":"cntr_victim","file_id":"cfile_victim","filename":"a","start_index":0,"end_index":1}]}]},{"type":"message","role":"user","content":"more"}]}`
		interpreted = `{"model":"gpt-5","input":[{"type":"code_interpreter_call","id":"ci_1","code":"1","status":"completed","outputs":[],"container_id":"cntr_victim"},{"type":"message","role":"user","content":"more"}]}`
		executed    = `{"model":"claude-sonnet-4-5","max_tokens":10,"messages":[{"role":"user","content":"hi"},{"role":"assistant","content":[{"type":"server_tool_use","id":"srvtoolu_1","name":"bash_code_execution","input":{"command":"ls"}},{"type":"bash_code_execution_tool_result","tool_use_id":"srvtoolu_1","content":{"type":"bash_code_execution_result","stdout":"ok","stderr":"","return_code":0,"content":[{"type":"bash_code_execution_output","file_id":"file_victim"}]}}]},{"role":"user","content":"more"}]}`
	)
	for _, target := range resourceTargets() {
		up := newHistoryUpstream(t)
		_, gw := newHistoryLab(t, up, target)
		for name, c := range map[string]historyCase{
			"citation":       {path: "/v1/responses", body: cited},
			"interpreter":    {path: "/v1/responses", body: interpreted},
			"code execution": {path: "/v1/messages", body: executed},
		} {
			native := slices.Contains(target.protos, protocol.ProtocolOpenAIResponses) && c.path == "/v1/responses" ||
				slices.Contains(target.protos, protocol.ProtocolAnthropicMessages) && c.path == "/v1/messages"
			if !native {
				continue // converted requests may not support these items at all
			}
			t.Run(target.name+"/"+name, func(t *testing.T) {
				status, reply := postHistory(t, gw, labOtherUserAPIKey, c.path, c.body)
				require.Equal(t, http.StatusOK, status, reply)
				sent := up.take()
				require.NotEmpty(t, sent)
				require.NotContains(t, sent, "victim")
			})
		}
	}
}
