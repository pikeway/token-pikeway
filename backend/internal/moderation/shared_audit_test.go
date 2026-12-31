package moderation

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

// textAudit builds a one-chunk text audit input.
func textAudit(text string) ContentModerationInput {
	return ContentModerationInput{Text: text, Items: []ContentModerationInputItem{{Type: ContentModerationItemTypeText, Text: text}}}
}

// TestSharedAuditRemembersCompleteCleanResults checks which synchronous audits
// spare a second external call.
func TestSharedAuditRemembersCompleteCleanResults(t *testing.T) {
	var calls atomic.Int64
	score, status := 0.1, http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(moderationAPIResponse{Results: []moderationAPIResult{{CategoryScores: map[string]float64{"sexual": score}}}})
	}))
	defer server.Close()

	newConfig := func() *ContentModerationConfig {
		cfg := defaultContentModerationConfig()
		cfg.Enabled, cfg.Mode, cfg.BaseURL, cfg.APIKeys, cfg.RetryCount, cfg.RecordNonHits = true, ContentModerationModePreBlock, server.URL, []string{"sk-test"}, 0, false
		return cfg
	}
	check := func(svc *ContentModerationService, cfg *ContentModerationConfig, text string) *ContentModerationDecision {
		return svc.checkSync(context.Background(), ContentModerationCheckInput{}, cfg, textAudit(text), "hash", nil, true)
	}
	newService := func() *ContentModerationService {
		calls.Store(0)
		return newTestModeration(&contentModerationTestSettingRepo{}, &contentModerationTestRepo{}, &contentModerationTestHashCache{}, nil, nil, nil, nil)
	}

	t.Run("clean", func(t *testing.T) {
		svc, cfg := newService(), newConfig()
		require.True(t, check(svc, cfg, "hello").Allowed)
		require.True(t, check(svc, cfg, "hello").Allowed)
		require.EqualValues(t, 1, calls.Load())
		check(svc, cfg, "other")
		require.EqualValues(t, 2, calls.Load())
		cfg.Thresholds["sexual"] = 0.05
		require.True(t, check(svc, cfg, "hello").Blocked, "a stricter threshold must not reuse the clean result")
	})
	t.Run("recorded non-hits", func(t *testing.T) {
		svc, cfg := newService(), newConfig()
		cfg.RecordNonHits = true
		check(svc, cfg, "hello")
		check(svc, cfg, "hello")
		require.EqualValues(t, 2, calls.Load())
	})
	t.Run("hit", func(t *testing.T) {
		score = 0.99
		defer func() { score = 0.1 }()
		svc, cfg := newService(), newConfig()
		require.True(t, check(svc, cfg, "hello").Blocked)
		require.True(t, check(svc, cfg, "hello").Blocked)
		require.EqualValues(t, 2, calls.Load())
	})
	t.Run("failed audit", func(t *testing.T) {
		status = http.StatusBadRequest
		defer func() { status = http.StatusOK }()
		svc, cfg := newService(), newConfig()
		check(svc, cfg, "hello")
		before := calls.Load()
		check(svc, cfg, "hello")
		require.Greater(t, calls.Load(), before)
	})
}

// TestAuditKeyFramesFields checks that text cannot take the key of an image
// audit, and that a remote image has no key.
func TestAuditKeyFramesFields(t *testing.T) {
	cfg := defaultContentModerationConfig()
	image := func(reference string) ContentModerationInput {
		return ContentModerationInput{Text: "a", ImageItems: []ContentModerationImage{{Reference: reference}}}
	}
	withImage, ok := newAuditKey(cfg, image("data:image/png;base64,AA=="))
	require.True(t, ok)
	pasted, ok := newAuditKey(cfg, textAudit("adata:image/png;base64,AA=="))
	require.True(t, ok)
	require.NotEqual(t, withImage, pasted)
	_, ok = newAuditKey(cfg, image("https://example.com/a.png"))
	require.False(t, ok)
}

// TestSharedAuditsExpire checks the lifetime and the size limit of the memory.
func TestSharedAuditsExpire(t *testing.T) {
	var audits sharedAudits
	now := time.Now()
	audits.remember(auditKey{1}, now)
	require.True(t, audits.isClean(auditKey{1}, now.Add(cleanAuditTTL-time.Second)))
	require.False(t, audits.isClean(auditKey{1}, now.Add(cleanAuditTTL)))
	for i := range maxCleanAuditEntries + 1 {
		audits.remember(auditKey{2, byte(i), byte(i >> 8)}, now)
	}
	require.LessOrEqual(t, len(audits.clean), maxCleanAuditEntries)
}

// TestSharedAuditSurvivesFirstCaller checks that a waiting check keeps the
// result when the check that started the audit goes away.
func TestSharedAuditSurvivesFirstCaller(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		var svc ContentModerationService
		key := auditKey{9}
		running := svc.audits.running.DoChan(string(key[:]), func() (any, error) {
			<-release
			return &contentModerationAuditResult{SuccessfulUnits: 1, AuditComplete: true}, nil
		})
		ctx, cancel := context.WithCancel(t.Context())
		var wg sync.WaitGroup
		wg.Go(func() {
			result := svc.auditShared(ctx, nil, ContentModerationInput{}, key, false)
			require.Zero(t, result.SuccessfulUnits)
			require.NotEmpty(t, result.FailedUnits)
		})
		synctest.Wait()
		cancel()
		wg.Wait()
		wg.Go(func() {
			result := svc.auditShared(t.Context(), nil, ContentModerationInput{}, key, false)
			require.Equal(t, 1, result.SuccessfulUnits)
		})
		synctest.Wait()
		close(release)
		wg.Wait()
		<-running
	})
}
