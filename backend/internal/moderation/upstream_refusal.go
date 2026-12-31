package moderation

import (
	"context"
	"fmt"
	"strings"
)

// upstream_refusal.go records requests whose content an upstream refused, so
// administrators see them in the risk center.

// contentModerationModeLogOnly labels rows written as evidence, outside the
// configured review mode.
const contentModerationModeLogOnly = "risk_control_log_only"

// UpstreamRefusal describes one request whose content was refused upstream.
type UpstreamRefusal struct {
	Request  ContentModerationCheckInput // caller attribution; its body is not read
	Prompt   string                      // original prompt text
	Action   string                      // image_safety or upstream_safety
	Category string                      // refusal category; empty uses Action

	Status    int    // upstream HTTP status
	Type      string // upstream error type
	Code      string // upstream error code
	Message   string // upstream error text
	RequestID string // upstream request identity
}

// RecordUpstreamRefusal stores a refusal as a flagged log row when risk control is on
// and the group and model are in review scope. Upstream checks have false
// positives, so the row is evidence only: it is not counted toward a ban, no hash
// is stored and no mail is sent. The review switch, mode and sample rate do not
// apply, as for Cyber warnings.
func (s *ContentModerationService) RecordUpstreamRefusal(ctx context.Context, refusal UpstreamRefusal) error {
	if s == nil || s.settingRepo == nil || s.repo == nil {
		return nil
	}
	snapshot, err := s.loadRuntimeSnapshot(ctx)
	if err != nil {
		return err
	}
	if snapshot == nil || !snapshot.riskControlEnabled || snapshot.config == nil ||
		!snapshot.includesGroup(refusal.Request.GroupID) || !snapshot.includesModel(refusal.Request.Model) {
		return nil
	}
	content := ContentModerationInput{Text: strings.TrimSpace(refusal.Prompt)}
	detail := sanitizeContentModerationExcerpt(refusal.detail(), maxModerationExcerptRunes*4)
	category := refusal.Action
	if refusal.Category != "" {
		category += ":" + refusal.Category
	}
	log := s.buildStructuredLog(refusal.Request, snapshot.config, refusal.Action, true, category, 1, nil, content, nil, nil, detail, nil)
	log.Mode = contentModerationModeLogOnly
	return s.repo.CreateLog(ctx, log)
}

// detail puts the upstream evidence on one line and the message below it.
func (r UpstreamRefusal) detail() string {
	parts := []string{fmt.Sprintf("upstream_status=%d", r.Status)}
	for _, field := range [][2]string{{"type", r.Type}, {"code", r.Code}, {"upstream_request_id", r.RequestID}} {
		if value := strings.TrimSpace(field[1]); value != "" {
			parts = append(parts, field[0]+"="+value)
		}
	}
	return strings.TrimSpace(strings.Join(parts, " ") + "\n" + strings.TrimSpace(r.Message))
}
