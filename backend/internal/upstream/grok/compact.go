package grok

import (
	"fmt"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol/convert"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
	"github.com/TokenFlux/TokenRouter/internal/protocol/openai"
)

// compact.go binds the shared summary instruction and the ID generator to the
// Responses compaction conversion.

// BuildGrokCompactRequestBody requests a summary after the original history.
func (BodyCodec) BuildGrokCompactRequestBody(body []byte) ([]byte, error) {
	return convert.CompactRequest(body, convert.CompactionSummaryPrompt)
}

// ConvertGrokResponseToOpenAICompact returns a resumable compaction and
// counts any earlier encrypted states displaced by the final one.
func (m BodyCodec) ConvertGrokResponseToOpenAICompact(body []byte) ([]byte, []ir.Loss, error) {
	return convert.CompactResponse(body, m.NewID)
}

// CompactRetryLosses accounts for nonempty tokens only when the encrypted
// replay trimmer has actually replaced the request. It removes all reasoning
// and compaction ciphertexts, leaving unrelated tool data intact.
func CompactRetryLosses(body []byte) []ir.Loss {
	input := gjson.GetBytes(body, "input")
	items := input.Array()
	if input.IsObject() {
		items = []gjson.Result{input}
	}
	var losses []ir.Loss
	for i, item := range items {
		typ := strings.TrimSpace(item.Get("type").String())
		if typ != "reasoning" && !openai.IsCompactionItemType(typ) {
			continue
		}
		if token := item.Get("encrypted_content"); token.Type == gjson.String && strings.TrimSpace(token.Str) != "" {
			losses = append(losses, ir.Loss{Kind: ir.LossReplayTokenDropped, Path: fmt.Sprintf("input[%d].encrypted_content", i)})
		}
	}
	return losses
}
