package gemini

// tool_wave.go correlates functionCall and functionResponse parts. Gemini makes
// their identifiers optional on either side and lets a client spread parallel
// calls, or their responses, over several contents entries, while the protocols
// a request is converted to require one identifier shared by both.

// ToolPart identifies one functionCall or functionResponse.
type ToolPart struct {
	Name string // function name
	// ID is the identifier the client sent, or a placeholder when Derived is set.
	// Pairing replaces it when the other side determines the identifier.
	ID      string
	Derived bool // the client sent no identifier
	Paired  bool // set once the opposite part is known
}

// ToolWaves pairs the tool parts of a request read in wire order. A wave holds
// the calls of consecutive model contents and the responses in the user contents
// after them. The zero value is ready to use.
type ToolWaves struct {
	calls, responses []*ToolPart
	stated           map[string]bool // identifiers of calls the client stated, in every wave so far
	answering        bool            // the wave has reached its user contents
}

// BeginContent announces the next contents entry. A model entry after a user
// entry starts a new wave, so calls left unanswered stay out of later ones.
func (w *ToolWaves) BeginContent(model bool) {
	if model && w.answering {
		w.Settle()
	}
	w.answering = !model
}

// AddCall adds a functionCall of the current contents entry.
func (w *ToolWaves) AddCall(call *ToolPart) {
	w.calls = append(w.calls, call)
	if !call.Derived {
		w.state(call.ID)
	}
}

// AddResponse adds a functionResponse of the current contents entry.
func (w *ToolWaves) AddResponse(response *ToolPart) {
	w.responses = append(w.responses, response)
}

// Settle pairs the current wave. Call it after the last contents entry.
//
// Responses naming a known call claim it first, so an earlier response without
// an identifier cannot take that call. The others claim the remaining calls of
// the same function in order: a response without identifier takes the one of its
// call, and a call without identifier takes the one of its response. Parts that
// find no counterpart keep the ID they were added with.
func (w *ToolWaves) Settle() {
	var unmatched []*ToolPart
	for _, response := range w.responses {
		call := w.unanswered(func(call *ToolPart) bool { return call.ID == response.ID })
		if response.Derived || call == nil {
			unmatched = append(unmatched, response)
			continue
		}
		call.Paired, response.Paired = true, true
		w.state(response.ID)
	}
	for _, response := range unmatched {
		if !response.Derived && w.stated[response.ID] {
			continue // repeats an answer or answers an earlier wave
		}
		call := w.unanswered(func(call *ToolPart) bool {
			return call.Name == response.Name && (response.Derived || call.Derived)
		})
		if call == nil {
			continue
		}
		call.Paired, response.Paired = true, true
		if response.Derived {
			response.ID = call.ID
		} else {
			call.ID = response.ID
			w.state(response.ID)
		}
	}
	w.calls, w.responses = nil, nil
}

func (w *ToolWaves) state(id string) {
	if w.stated == nil {
		w.stated = make(map[string]bool)
	}
	w.stated[id] = true
}

// unanswered returns the first call without a response that satisfies match.
func (w *ToolWaves) unanswered(match func(*ToolPart) bool) *ToolPart {
	for _, call := range w.calls {
		if !call.Paired && match(call) {
			return call
		}
	}
	return nil
}
