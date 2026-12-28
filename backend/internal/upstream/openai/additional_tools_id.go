package openai

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// additional_tools_id.go keeps the ids of additional_tools declarations. The
// Codex HTTP endpoint accepts only the compact form of Codex's UUID ids.

// compactAdditionalToolsID turns at_<8-4-4-4-12 hex> into at_<32 hex>. Every
// other id is opaque and returned unchanged.
func compactAdditionalToolsID(id string) string {
	uuid, ok := strings.CutPrefix(id, "at_")
	if !ok || len(uuid) != 36 || uuid[8] != '-' || uuid[13] != '-' || uuid[18] != '-' || uuid[23] != '-' {
		return id
	}
	compact := strings.ReplaceAll(uuid, "-", "")
	if raw, err := hex.DecodeString(compact); err != nil || len(raw) != 16 {
		return id
	}
	return "at_" + compact
}

// additionalToolsIDMappings maps each declaration id that changes to its
// compact form, so references to it can follow.
func additionalToolsIDMappings(input []any) map[string]string {
	mappings := map[string]string{}
	for _, raw := range input {
		item, _ := raw.(map[string]any)
		if id, _ := item["id"].(string); item["type"] == "additional_tools" {
			if compact := compactAdditionalToolsID(id); compact != id {
				mappings[id] = compact
			}
		}
	}
	return mappings
}

// CompactAdditionalToolsIDsBody applies the compact form to declarations and
// their references in an encoded HTTP request. WebSocket frames must keep the
// client's ids: after a prewarm the upstream closes a turn whose ids changed.
func CompactAdditionalToolsIDsBody(body []byte) ([]byte, bool, error) {
	if !bytes.Contains(body, []byte(`"at_`)) {
		return body, false, nil
	}
	items := gjson.GetBytes(body, "input").Array()
	mappings := map[string]string{}
	for _, item := range items {
		if id := item.Get("id").String(); item.Get("type").String() == "additional_tools" {
			if compact := compactAdditionalToolsID(id); compact != id {
				mappings[id] = compact
			}
		}
	}
	next := body
	for i, item := range items {
		compact := mappings[item.Get("id").String()]
		if typ := item.Get("type").String(); compact == "" || typ != "additional_tools" && typ != "item_reference" {
			continue
		}
		var err error
		if next, err = sjson.SetBytes(next, fmt.Sprintf("input.%d.id", i), compact); err != nil {
			return body, false, fmt.Errorf("compact additional_tools id: %w", err)
		}
	}
	return next, len(mappings) > 0, nil
}
