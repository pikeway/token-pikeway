package pikeway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
	"github.com/TokenFlux/TokenRouter/internal/protocol/openai"
	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// codex_auto_reset.go uses a ChatGPT account's reset credits by itself once a
// usage limit is reached. Off by default, per provider. The idea and the setting
// names come from Sub2API.
//
// Credits cannot be given back, so it never uses a second one on a guess: the
// credit is stored before the request, a retry repeats the same credit with the
// same request ID, and another credit is out of reach for an hour.
//
// A second switch, off by default, also uses a credit that would expire unused.
// It waits until shortly before the end, because a reset discards what is left
// of the windows, and it lets a credit go when the windows were not used at all.
// This idea comes from Magpie.

const (
	codexResetScanInterval = time.Minute
	codexResetRecheck      = 10 * time.Minute // after a live query that led to no reset
	codexResetRetry        = 2 * time.Minute  // after an error
	codexResetNextCredit   = time.Hour
	codexResetTimeout      = 50 * time.Second
	codexExpiryLead        = 30 * time.Minute // how long before its end a credit is used
	codexExpiryLook        = 6 * time.Hour    // how often to ask for new credits
	codexExpiryRetry       = time.Hour        // after an error while nothing is urgent
)

var errCodexNoCredit = errors.New("no reset credit left")

type codexResetProviders interface {
	ListByPlatform(ctx context.Context, platform string) ([]provider.Record, error)
	GetByID(ctx context.Context, id int64) (*provider.Record, error)
	UpdateExtra(ctx context.Context, id int64, updates map[string]any) error
}

type codexResetQuota interface {
	QueryUsage(ctx context.Context, id int64) (*openai.OpenAIQuotaUsage, error)
	CachePostResetSnapshot(ctx context.Context, id int64, usage *openai.OpenAIQuotaUsage) error
	ResetCreditTargeted(ctx context.Context, id int64, creditID, requestID string) (*openai.OpenAIQuotaResetResult, error)
}

type codexResetActions interface {
	ResetTargeted(ctx context.Context, id int64, reset func(context.Context, int64) (*openai.OpenAIQuotaResetResult, error)) (*provider.OpenAIQuotaResetOutcome, error)
}

// codexResetState is shown to administrators; the credit only appears as a hash.
type codexResetState struct {
	Status         string    `json:"status"` // available, resetting, success, no_credit, failed
	TriggerWindow  string    `json:"trigger_window,omitempty"`
	AvailableCount int       `json:"available_count"`
	CheckedAt      time.Time `json:"checked_at"`
	ErrorCode      string    `json:"error_code,omitempty"`
	AttemptCredit  string    `json:"attempt_credit_hash,omitempty"`
	AttemptAt      time.Time `json:"attempt_at,omitzero"`
	LastSuccessAt  time.Time `json:"last_success_at,omitzero"`
	NextExpiry     time.Time `json:"next_expires_at,omitzero"` // earliest end of a credit, for the expiry switch
}

type CodexAutoReset struct {
	providers codexResetProviders
	quota     codexResetQuota
	actions   codexResetActions
	now       func() time.Time
	next      map[int64]time.Time // earliest next look; only the loop touches it
	cancel    context.CancelFunc
	done      sync.WaitGroup
}

func NewCodexAutoReset(providers codexResetProviders, quota codexResetQuota, actions codexResetActions) *CodexAutoReset {
	return &CodexAutoReset{providers: providers, quota: quota, actions: actions, now: time.Now, next: map[int64]time.Time{}}
}

// Start runs the scan until Stop.
func (s *CodexAutoReset) Start(context.Context) error {
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.done.Go(func() {
		tick := time.NewTicker(codexResetScanInterval)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				s.runOnce(ctx)
			}
		}
	})
	return nil
}

// Stop cancels a running round and waits for it.
func (s *CodexAutoReset) Stop(ctx context.Context) error {
	if s.cancel == nil {
		return nil
	}
	s.cancel()
	done := make(chan struct{})
	go func() { s.done.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *CodexAutoReset) runOnce(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("codex_auto_reset_panic", "panic", r)
		}
	}()
	records, err := s.providers.ListByPlatform(ctx, capability.PlatformOpenAI)
	if err != nil {
		slog.Warn("codex_auto_reset_list_failed", "error", err)
		return
	}
	for i := range records {
		r := &records[i]
		if ctx.Err() != nil {
			return
		}
		now := s.now()
		if now.Before(s.next[r.ID]) || !codexResetDue(r, now) {
			continue
		}
		one, cancel := context.WithTimeout(ctx, codexResetTimeout)
		wait, err := s.handle(one, r.ID)
		cancel()
		if err != nil && !codexLimitReached(r, now) && !codexExpiryNear(codexResetStateOf(r), now) {
			wait = codexExpiryRetry
		}
		s.next[r.ID] = s.now().Add(wait)
		if err != nil && ctx.Err() == nil {
			slog.Warn("codex_auto_reset_failed", "provider_id", r.ID, "error", err)
		}
	}
}

