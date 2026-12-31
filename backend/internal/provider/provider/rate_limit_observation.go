package provider

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/upstream"
	anthropicupstream "github.com/TokenFlux/TokenRouter/internal/upstream/anthropic"
	"github.com/TokenFlux/TokenRouter/internal/upstream/gemini"
	openaiupstream "github.com/TokenFlux/TokenRouter/internal/upstream/openai"
	"github.com/TokenFlux/TokenRouter/internal/upstream/zhipu"
)

// rate_limit_observation.go translates upstream quota signals into provider
// cooldown and session-window observations. Provider cooldowns use different
// quota signals across platforms. The observer can defer an OpenAI
// OAuth observation to the same-provider recovery window.
//
// Kimi, Zhipu, and DeepSeek balance and coding-window handling precede generic
// reset selection. OpenAI persists plan and quota observations before choosing
// a Codex reset, followed by Anthropic-shaped per-window or aggregate headers
// and platform body resets. Anthropic session-window updates retain a precise
// five-hour reset when the selected provider cooldown comes from a longer
// window. Missing or malformed reset signals use configured fallback handling,
// so durable cooldown and local session timing remain separate observations.

// maxRetryAfterCooldown accepts one day beyond a weekly quota window.
const maxRetryAfterCooldown = 8 * 24 * time.Hour

// RateLimitObserver translates upstream quota and retry signals into provider
// health observations.
type RateLimitObserver struct {
	Health *providercore.HealthService // provider quota health service
	// Plans optionally persists observed OpenAI plan metadata. A nil writer skips
	// plan changes while other quota observations can continue.
	Plans providercore.OpenAIPlanWriter
	// RetryOpenAI optionally admits same-provider recovery for OpenAI OAuth-like
	// records. A true result defers all later persistence in Observe429.
	RetryOpenAI func(*providercore.Record, http.Header, []byte) bool
	// NextGeminiDaily supplies the platform day reset for Gemini-format body
	// parsing. Its use and empty result are decided by that parser.
	NextGeminiDaily func() *int64
}

// Observe429 records reset and quota observations for a nonnil provider after
// retry exclusions. Configure Health for the selected observation
// paths; optional OpenAI retry policy can return before any plan, snapshot, or
// cooldown write.
//
// Kimi, Zhipu, and DeepSeek-specific quota handling wins first, then OpenAI
// plan/snapshot writes and Codex header reset selection. Anthropic unified and
// Retry-After headers come next, with platform body parsing used only when no
// unified reset is present. Every other platform then follows Retry-After.
// Missing or invalid reset text delegates to
// configured fallback cooldown rules.
func (s *RateLimitObserver) Observe429(ctx context.Context, provider *providercore.Record, headers http.Header, responseBody []byte) {
	if provider.Platform == capability.PlatformOpenAI && provider.IsOpenAIOAuthLike() {
		if s.RetryOpenAI != nil && s.RetryOpenAI(provider, headers, responseBody) {
			return
		}
	}
	// Kimi, Zhipu, and DeepSeek balance failures trigger temporary suspension; exhausted
	// Coding Plan windows cool down until the snapshot reset. Other failures continue below.
	if provider.UsesTemporaryBalanceCooldown() {
		if s.observeAPIKeyQuota(ctx, provider, responseBody) {
			return
		}
	}
	// Ollama Cloud's 429 names no window. A usage reading with a full window gives
	// the real end of the limit; otherwise the ordinary handling below applies.
	if until := providercore.OllamaCloudExhaustedUntil(provider, time.Now()); until != nil && s.Health.ApplyObservedRateLimit(ctx, provider, *until) {
		slog.Info("provider_rate_limited", "provider_id", provider.ID, "platform", provider.Platform, "reset_at", *until)
		return
	}
	// Persist plan and quota observations before selecting the cooldown. Those
	// independent observations remain available even when the headers supply no
	// reset and body or fallback handling follows.
	if provider.Platform == capability.PlatformOpenAI {
		providercore.PersistOpenAIObservedPlan(ctx, s.Plans, provider, openaiupstream.ParseUsageLimitPlanType(responseBody), slog.Info, slog.Warn)
		s.PersistCodexSnapshot(ctx, provider, headers)
		if _, resetAt := providercore.OpenAIExhaustedWindow(openaiupstream.ParseCodexRateLimitHeaders(headers), time.Now); resetAt != nil {
			if !s.Health.ApplyObservedRateLimit(ctx, provider, *resetAt) {
				return
			}
			slog.Info("openai_provider_rate_limited", "provider_id", provider.ID, "reset_at", *resetAt)
			return
		}
	}

	// Unified headers separate exhausted quota windows from request-rate limits,
	// so they decide before any platform body is read.
	if provider.Platform == capability.PlatformAnthropic || anthropicupstream.HasUnifiedReset(headers) {
		s.observeAnthropic429(ctx, provider, headers)
		return
	}

	switch provider.Platform {
	case capability.PlatformOpenAI:
		if resetAt := openaiupstream.ParseUsageLimitResetTime(responseBody, time.Now); resetAt != nil {
			// Body reset seconds become an absolute provider recovery deadline.
			resetTime := time.Unix(*resetAt, 0)
			if !s.Health.ApplyObservedRateLimit(ctx, provider, resetTime) {
				return
			}
			slog.Info("provider_rate_limited", "provider_id", provider.ID, "platform", provider.Platform, "reset_at", resetTime, "reset_in", time.Until(resetTime).Truncate(time.Second))
			return
		}
	case capability.PlatformGemini, capability.PlatformAntigravity:
		// Gemini and Antigravity share this error format.
		if resetAt := gemini.ParseGeminiRateLimitResetTime(responseBody, s.NextGeminiDaily); resetAt != nil {
			// Body reset seconds become an absolute provider recovery deadline.
			resetTime := time.Unix(*resetAt, 0)
			if !s.Health.ApplyObservedRateLimit(ctx, provider, resetTime) {
				return
			}
			slog.Info("provider_rate_limited", "provider_id", provider.ID, "platform", provider.Platform, "reset_at", resetTime, "reset_in", time.Until(resetTime).Truncate(time.Second))
			return
		}
	}

	if reset := boundedRetryAfter(headers, time.Now()); reset != nil {
		if s.Health.ApplyObservedRateLimit(ctx, provider, *reset) {
			slog.Info("provider_rate_limited", "provider_id", provider.ID, "platform", provider.Platform, "reset_at", *reset, "reset_in", time.Until(*reset).Truncate(time.Second))
		}
		return
	}

	// No header or platform body supplied a reset. Delegate the remaining
	// cooldown choice to Health so its enabled flag and configured seconds govern
	// this observation.
	s.Health.Apply429Fallback(ctx, provider, "no_reset_time")
}

