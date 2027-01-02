package convert

import (
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
	"github.com/TokenFlux/TokenRouter/internal/protocol/sse"
)

// pikeway_text_reply.go writes replies of the gateway itself, without an upstream.

// PikewayTextReply encodes a finished assistant turn that says text and uses no
// tokens, as one JSON document or as a complete event stream.
func PikewayTextReply(client protocol.ProtocolID, model string, stream bool, text string) ([]byte, error) {
	view := ir.ClientView{Model: model, Runtime: ir.DefaultRuntime()}
	reply := &ir.Response{
		Model: model, CreatedAt: view.Runtime.Now().Unix(), Parts: []ir.Part{{Kind: ir.PartText, Text: text}},
		Finish: ir.Finish{Reason: ir.FinishStop}, Usage: &ir.Usage{},
	}
	if !stream {
		body, _, err := EncodeResponse(client, reply, view)
		return body, err
	}
	encoder, err := NewStreamEncoder(client, view)
	if err != nil {
		return nil, err
	}
	var out []byte
	for _, event := range reply.Events() {
		frames, _, err := encoder.Encode(event)
		if err != nil {
			return nil, err
		}
		for _, frame := range frames {
			out = sse.Append(out, frame)
		}
	}
	return out, nil
}