// codexResetAllowed reports whether credits of this provider may be used at all.
func codexResetAllowed(r *provider.Record) bool {
	if r == nil || !r.IsOpenAIOAuth() || r.Status != provider.StatusActive || !r.Schedulable || r.PikewayUserOff() {
		return false
	}
	// Only a real true may spend credits, not "true" or 1 from imported data.
	on, _ := r.Extra[provider.PikewayCodexResetEnabledKey].(bool)
	return on
}

// codexResetBeforeExpiry reports whether a credit about to expire may be used.
func codexResetBeforeExpiry(r *provider.Record) bool {
	if !codexResetAllowed(r) {
		return false
	}
	on, _ := r.Extra[provider.PikewayCodexResetExpiryKey].(bool)
	return on
}

// codexExpiryNear reports whether a known credit ends within the lead.
func codexExpiryNear(state codexResetState, now time.Time) bool {
	return !state.NextExpiry.IsZero() && !now.Before(state.NextExpiry.Add(-codexExpiryLead))
}

// codexWindowsUsed reports whether a reset would give anything back.
func codexWindowsUsed(extra map[string]any) bool {
	for _, window := range []string{"5h", "7d"} {
		if used, known := provider.ResolveProviderExtraNumber(extra, "codex_"+window+"_used_percent"); known && used > 0 {
			return true
		}
	}
	return false
}

// codexFirstExpiry returns when the next of credits ends, ignoring the one whose
// ID is used. Zero means that none is known to end.
func codexFirstExpiry(credits []openai.OpenAIRateLimitResetCreditDetail, used string, now time.Time) (first time.Time) {
	for _, credit := range credits {
		ends, err := time.Parse(time.RFC3339, credit.ExpiresAt)
		if err != nil || credit.ID == "" || credit.ID == used || !ends.After(now) {
			continue
		}
		if first.IsZero() || ends.Before(first) {
			first = ends.UTC()
		}
	}
	return first
}

// codexResetRule returns the usage (0-1) at which each window triggers; a window
// that must not trigger is absent.
func codexResetRule(r *provider.Record) map[string]float64 {
	if !codexResetAllowed(r) {
		return nil
	}
	rule := map[string]float64{}
	for window, keys := range map[string][2]string{
		"5h": {provider.PikewayCodexReset5hThresholdKey, provider.PikewayCodexReset5hDisabledKey},
		"7d": {provider.PikewayCodexReset7dThresholdKey, provider.PikewayCodexReset7dDisabledKey},
	} {
		if off, _ := r.Extra[keys[1]].(bool); off {
			continue
		}
		limit, ok := provider.ResolveProviderExtraNumber(r.Extra, keys[0])
		if !ok || !(limit > 0 && limit <= 1) {
			limit = 1
		}
		rule[window] = limit
	}
	return rule
}

// codexResetReached names the windows at their limit according to extra.
func codexResetReached(extra map[string]any, rule map[string]float64, now time.Time) string {
	var hit []string
	for _, window := range []string{"5h", "7d"} {
		limit, on := rule[window]
		used, known := provider.ResolveProviderExtraNumber(extra, "codex_"+window+"_used_percent")
		if on && known && used/100 >= limit && !provider.OpenAIQuotaWindowReset(extra, window, now) {
			hit = append(hit, window)
		}
	}
	return strings.Join(hit, "+")
}

// codexResetDue uses only stored data, so accounts below their limits cause no
// requests to OpenAI, except a rare look for credits with the expiry switch.
func codexResetDue(r *provider.Record, now time.Time) bool {
	if codexLimitReached(r, now) {
		return true
	}
	if !codexResetBeforeExpiry(r) {
		return false
	}
	state := codexResetStateOf(r)
	return codexExpiryNear(state, now) || now.Sub(state.CheckedAt) >= codexExpiryLook
}

// codexLimitReached reads the stored usage. A cooldown may be news the snapshot
// does not have yet.
func codexLimitReached(r *provider.Record, now time.Time) bool {
	rule := codexResetRule(r)
	if len(rule) == 0 {
		return false
	}
	return codexResetReached(r.Extra, rule, now) != "" || r.RateLimitResetAt != nil && now.Before(*r.RateLimitResetAt)
}

func codexResetStateOf(r *provider.Record) (state codexResetState) {
	raw, err := json.Marshal(r.Extra[provider.PikewayCodexResetStateKey])
	if err != nil || json.Unmarshal(raw, &state) != nil {
		return codexResetState{}
	}
	return state
}

func codexCreditHash(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:12])
}

