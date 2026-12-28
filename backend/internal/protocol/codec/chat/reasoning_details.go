package chat

import (
	"encoding/json/jsontext"

	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// reasoning_details.go carries signed Claude thinking through Chat clients in
// the reasoning_details field that OpenRouter clients already send back.

// Wire labels of an entry that holds signed Claude thinking.
const (
	reasoningDetailType   = "reasoning.encrypted"
	reasoningDetailFormat = "anthropic-claude-v1"
)

// ReasoningDetail is one entry of reasoning_details. Data is a gateway envelope
// with the signature and the exact text it covers.
type ReasoningDetail struct {
	Type   string `json:"type"`   // literal "reasoning.encrypted"
	Data   string `json:"data"`   // sealed thinking block
	Format string `json:"format"` // issuer of the block
	Index  int    `json:"index"`  // position among the thinking blocks of the answer
}

// reasoningDetail returns the entry for r, or false when r holds no sealed
// Claude thinking.
func reasoningDetail(r *ir.Reasoning, index int) (ReasoningDetail, bool) {
	if r == nil || r.Token == nil || !sealedClaudeThinking(r.Token.Data) {
		return ReasoningDetail{}, false
	}
	return ReasoningDetail{Type: reasoningDetailType, Data: r.Token.Data, Format: reasoningDetailFormat, Index: index}, true
}

// DecodeReasoningDetails returns the entries of raw that hold sealed Claude
// thinking. Clients may send anything here, so other values are ignored.
func DecodeReasoningDetails(raw jsontext.Value) []ReasoningDetail {
	var entries []jsontext.Value
	if unmarshalJSONValue(raw, &entries) != nil {
		return nil
	}
	var details []ReasoningDetail
	for _, entry := range entries {
		var detail ReasoningDetail
		if unmarshalJSONValue(entry, &detail) == nil && detail.Type == reasoningDetailType &&
			detail.Format == reasoningDetailFormat && sealedClaudeThinking(detail.Data) {
			details = append(details, detail)
		}
	}
	return details
}

// sealedClaudeThinking reports whether data is an envelope with a Claude signature.
func sealedClaudeThinking(data string) bool {
	carrier, ok := ir.ParseCarrier(data)
	return ok && carrier.Scheme == ir.SchemeAnthropic
}
