package generatecontent

import (
	"encoding/json/jsontext"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
	"github.com/TokenFlux/TokenRouter/internal/protocol/sse"
)

// TestFinishReasonAndErrorEnvelopeMapping exercises bidirectional FinishReason
// translation across STOP, tool-call STOP, MAX_TOKENS, safety filters, and
// unrecognized vendor labels. It also checks that Google RPC error envelopes
// preserve numeric HTTP status codes alongside string status identifiers.
func TestFinishReasonAndErrorEnvelopeMapping(t *testing.T) {
	require.Equal(t, ir.Finish{Reason: ir.FinishStop}, decodeFinishReason("STOP", false))
	require.Equal(t, ir.Finish{Reason: ir.FinishToolCalls}, decodeFinishReason("STOP", true))
	require.Equal(t, ir.Finish{Reason: ir.FinishLength}, decodeFinishReason("MAX_TOKENS", false))
	require.Equal(t, ir.Finish{Reason: ir.FinishContentFilter}, decodeFinishReason("RECITATION", false))
	require.Equal(t, ir.Finish{Reason: ir.FinishContentFilter}, decodeFinishReason("IMAGE_SAFETY", false))
	require.Equal(t, ir.Finish{Reason: ir.FinishOther}, decodeFinishReason("MALFORMED_FUNCTION_CALL", false))
	require.Equal(t, ir.Finish{Reason: ir.FinishOther}, decodeFinishReason("FUTURE_REASON", false))

	require.Equal(t, "STOP", encodeFinishReason(ir.Finish{Reason: ir.FinishToolCalls}, nil))
	require.Equal(t, "MAX_TOKENS", encodeFinishReason(ir.Finish{Reason: ir.FinishLength}, nil))
	require.Equal(t, "SAFETY", encodeFinishReason(ir.Finish{Reason: ir.FinishContentFilter}, nil))
	require.Equal(t, "OTHER", encodeFinishReason(ir.Finish{Reason: ir.FinishOther}, nil))

	rpcRaw := jsontext.Value(`{"code":503,"message":"Capacity exhausted","status":"UNAVAILABLE"}`)
	se := decodeStreamError(rpcRaw)
	require.NotNil(t, se)
	require.Equal(t, 503, se.Status)
	require.Equal(t, "UNAVAILABLE", se.Code)
	require.Equal(t, "Capacity exhausted", se.Message)

	encodedErr, err := encodeStreamError(se)
	require.NoError(t, err)
	var wrapper struct {
		Error jsontext.Value `json:"error"`
	}
	require.NoError(t, unmarshalJSONObject(encodedErr, &wrapper))
	roundTripSE := decodeStreamError(wrapper.Error)
	require.Equal(t, se, roundTripSE)

	require.Nil(t, decodeStreamError(jsontext.Value("null")))
	scalarSE := decodeStreamError(jsontext.Value(`"plain error"`))
	require.Equal(t, "plain error", scalarSE.Message)

	structuredCause := &ir.StreamError{Type: "overloaded", Code: "RESOURCE_EXHAUSTED", Message: "quota", Status: 429}
	require.Equal(t, structuredCause, truncatedStreamError(structuredCause))
	require.Equal(t, "stream_interrupted", truncatedStreamError(errors.New("broken pipe")).Code)
	require.Equal(t, "stream_truncated", truncatedStreamError(nil).Code)
}

// TestBlockedPromptAndInvalidOutputFinish checks that a prompt rejected without
// candidates ends as a content filter, not as an empty success or a broken stream,
// and that a tool call before an invalid one keeps its turn usable.
func TestBlockedPromptAndInvalidOutputFinish(t *testing.T) {
	body := []byte(`{"promptFeedback":{"blockReason":"PROHIBITED_CONTENT"},"usageMetadata":{"promptTokenCount":3}}`)
	response, err := DecodeResponse(body)
	require.NoError(t, err)
	require.Equal(t, ir.FinishContentFilter, response.Finish.Reason)

	for _, frame := range []string{string(body), `{"promptFeedback":{"blockReason":"SAFETY"}}`} {
		decoder := NewStreamDecoder()
		_, err = decoder.Decode(sse.Frame{Data: []byte(frame)})
		require.NoError(t, err)
		events := decoder.Close(nil)
		require.NotEmpty(t, events)
		last := events[len(events)-1]
		require.Equal(t, ir.EventResponseEnd, last.Kind)
		require.Equal(t, ir.FinishContentFilter, last.Finish.Reason)
	}

	require.Equal(t, ir.FinishToolCalls, decodeFinishReason("MALFORMED_FUNCTION_CALL", true).Reason)
	require.Equal(t, ir.FinishOther, decodeFinishReason("TOO_MANY_TOOL_CALLS", false).Reason)
}
