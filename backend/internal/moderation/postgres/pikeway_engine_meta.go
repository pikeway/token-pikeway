package postgres

import (
	"encoding/json"

	"github.com/TokenFlux/TokenRouter/internal/moderation"
)

// pikeway_engine_meta.go encodes audit engine provenance without retaining
// request text, provider error bodies or credentials.

func pikewayMarshalEngineMeta(meta *moderation.PikewayEngineMeta) any {
	if meta == nil {
		return nil
	}
	raw, _ := json.Marshal(meta)
	return string(raw)
}

func pikewayDecodeEngineMeta(raw []byte, log *moderation.ContentModerationLog) {
	if len(raw) == 0 {
		return
	}
	var meta moderation.PikewayEngineMeta
	if json.Unmarshal(raw, &meta) == nil && (meta.Engine == moderation.PikewayModerationOpenAI || meta.Engine == moderation.PikewayModerationTypeSafe) {
		log.PikewayEngineMeta = &meta
	}
}