// pickCodexCredit returns the credit that ends first, or a reason to wait.
func pickCodexCredit(credits []openai.OpenAIRateLimitResetCreditDetail, prior codexResetState, now time.Time) (id, refusal string) {
	pending := prior.AttemptCredit != "" && prior.LastSuccessAt.Before(prior.AttemptAt)
	recent := prior.AttemptCredit != "" && now.Sub(prior.AttemptAt) < codexResetNextCredit
	if recent && !pending {
		return "", "RECENTLY_RESET"
	}
	var first time.Time
	for _, credit := range credits {
		ends, err := time.Parse(time.RFC3339, credit.ExpiresAt)
		if err != nil || credit.ID == "" || !ends.After(now) {
			continue
		}
		if pending {
			if codexCreditHash(credit.ID) == prior.AttemptCredit {
				return credit.ID, ""
			}
			continue
		}
		if id == "" || ends.Before(first) {
			id, first = credit.ID, ends
		}
	}
	switch {
	case id != "":
		return id, ""
	case pending:
		return "", "PREVIOUS_RESET_UNCONFIRMED"
	}
	return "", "CREDIT_DETAILS_MISSING"
}

// handle checks one provider live, uses a credit if a limit is really reached,
// and returns how long to leave the provider alone.
// @project-doc docs/operations/provider_maintenance.md#codex_automatic_reset
func (s *CodexAutoReset) handle(ctx context.Context, id int64) (time.Duration, error) {
	usage, err := s.quota.QueryUsage(ctx, id)
	if err != nil || usage == nil {
		return codexResetRetry, fmt.Errorf("query usage: %w", err)
	}
	if err := s.quota.CachePostResetSnapshot(ctx, id, usage); err != nil {
		slog.Warn("codex_auto_reset_snapshot_failed", "provider_id", id, "error", err)
	}
	r, err := s.providers.GetByID(ctx, id) // the settings may have changed meanwhile
	if err != nil {
		return codexResetRetry, err
	}
	rule, beforeExpiry := codexResetRule(r), codexResetBeforeExpiry(r)
	if len(rule) == 0 && !beforeExpiry {
		return 0, nil
	}
	now := s.now()
	state := codexResetStateOf(r)
	state.CheckedAt, state.ErrorCode, state.Status = now.UTC(), "", "available"
	current := provider.BuildOpenAIAutoResetUsageUpdates(usage, now)
	state.TriggerWindow = codexResetReached(current, rule, now)
	var credits []openai.OpenAIRateLimitResetCreditDetail
	state.AvailableCount = 0
	if usage.RateLimitResetCredits != nil {
		state.AvailableCount, credits = usage.RateLimitResetCredits.AvailableCount, usage.RateLimitResetCredits.Credits
	}
	if state.AvailableCount <= 0 {
		state.Status = "no_credit"
	}
	state.NextExpiry = codexFirstExpiry(credits, "", now)
	if state.TriggerWindow == "" && beforeExpiry && codexExpiryNear(state, now) && codexWindowsUsed(current) {
		state.TriggerWindow = "expiry"
	}
	if state.TriggerWindow == "" || state.AvailableCount <= 0 {
		return codexResetRecheck, s.save(ctx, id, state)
	}
	credit, refusal := pickCodexCredit(credits, state, now)
	if refusal != "" {
		state.Status, state.ErrorCode = "failed", refusal
		return codexResetRecheck, s.save(ctx, id, state)
	}

	state.AttemptCredit, state.AttemptAt = codexCreditHash(credit), now.UTC()
	state.Status = "resetting"
	if err := s.save(ctx, id, state); err != nil {
		return codexResetRetry, err // without the record nothing would stop a second credit
	}
	requestID := uuid.NewSHA1(uuid.NameSpaceURL, fmt.Appendf(nil, "codex-reset:%d:%s", id, state.AttemptCredit)).String()
	outcome, err := s.actions.ResetTargeted(ctx, id, func(ctx context.Context, id int64) (*openai.OpenAIQuotaResetResult, error) {
		result, err := s.quota.ResetCreditTargeted(ctx, id, credit, requestID)
		if err == nil && result != nil && strings.EqualFold(strings.TrimSpace(result.Code), "no_credit") {
			return nil, errCodexNoCredit // nothing was reset, so keep the cooldown
		}
		return result, err
	})
	save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	switch {
	case errors.Is(err, errCodexNoCredit):
		state.Status, state.AvailableCount = "no_credit", 0
		return codexResetRecheck, s.save(save, id, state)
	case err != nil:
		state.Status, state.ErrorCode = "failed", apperror.Reason(err)
		return codexResetRetry, errors.Join(err, s.save(save, id, state))
	}
	state.Status, state.ErrorCode = "success", outcome.WarningCode
	state.LastSuccessAt = s.now().UTC()
	state.NextExpiry = codexFirstExpiry(credits, credit, now)
	state.AvailableCount--
	if outcome.Quota != nil && outcome.Quota.RateLimitResetCredits != nil {
		state.AvailableCount = outcome.Quota.RateLimitResetCredits.AvailableCount
	}
	slog.Info("codex_auto_reset_done", "provider_id", id, "window", state.TriggerWindow, "windows_reset", outcome.WindowsReset, "credits_left", state.AvailableCount, "warning", outcome.WarningCode)
	return codexResetRetry, s.save(save, id, state)
}

func (s *CodexAutoReset) save(ctx context.Context, id int64, state codexResetState) error {
	return s.providers.UpdateExtra(ctx, id, map[string]any{provider.PikewayCodexResetStateKey: state})
}
