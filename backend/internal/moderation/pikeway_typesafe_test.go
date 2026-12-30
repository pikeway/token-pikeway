package moderation

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// pikeway_typesafe_test.go covers the local SystemOne wire, failed media,
// redacted errors, incomplete aggregation and independent credential health.
func TestPikewayTypeSafeHTTPAndImages(t *testing.T) {
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		require.Equal(t, "/v1/systemone", r.URL.Path)
		require.Equal(t, "Bearer local-test", r.Header.Get("Authorization"))
		require.Empty(t, r.Header.Get("TypeSafe-Danger-Zone-Images"))
		var request pikewayTypeSafeRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&request))
		require.Equal(t, "jev-latest", request.Model)
		require.Equal(t, "local text", request.State)
		require.Len(t, request.Questions, 13)
		answers := map[string]any{}
		for category := range request.Questions {
			answers[category] = map[string]any{"type": "noul", "noul": 0.01}
		}
		require.NoError(t, json.NewEncoder(w).Encode(map[string]any{"model": "jev-test", "answers": answers}))
	}))
	defer server.Close()
	cfg := defaultContentModerationConfig()
	cfg.normalize()
	cfg.TypeSafe.BaseURL = server.URL
	cfg.TypeSafe.APIKeys = []string{"local-test"}
	cfg.TypeSafe.RetryCount = 0
	cfg = cfg.pikewayEffectiveConfig(PikewayModerationTypeSafe)
	service := newTestModeration(nil, nil, nil, nil, nil, nil, nil)
	content := ContentModerationInput{Text: "local text", ImageItems: []ContentModerationImage{{Reference: "data:image/png;base64,eA=="}}}
	result := service.auditContentModerationInput(t.Context(), cfg, content, true)
	require.Equal(t, int64(1), calls.Load())
	require.Equal(t, 1, result.SuccessfulUnits)
	require.False(t, result.AuditComplete)
	require.Contains(t, result.ErrorText(), "images were not audited")
	require.Equal(t, "jev-test", result.PikewayEngineMeta.Model)
	require.Empty(t, result.FlaggedImageIndexes)
	log := service.buildStructuredLog(ContentModerationCheckInput{UserID: 22, BillingUserID: 11, NoMediaRetention: true}, cfg, ContentModerationActionIncomplete, false, "", 0, result.CategoryScores, content, nil, nil, result.ErrorText(), result)
	require.Equal(t, int64(22), *log.UserID)
	require.Equal(t, int64(11), *log.BillingUserID)
	require.Empty(t, log.InputItems)
	require.Empty(t, log.InputExcerpt)
	require.Empty(t, log.Media)
	require.Equal(t, 1, log.PikewayEngineMeta.SkippedImages)
}

func TestPikewayTypeSafeRejectsInvalidAnswersAndRedactsErrors(t *testing.T) {
	for _, response := range []struct {
		status int
		body   string
	}{
		{401, `secret-and-user-text`},
		{200, `{"model":"jev","answers":{}}`},
		{200, `{"model":"jev","answers":{"harassment":{"type":"noul","noul":1.1}}}`},
		{200, `secret-and-user-text`},
	} {
		t.Run(http.StatusText(response.status)+response.body[:3], func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(response.status)
				_, _ = w.Write([]byte(response.body))
			}))
			defer server.Close()
			cfg := defaultContentModerationConfig()
			cfg.Engine, cfg.BaseURL = PikewayModerationTypeSafe, server.URL
			service := newTestModeration(nil, nil, nil, nil, nil, nil, nil)
			status := 0
			_, err := service.callPikewayTypeSafe(t.Context(), cfg, "secret", "text", &status)
			require.Error(t, err)
			require.NotContains(t, err.Error(), "secret-and-user-text")
		})
	}
}

func TestPikewayTypeSafeCancellationAndProxyFailClose(t *testing.T) {
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		select {
		case <-r.Context().Done():
		case <-time.After(100 * time.Millisecond):
		}
	}))
	defer server.Close()
	cfg := defaultContentModerationConfig()
	cfg.Engine, cfg.BaseURL, cfg.TimeoutMS = PikewayModerationTypeSafe, server.URL, 20
	service := newTestModeration(nil, nil, nil, nil, nil, nil, nil)
	id := int64(9)
	cfg.ProxyID = &id
	_, err := service.callPikewayTypeSafe(t.Context(), cfg, "secret", "text", nil)
	require.Error(t, err)
	require.Zero(t, calls.Load())
	cfg.ProxyID = nil
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = service.callPikewayTypeSafe(ctx, cfg, "secret", "text", nil)
	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, calls.Load())
	// Deadline is also applied to the transport and not only its retry loop.
	started := time.Now()
	_, err = service.callPikewayTypeSafe(t.Context(), cfg, "secret", "text", nil)
	require.Error(t, err)
	require.Less(t, time.Since(started), time.Second)
	require.NotContains(t, strings.ToLower(err.Error()), "secret")
}
