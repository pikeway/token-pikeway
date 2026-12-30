package harness_regression

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/convert"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
	"github.com/TokenFlux/TokenRouter/internal/protocol/testkit"
)

var (
	// harness_registry_scenario_test.go covers protocol/convert/registry.go and
	// protocol/convert/native_replay.go (capability 6). It walks every client and
	// upstream pair, so a protocol registered on one side only cannot go unnoticed.

	// upstreamReply is a one-word answer of an upstream that speaks proto.
	upstreamReply = map[protocol.ProtocolID]string{
		messagesProtocol:  `{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":5,"output_tokens":1}}`,
		responsesProtocol: `{"id":"resp_1","object":"response","status":"completed","model":"gpt-5.4","output":[{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"ok","annotations":[]}]}],"usage":{"input_tokens":5,"output_tokens":1,"total_tokens":6}}`,
		chatProtocol:      `{"id":"chatcmpl-1","object":"chat.completion","model":"gpt-5.4","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":1,"total_tokens":6}}`,
		geminiProtocol:    `{"responseId":"r1","modelVersion":"gemini-2.5-pro","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"ok"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":5,"candidatesTokenCount":1,"totalTokenCount":6}}`,
	}

	// replyPaths locate the text, model, input tokens and output tokens of a reply.
	replyPaths = map[protocol.ProtocolID][4]string{
		messagesProtocol:  {"content.0.text", "model", "usage.input_tokens", "usage.output_tokens"},
		responsesProtocol: {"output.0.content.0.text", "model", "usage.input_tokens", "usage.output_tokens"},
		chatProtocol:      {"choices.0.message.content", "model", "usage.prompt_tokens", "usage.completion_tokens"},
		geminiProtocol:    {"candidates.0.content.parts.0.text", "modelVersion", "usageMetadata.promptTokenCount", "usageMetadata.candidatesTokenCount"},
	}
)

// TestRegistry_AllPairsRegistered sends a request and a reply through every pair.
func TestRegistry_AllPairsRegistered(t *testing.T) {
	for _, client := range textProtocols {
		require.True(t, convert.HasClientCodec(client), client)
	}
	require.False(t, convert.HasClientCodec(protocol.ProtocolQoderChat), "Qoder is an upstream protocol only")

	forEachPair(t, func(t *testing.T, client, target protocol.ProtocolID) {
		endpoint := defaultUpstream(target)
		body := minimalRequest(client, false)
		upstreamRequest(t, client, endpoint, body)

		out := clientResponse(t, client, endpoint, body, []byte(upstreamReply[target]))
		paths := replyPaths[client]
		require.Equal(t, "ok", gjson.GetBytes(out, paths[0]).String(), string(out))
		require.Equal(t, clientModel, gjson.GetBytes(out, paths[1]).String(), "the client sees the model it asked for")
		require.EqualValues(t, 5, gjson.GetBytes(out, paths[2]).Int())
		require.EqualValues(t, 1, gjson.GetBytes(out, paths[3]).Int())
	})

	t.Run("unregistered protocols are refused", func(t *testing.T) {
		for _, route := range []convert.Route{
			{Client: protocol.ProtocolEmbeddings, Upstream: responsesProtocol},
			{Client: protocol.ProtocolQoderChat, Upstream: responsesProtocol},
			{Client: chatProtocol, Upstream: protocol.ProtocolEmbeddings},
			{Client: chatProtocol, Upstream: protocol.ProtocolImagesGenerations},
		} {
			_, err := convert.NewExchange(minimalRequest(chatProtocol, false), convert.Options{Route: route})
			require.Error(t, err, "%s to %s", route.Client, route.Upstream)
		}
	})
}

