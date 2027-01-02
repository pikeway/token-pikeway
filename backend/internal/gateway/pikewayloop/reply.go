package pikewayloop

import "github.com/tidwall/gjson"

// reply.go follows one streamed reply. Reasoning, text, and the arguments of
// each tool call are watched apart, because a loop in one of them is hidden by
// progress in another.

const (
	// Channels of a reply.
	Reasoning = "reasoning"
	Text      = "text"
	ToolCall  = "tool call"

	maxOpenCalls = 64 // the upstream picks call indexes, so their number is bounded
)

// Trip describes a loop without quoting the reply.
type Trip struct {
	Channel string // part of the reply that loops
	Kind    string // rule that found it
	Window  int    // lines, sentences, or characters that repeat
}

// Reply watches the stream events of one reply. Calls must not overlap.
type Reply struct {
	reasoning, text prose
	calls           map[int64]*arguments // open tool calls by their index in the stream
}

// Event reads one stream event of any client protocol and reports a loop.
func (r *Reply) Event(body []byte) (Trip, bool) {
	event := gjson.ParseBytes(body)
	switch kind := event.Get("type").String(); kind {
	case "content_block_delta":
		delta := event.Get("delta")
		switch delta.Get("type").String() {
		case "text_delta":
			return r.add(Text, delta.Get("text").String())
		case "thinking_delta":
			return r.add(Reasoning, delta.Get("thinking").String())
		case "input_json_delta":
			return r.arguments(event.Get("index").Int(), delta.Get("partial_json").String(), true)
		}
	case "content_block_stop":
		delete(r.calls, event.Get("index").Int())
	case "response.output_text.delta":
		return r.add(Text, event.Get("delta").String())
	case "response.reasoning_text.delta", "response.reasoning_summary_text.delta":
		return r.add(Reasoning, event.Get("delta").String())
	case "response.function_call_arguments.delta", "response.custom_tool_call_input.delta":
		return r.arguments(event.Get("output_index").Int(), event.Get("delta").String(), kind == "response.function_call_arguments.delta")
	case "response.output_item.done":
		delete(r.calls, event.Get("output_index").Int())
	case "":
		if choices := event.Get("choices"); choices.IsArray() {
			return r.chat(choices.Get("0.delta"))
		}
		return r.gemini(event.Get("candidates.0.content.parts"))
	}
	return Trip{}, false
}

// chat reads the delta of a Chat Completions chunk.
func (r *Reply) chat(delta gjson.Result) (trip Trip, looped bool) {
	for _, field := range [...]string{"reasoning_content", "reasoning"} {
		if value := delta.Get(field); value.Type == gjson.String && value.Str != "" {
			if trip, looped = r.add(Reasoning, value.Str); looped {
				return trip, true
			}
			break // some upstreams send the same reasoning under both names
		}
	}
	if trip, looped = r.add(Text, delta.Get("content").String()); looped {
		return trip, true
	}
	delta.Get("tool_calls").ForEach(func(_, call gjson.Result) bool {
		trip, looped = r.arguments(call.Get("index").Int(), call.Get("function.arguments").String(), true)
		return !looped
	})
	return trip, looped
}

// gemini reads the parts of a Gemini chunk. Its tool calls arrive whole.
func (r *Reply) gemini(parts gjson.Result) (trip Trip, looped bool) {
	parts.ForEach(func(_, part gjson.Result) bool {
		channel := Text
		if part.Get("thought").Bool() {
			channel = Reasoning
		}
		trip, looped = r.add(channel, part.Get("text").String())
		return !looped
	})
	return trip, looped
}

// add appends text to one of the two prose channels.
func (r *Reply) add(channel, text string) (Trip, bool) {
	run := &r.text
	if channel == Reasoning {
		run = &r.reasoning
	}
	trip, looped := run.add(text)
	trip.Channel = channel
	return trip, looped
}

// arguments appends a piece of a tool call's arguments.
func (r *Reply) arguments(index int64, piece string, escaped bool) (Trip, bool) {
	if piece == "" {
		return Trip{}, false
	}
	run := r.calls[index]
	if run == nil {
		if r.calls == nil || len(r.calls) >= maxOpenCalls {
			r.calls = make(map[int64]*arguments)
		}
		run = &arguments{}
		r.calls[index] = run
	}
	trip, looped := run.add(piece, escaped)
	trip.Channel = ToolCall
	return trip, looped
}

// Message explains the stopped reply to the client.
func (t Trip) Message() string {
	return "This reply was stopped: the model's " + t.Channel + " was stuck in a loop and kept repeating the same content. Please try again or rephrase the request."
}
