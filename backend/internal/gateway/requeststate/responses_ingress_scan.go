package requeststate

import (
	"context"
	"runtime"
	"strings"
	"unsafe"
	"weak"

	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol/openai"
	"github.com/TokenFlux/TokenRouter/internal/protocol/wirejson"
)

// responses_ingress_scan.go extracts Responses admission and validation fields
// in one root-object pass and caches the detached result on BodyValidationMemo.
// Entries key on weak backing-slice pointers plus length, so replacing a body
// with a newly allocated slice never reuses stale scalars and superseded bodies
// are not kept alive by the memo. Cloned scalar strings hold no references into
// request body storage.

const bodyFieldScanMemoCap = 4

// ResponsesIngressFields holds detached first-occurrence root field evidence
// for one Responses request body.
type ResponsesIngressFields struct {
	// Model is the cloned first top-level model string when ModelIsString.
	Model string
	// ModelExists reports whether a top-level model member was present.
	ModelExists bool
	// ModelIsString reports whether the first model member is a JSON string.
	ModelIsString bool
	// Stream and StreamValid mirror ParseOpenAICompatibleStream.
	Stream      bool
	StreamValid bool
	// ServiceTier and ServiceTierErr mirror ValidateServiceTierField.
	ServiceTier    string
	ServiceTierErr error
	// PreviousResponseID is trimmed and detached from body storage.
	PreviousResponseID string
	// UltraEffort reports an unsupported ultra value at any known effort path.
	UltraEffort bool
}

type bodyFieldScanEntry struct {
	data   weak.Pointer[byte]
	len    int
	fields ResponsesIngressFields
	valid  bool
}

type bodyFieldScanCache struct {
	entries [bodyFieldScanMemoCap]bodyFieldScanEntry
	next    int
	runs    int
}

func (c *bodyFieldScanCache) clearLocked() {
	clear(c.entries[:])
	c.next = 0
}

// ScanResponsesIngress returns root admission fields for body, reusing a cached
// result on ctx's BodyValidationMemo for the exact same slice when present and
// otherwise scanning top-level keys once and caching the detached outcome.
func ScanResponsesIngress(ctx context.Context, body []byte) ResponsesIngressFields {
	memo := bodyValidationMemoFromContext(ctx)
	if memo == nil || len(body) == 0 {
		return scanResponsesIngressFields(body)
	}
	ptr := unsafe.SliceData(body)
	n := len(body)

	memo.mu.Lock()
	for i := range memo.fieldScans.entries {
		e := memo.fieldScans.entries[i]
		if e.valid && e.len == n && e.data.Value() == ptr {
			fields := e.fields
			memo.mu.Unlock()
			runtime.KeepAlive(body)
			return fields
		}
	}
	memo.mu.Unlock()

	fields := scanResponsesIngressFields(body)
	entry := bodyFieldScanEntry{data: weak.Make(ptr), len: n, fields: fields, valid: true}

	memo.mu.Lock()
	memo.fieldScans.runs++
	placed := false
	for i := range memo.fieldScans.entries {
		if !memo.fieldScans.entries[i].valid || memo.fieldScans.entries[i].data.Value() == nil {
			memo.fieldScans.entries[i] = entry
			placed = true
			break
		}
	}
	if !placed {
		memo.fieldScans.entries[memo.fieldScans.next] = entry
		memo.fieldScans.next = (memo.fieldScans.next + 1) % bodyFieldScanMemoCap
	}
	memo.mu.Unlock()
	runtime.KeepAlive(body)
	return fields
}

// BodyFieldScanRuns returns uncached multi-field root scans executed through
// ctx's BodyValidationMemo. Nil or unmarked contexts return zero.
func BodyFieldScanRuns(ctx context.Context) int {
	memo := bodyValidationMemoFromContext(ctx)
	if memo == nil {
		return 0
	}
	memo.mu.Lock()
	runs := memo.fieldScans.runs
	memo.mu.Unlock()
	return runs
}

func scanResponsesIngressFields(body []byte) ResponsesIngressFields {
	out := ResponsesIngressFields{StreamValid: true}
	if len(body) == 0 {
		return out
	}
	const (
		seenModel uint16 = 1 << iota
		seenStream
		seenTier
		seenPrevID
		seenReasoning
		seenReasoningTop
		seenOutputConfig
		seenGenConfig
		seenGenConfigSnake
		seenResponse
		seenSession
	)
	var (
		seen                                                     uint16
		modelVal                                                 gjson.Result
		streamVal                                                gjson.Result
		tierVal                                                  gjson.Result
		prevVal                                                  gjson.Result
		reasoningVal, reasoningTopVal, outputConfigVal           gjson.Result
		genConfigVal, genConfigSnakeVal, responseVal, sessionVal gjson.Result
	)
	wirejson.ParseView(body).ForEach(func(key, value gjson.Result) bool {
		switch key.Str {
		case "model":
			if seen&seenModel == 0 {
				seen |= seenModel
				modelVal = value
			}
		case "stream":
			if seen&seenStream == 0 {
				seen |= seenStream
				streamVal = value
			}
		case "service_tier":
			if seen&seenTier == 0 {
				seen |= seenTier
				tierVal = value
			}
		case "previous_response_id":
			if seen&seenPrevID == 0 {
				seen |= seenPrevID
				prevVal = value
			}
		case "reasoning":
			if seen&seenReasoning == 0 {
				seen |= seenReasoning
				reasoningVal = value
			}
		case "reasoning_effort":
			if seen&seenReasoningTop == 0 {
				seen |= seenReasoningTop
				reasoningTopVal = value
			}
		case "output_config":
			if seen&seenOutputConfig == 0 {
				seen |= seenOutputConfig
				outputConfigVal = value
			}
		case "generationConfig":
			if seen&seenGenConfig == 0 {
				seen |= seenGenConfig
				genConfigVal = value
			}
		case "generation_config":
			if seen&seenGenConfigSnake == 0 {
				seen |= seenGenConfigSnake
				genConfigSnakeVal = value
			}
		case "response":
			if seen&seenResponse == 0 {
				seen |= seenResponse
				responseVal = value
			}
		case "session":
			if seen&seenSession == 0 {
				seen |= seenSession
				sessionVal = value
			}
		}
		return true
	})

	if modelVal.Exists() {
		out.ModelExists = true
		if modelVal.Type == gjson.String {
			out.ModelIsString = true
			out.Model = strings.Clone(modelVal.String())
		}
	}
	if streamVal.Exists() {
		if streamVal.Type == gjson.True || streamVal.Type == gjson.False {
			out.Stream = streamVal.Bool()
		} else {
			out.StreamValid = false
		}
	}
	out.ServiceTier, out.ServiceTierErr = openai.ValidateServiceTierResult(tierVal)
	out.PreviousResponseID = strings.Clone(strings.TrimSpace(prevVal.String()))
	for _, effort := range []string{
		reasoningVal.Get("effort").String(),
		reasoningTopVal.String(),
		outputConfigVal.Get("effort").String(),
		genConfigVal.Get("thinkingConfig.thinkingLevel").String(),
		genConfigSnakeVal.Get("thinking_config.thinking_level").String(),
		responseVal.Get("reasoning.effort").String(),
		responseVal.Get("reasoning_effort").String(),
		sessionVal.Get("reasoning.effort").String(),
		sessionVal.Get("reasoning_effort").String(),
	} {
		if strings.EqualFold(strings.TrimSpace(effort), "ultra") {
			out.UltraEffort = true
			break
		}
	}
	return out
}
