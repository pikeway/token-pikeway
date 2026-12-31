package moderation

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestRecordUpstreamRefusalKeepsEvidenceOnly checks that a refusal is stored with its
// caller, prompt and redacted upstream evidence, without a violation, ban or mail,
// even though the review itself is switched off.
func TestRecordUpstreamRefusalKeepsEvidenceOnly(t *testing.T) {
	groupID := int64(7)
	svc, repo := newContentModerationModelFilterTestService(t, &ContentModerationConfig{Enabled: false, Mode: ContentModerationModeOff, AllGroups: true, AutoBanEnabled: true, BanThreshold: 1, EmailOnHit: true, ViolationWindowHours: 24})
	t.Cleanup(func() { require.NoError(t, svc.StopContext(context.Background())) })
	refusal := UpstreamRefusal{
		Request: ContentModerationCheckInput{RequestID: "req-1", UserID: 11, APIKeyID: 12, GroupID: &groupID, Provider: "openai", Model: "gpt-image-2"},
		Action:  ContentModerationActionImageSafety, Prompt: " a prompt ", Status: 400, Type: "image_generation_user_error", Code: "moderation_blocked", RequestID: "up-1",
		Message: "rejected by the safety system, key sk-" + strings.Repeat("a", 40),
	}
	require.NoError(t, svc.RecordUpstreamRefusal(t.Context(), refusal))

	logs := repo.snapshotLogs()
	require.Len(t, logs, 1)
	log := logs[0]
	require.Equal(t, "image_safety", log.Action)
	require.Equal(t, "risk_control_log_only", log.Mode)
	require.True(t, log.Flagged)
	require.Equal(t, int64(11), *log.UserID)
	require.Equal(t, "req-1", log.RequestID)
	require.Equal(t, "a prompt", log.InputExcerpt)
	require.Contains(t, log.Error, "upstream_status=400 type=image_generation_user_error code=moderation_blocked upstream_request_id=up-1\nrejected by the safety system")
	require.NotContains(t, log.Error, strings.Repeat("a", 40))
	require.Zero(t, log.ViolationCount)
	require.False(t, log.AutoBanned)
	require.False(t, log.EmailSent)
}

// TestRecordUpstreamRefusalFollowsScope checks that a group outside the review scope
// leaves no row.
func TestRecordUpstreamRefusalFollowsScope(t *testing.T) {
	groupID := int64(8)
	svc, repo := newContentModerationModelFilterTestService(t, &ContentModerationConfig{Mode: ContentModerationModeObserve, GroupIDs: []int64{7}})
	t.Cleanup(func() { require.NoError(t, svc.StopContext(context.Background())) })
	require.NoError(t, svc.RecordUpstreamRefusal(t.Context(), UpstreamRefusal{Request: ContentModerationCheckInput{GroupID: &groupID}, Status: 400}))
	require.Empty(t, repo.snapshotLogs())
}