// TestRegistry_StagesExplicit runs each conversion stage on its own, so a pair
// cannot pass because two broken stages cancel each other out.
func TestRegistry_StagesExplicit(t *testing.T) {
	for _, proto := range append([]protocol.ProtocolID{protocol.ProtocolEmbeddings}, textProtocols...) {
		registered := proto != protocol.ProtocolEmbeddings
		check := func(t *testing.T, err error) {
			t.Helper()
			if registered {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		}
		t.Run(string(proto)+"/decode request", func(t *testing.T) {
			request, err := convert.DecodeRequest(proto, minimalRequest(proto, false))
			check(t, err)
			if registered {
				require.NoError(t, ir.Validate(request))
				require.Len(t, request.Messages, 1)
				require.Equal(t, ir.RoleUser, request.Messages[0].Role)
				require.Equal(t, "hi", request.Messages[0].Parts[0].Text)
			}
		})
		t.Run(string(proto)+"/decode response", func(t *testing.T) {
			response, err := convert.DecodeResponse(proto, []byte(upstreamReply[proto]))
			check(t, err)
			if registered {
				require.NoError(t, ir.ValidateResponse(response))
				require.Equal(t, "ok", response.Parts[0].Text)
				require.Equal(t, ir.FinishStop, response.Finish.Reason)
				require.EqualValues(t, 5, response.Usage.Input)
				require.EqualValues(t, 1, response.Usage.Output)
			}
		})
		t.Run(string(proto)+"/encode response", func(t *testing.T) {
			response := &ir.Response{ID: "r1", Model: "m", Finish: ir.Finish{Reason: ir.FinishStop}, Parts: []ir.Part{{Kind: ir.PartText, Text: "ok"}}}
			out, _, err := convert.EncodeResponse(proto, response, ir.ClientView{Model: clientModel})
			check(t, err)
			if registered {
				require.Equal(t, "ok", gjson.GetBytes(out, replyPaths[proto][0]).String(), string(out))
			}
		})
		t.Run(string(proto)+"/streams", func(t *testing.T) {
			_, err := convert.NewStreamDecoder(proto)
			check(t, err)
			_, err = convert.NewStreamEncoder(proto, ir.ClientView{Model: clientModel})
			check(t, err)
		})
	}

	t.Run("an attempt encodes its request once", func(t *testing.T) {
		exchange, err := newExchange(t, messagesProtocol, gpt("gpt-5.4"), minimalRequest(messagesProtocol, false))
		require.NoError(t, err)
		first, err := exchange.UpstreamRequest()
		require.NoError(t, err)
		second, err := exchange.UpstreamRequest()
		require.NoError(t, err)
		require.Equal(t, string(first), string(second))
	})

	forEachPair(t, func(t *testing.T, client, target protocol.ProtocolID) {
		fixtures, err := testkit.WireFixtures(target, testkit.FixtureStream)
		require.NoError(t, err)
		for _, fixture := range fixtures {
			if fixture.Scenario != "text_basic" {
				continue
			}
			frames, err := fixture.Frames()
			require.NoError(t, err)
			out, summary := clientStream(t, client, defaultUpstream(target), frames, nil)
			requireGrammar(t, client, out, false)
			require.True(t, summary.HasText)
			require.NotEmpty(t, streamText(client, out))
			return
		}
		t.Fatal("no text_basic stream fixture")
	})
}

// TestRegistry_NativePassthrough keeps same-protocol traffic byte for byte.
func TestRegistry_NativePassthrough(t *testing.T) {
	bodies := map[protocol.ProtocolID]string{
		messagesProtocol:  `{ "model":"m", "max_tokens":16, "vendor_field":{"b":2,"a":1.50}, "messages":[{"role":"user","content":"hi"}] }`,
		responsesProtocol: `{ "model":"m", "vendor_field":{"b":2,"a":1.50}, "input":"hi" }`,
	}
	for proto, body := range bodies {
		t.Run(string(proto), func(t *testing.T) {
			route := convert.Route{Client: proto, Upstream: proto, Dialect: defaultUpstream(proto).dialect(t, proto, []byte(body))}
			out, losses, changed, err := convert.PrepareNativeReplayWithStatus(route, []byte(body))
			require.NoError(t, err)
			require.False(t, changed)
			require.Empty(t, losses)
			require.Equal(t, body, string(out))
		})
	}

	// Reasoning issued by another provider travels in an envelope. The native
	// upstream cannot verify it, and the rest of the body must stay as sent.
	t.Run("foreign reasoning is removed", func(t *testing.T) {
		carrier, err := ir.FormatCarrier(ir.Carrier{Scheme: ir.SchemeOpenAI, Data: "gAAAAABmaXh0dXJl"})
		require.NoError(t, err)
		body := fmt.Sprintf(`{"model":"m","max_tokens":16,"messages":[{"role":"user","content":"hi"},{"role":"assistant","content":[{"type":"thinking","thinking":"plan","signature":%q},{"type":"text","text":"ok"}]},{"role":"user","content":"go"}]}`, carrier)
		route := convert.Route{Client: messagesProtocol, Upstream: messagesProtocol, Dialect: defaultUpstream(messagesProtocol).dialect(t, messagesProtocol, []byte(body))}
		out, losses, changed, err := convert.PrepareNativeReplayWithStatus(route, []byte(body))
		require.NoError(t, err)
		require.True(t, changed)
		require.NotEmpty(t, losses)
		require.NotContains(t, string(out), ir.CarrierPrefix)
		require.NotContains(t, string(out), "gAAAAABmaXh0dXJl")
		require.Contains(t, string(out), `{"type":"text","text":"ok"}`)
	})
}