// observeAnthropic429 applies the cooldown selected from unified and
// Retry-After headers. Only an ended quota window updates the rejected session.
// Responses without a usable reset, including overage rejections and "Extra
// usage required", use the configured cooldown, which administrators can
// disable.
func (s *RateLimitObserver) observeAnthropic429(ctx context.Context, provider *providercore.Record, headers http.Header) {
	result := anthropicupstream.SelectRateLimitReset(headers, time.Now())
	if result == nil {
		slog.Warn("rate_limit_429_no_reset_time",
			"provider_id", provider.ID,
			"platform", provider.Platform,
			"unified_status", headers.Get("anthropic-ratelimit-unified-status"),
			"unified_claim", headers.Get("anthropic-ratelimit-unified-representative-claim"),
			"reason", "no provider-wide reset time in headers")
		s.Health.Apply429Fallback(ctx, provider, "anthropic_no_reset_time")
		return
	}
	if !s.Health.ApplyObservedRateLimit(ctx, provider, result.ResetAt) {
		return
	}
	if result.QuotaWindow {
		// Provider cooldown can follow a weekly window while session accounting still
		// needs the five-hour endpoint.
		windowEnd := result.ResetAt
		if result.FiveHourReset != nil {
			windowEnd = *result.FiveHourReset
		}
		s.Health.UpdateRejectedSessionWindow(ctx, provider, windowEnd)
	}
	slog.Info("anthropic_provider_rate_limited", "provider_id", provider.ID, "quota_window", result.QuotaWindow, "reset_at", result.ResetAt, "reset_in", time.Until(result.ResetAt).Truncate(time.Second))
}

// PersistCodexSnapshot passes parsed Codex quota headers to Health for snapshot
// persistence. Nil observers, health services, records, or headers are skipped.
func (s *RateLimitObserver) PersistCodexSnapshot(ctx context.Context, value *providercore.Record, headers http.Header) {
	if s == nil || s.Health == nil || value == nil || headers == nil {
		return
	}
	s.Health.PersistCodexObservation(ctx, value, openaiupstream.ParseCodexRateLimitHeaders(headers))
}

// observeAPIKeyQuota consumes a Kimi, Zhipu, or DeepSeek insufficient-balance
// body or an exhausted stored quota window and reports whether handling won.
// Other records return false; insufficient-balance classification returns true
// after requesting its health update.
func (s *RateLimitObserver) observeAPIKeyQuota(ctx context.Context, value *providercore.Record, body []byte) bool {
	if !value.UsesTemporaryBalanceCooldown() {
		return false
	}
	if upstream.ResponseIndicatesInsufficientBalance(body) {
		s.Health.ApplyInsufficientBalance(ctx, value, upstream.ExtractErrorMessage(body))
		return true
	}
	if value.IsCodingPlan() {
		if value.Platform == capability.PlatformZhipu {
			if reset := zhipu.StatedQuotaReset(upstream.ExtractErrorMessage(body), time.Now()); reset != nil && s.Health.ApplyObservedRateLimit(ctx, value, *reset) {
				return true
			}
		}
		// A request-rate limit ends within seconds. Leave it to the short default
		// cooldown unless a quota window is nearly used up.
		if upstream.ResponseIndicatesRequestRateLimit(body) && providercore.CodingPlanHasQuota(value) {
			return false
		}
	}
	return s.Health.ApplyCodingPlanQuotaCooldown(ctx, value)
}

// boundedRetryAfter returns the Retry-After deadline unless it exceeds the
// longest quota window, which no rate limit lasts.
func boundedRetryAfter(headers http.Header, now time.Time) *time.Time {
	reset := upstream.RetryAfterResetTime(headers, now)
	if reset == nil || reset.After(now.Add(maxRetryAfterCooldown)) {
		return nil
	}
	return reset
}
