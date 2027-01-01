package interactions

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
	"github.com/TokenFlux/TokenRouter/internal/protocol/sse"
)

// fuzz_scenario_test.go feeds arbitrary bytes to the three decoders. None may
// panic, and whatever they accept must satisfy the IR invariants.

func FuzzStreamDecode(f *testing.F) {
	for _, seed := range []string{
		`data: {"event_type":"interaction.created","interaction":{"id":"a","status":"in_progress"}}` + "\n\n" +
			`data: {"event_type":"step.start","index":0,"step":{"type":"function_call","id":"c","name":"f"}}` + "\n\n" +
			`data: {"event_type":"step.delta","index":0,"delta":{"type":"arguments_delta","arguments":"{}"}}` + "\n\n" +
			`data: {"event_type":"step.stop","index":0}` + "\n\n" +
			`data: {"event_type":"interaction.completed","interaction":{"id":"a","status":"requires_action","usage":{"total_input_tokens":3,"total_cached_tokens":5}}}` + "\n\n",
		`data: {"event_type":"step.start","index":4,"step":{"type":"thought","summary":[{"type":"text","text":"x"}],"signature":"S"}}` + "\n\n",
		`data: {"event_type":"step.delta","index":1,"delta":{"type":"text","text":"x"}}` + "\n\n" + `data: {"event_type":"error","error":{"code":"invalid_request","message":"m"}}` + "\n\n",
		`data: {"event_type":"step.start","step":{}}` + "\n\n",
		`data: {"event_type":"step.start","step":{"type":"function_call"}}` + "\n\n",
		"data: [DONE]\n\n", "",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		reader, decoder := sse.NewReader(bytes.NewReader(data)), NewStreamDecoder()
		var events []ir.Event
		var cause error
		for cause == nil && reader.Scan() {
			var batch []ir.Event
			batch, cause = decoder.Decode(reader.Frame())
			events = append(events, batch...)
		}
		if err := reader.Err(); cause == nil && err != nil && !errors.Is(err, io.EOF) {
			cause = err
		}
		events = append(events, decoder.Close(cause)...)
		if err := ir.ValidateStream(events); err != nil {
			t.Fatalf("invalid stream: %v\nevents=%+v", err, events)
		}
		encoder := NewStreamEncoder(ir.ClientView{Model: "alias"})
		for _, event := range events {
			if _, _, err := encoder.Encode(event); err != nil {
				t.Fatalf("encode %+v: %v", event, err)
			}
		}
	})
}

func FuzzResponseDecode(f *testing.F) {
	for _, seed := range []string{
		`{"status":"completed","steps":[{"type":"model_output","content":[{"type":"text","text":"x"}]}],"usage":{"total_input_tokens":3}}`,
		`{"status":"requires_action","steps":[{"type":"function_call","name":"f","arguments":[]},{"type":"google_search_call"}]}`,
		`{"status":"failed"}`, `{"error":{"code":"x"}}`, "",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = Observe(data)
		response, err := DecodeResponse(data)
		if err != nil {
			return
		}
		if err := ir.ValidateResponse(response); err != nil {
			t.Fatalf("invalid response: %v", err)
		}
	})
}

// FuzzRequestDecode also encodes every accepted request: the refusal list is only
// complete if the upstream body always asks for no storage.
func FuzzRequestDecode(f *testing.F) {
	for _, seed := range []string{
		`{"model":"m","input":"hi"}`,
		`{"model":"m","input":[{"type":"user_input","content":"a"},{"type":"thought","signature":"S"},{"type":"function_call","id":"c","name":"f","arguments":{}},{"type":"function_result","call_id":"c","result":"r"}],"tools":[{"type":"function","name":"f"}]}`,
		`{"model":"m","input":{"type":"text","text":"a"},"generation_config":{"tool_choice":"any","thinking_level":"low"},"response_format":[{"type":"text","mime_type":"application/json"}]}`,
		`{"model":"m","input":"hi","store":true}`, "",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		request, err := DecodeRequest(data)
		if err != nil {
			return
		}
		if err := ir.Validate(request); err != nil {
			t.Fatalf("invalid request: %v", err)
		}
		body, _, err := EncodeRequest(request, ir.Dialect{})
		if err != nil {
			t.Fatalf("encode accepted request: %v", err)
		}
		if !bytes.Contains(body, []byte(`"store":false`)) {
			t.Fatalf("storage not refused: %s", body)
		}
	})
}
