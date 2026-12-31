package app

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/testkit"
	"github.com/TokenFlux/TokenRouter/internal/protocol/testkit/mockupstream"
)

// compactionLabStream returns an upstream stream that answers with text and
// ends normally, or at the output limit when cut.
func compactionLabStream(prov labProviderKindSpec, text string, cut bool) string {
	switch prov.upstreamProtocol {
	case protocol.ProtocolQoderChat:
		raw := string(buildQoderTextSSE(text))
		if cut {
			raw = strings.Replace(raw, `finish_reason\":\"stop`, `finish_reason\":\"length`, 1)
		}
		return raw
	case protocol.ProtocolAnthropicMessages:
		stop := "end_turn"
		if cut {
			stop = "max_tokens"
		}
		return `event: message_start
data: {"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"` + prov.upstreamModel + `","content":[],"stop_reason":null,"usage":{"input_tokens":20,"output_tokens":1}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"` + text + `"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"` + stop + `"},"usage":{"output_tokens":7}}

event: message_stop
data: {"type":"message_stop"}

`
	case protocol.ProtocolOpenAIChatCompletions:
		stop := "stop"
		if cut {
			stop = "length"
		}
		head := `data: {"id":"chat_1","object":"chat.completion.chunk","created":1,"model":"` + prov.upstreamModel + `","choices":`
		return head + `[{"index":0,"delta":{"role":"assistant","content":"` + text + `"}}]}` + "\n\n" +
			head + `[{"index":0,"delta":{},"finish_reason":"` + stop + `"}]}` + "\n\n" +
			head + `[],"usage":{"prompt_tokens":20,"completion_tokens":7,"total_tokens":27}}` + "\n\ndata: [DONE]\n\n"
	default:
		stop := "STOP"
		if cut {
			stop = "MAX_TOKENS"
		}
		raw := `data: {"responseId":"gem_1","modelVersion":"` + prov.upstreamModel + `","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"` + text + `"}]},"finishReason":"` + stop + `"}],"usageMetadata":{"promptTokenCount":20,"candidatesTokenCount":7,"totalTokenCount":27}}` + "\n\n"
		if strings.HasPrefix(prov.kind, "antigravity") {
			return string(wrapAntigravityGeminiSSE([]byte(raw)))
		}
		return raw
	}
}

// TestProtocolLabCodexCompaction sends a Codex compaction request through every
// converted route. The client must receive one compaction item, or an error when
// the summary was cut off, and the next request must carry the summary.
func TestProtocolLabCodexCompaction(t *testing.T) {
	const trigger = `{"model":"gpt-5","stream":true,"store":false,"tools":[{"type":"function","name":"shell","parameters":{"type":"object","properties":{}}}],
		"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"fix the bug"}]},
		{"type":"message","role":"assistant","content":[{"type":"output_text","text":"done"}]},{"type":"compaction_trigger"}]}`
	client := labClientSpec{slug: "responses", protocol: protocol.ProtocolOpenAIResponses, defaultModel: "gpt-5"}
	providers := append([]labProviderKindSpec{
		findLabProviderKind("gemini"), findLabProviderKind("anthropic"), findLabProviderKind("openai_chat"),
		stage6QoderLabProviderSpec(),
	}, antigravityLabProviderSpecs()...)
	for _, prov := range providers {
		for name, cut := range map[string]bool{"summary": false, "cut_off": true} {
			t.Run(prov.kind+"/"+name, func(t *testing.T) {
				stream := compactionLabStream(prov, "the bug is fixed", cut)
				var spec labProvider
				var sent func() []string
				if prov.kind == "qoder" {
					mock := &protocolLabQoderUpstream{replySSE: []byte(stream)}
					spec = makeStage6QoderProviderSpec(101, 0, newStage6QoderServer(t, mock).URL, prov)
					sent = func() (bodies []string) {
						for _, body := range mock.Bodies() {
							bodies = append(bodies, string(body))
						}
						return bodies
					}
				} else {
					mock := newLabMockServer(prov, mockupstream.NewWithConfig(mockupstream.Config{
						Script: testkit.Script{Name: "compaction", Default: testkit.Reply{Raw: stream}},
					}))
					defer mock.Close()
					spec = makeLabProviderSpec(101, 0, mock.URL, prov)
					sent = func() (bodies []string) {
						for _, request := range mock.Requests() {
							bodies = append(bodies, string(request.Body))
						}
						return bodies
					}
				}
				lab := newProtocolLabRouter(t, labOptions{Providers: []labProvider{spec}})
				gateway := httptest.NewServer(lab)
				defer gateway.Close()

				status, _, body := sendLabClientRequest(t, gateway, client, []byte(trigger))
				requests := sent()
				require.NotEmpty(t, requests)
				require.Contains(t, requests[0], "Your task is to produce a faithful")
				require.NotContains(t, requests[0], "compaction_trigger")
				require.NotContains(t, string(body), "response.output_text.delta")
				if cut {
					require.NotContains(t, string(body), `"type":"compaction"`)
					require.NotContains(t, string(body), "response.completed")
					require.Contains(t, string(body), "did not finish the conversation summary")
					// A retry would send the whole conversation again.
					require.Len(t, requests, 1)
					require.False(t, stage5ProviderWasPenalized(lab, 101))
					logs := lab.UsageLogs()
					require.Len(t, logs, 1)
					require.Positive(t, logs[0].OutputTokens)
					return
				}
				require.Equal(t, 200, status, string(body))
				frames, err := readAllSSEFrames(body)
				require.NoError(t, err)
				require.Empty(t, testkit.ValidateResponsesStream(frames, testkit.GrammarOptions{}))
				var output gjson.Result
				for _, frame := range frames {
					if gjson.GetBytes(frame.Data, "type").String() == "response.completed" {
						output = gjson.GetBytes(frame.Data, "response.output")
					}
				}
				require.Len(t, output.Array(), 1, string(body))
				require.Equal(t, "compaction", output.Get("0.type").String())
				logs := lab.UsageLogs()
				require.Len(t, logs, 1)
				require.Positive(t, logs[0].InputTokens)
				require.Positive(t, logs[0].OutputTokens)

				next := `{"model":"gpt-5","stream":true,"store":false,"input":[` + output.Get("0").Raw + `,{"type":"message","role":"user","content":[{"type":"input_text","text":"go on"}]}]}`
				status, _, body = sendLabClientRequest(t, gateway, client, []byte(next))
				require.Equal(t, 200, status, string(body))
				require.Contains(t, string(body), "response.output_text.delta")
				requests = sent()
				last := requests[len(requests)-1]
				require.Contains(t, last, "the bug is fixed")
				require.Contains(t, last, "conversation_summary")
				require.NotContains(t, last, "trc1:")
			})
		}
	}
}
