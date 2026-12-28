package pikeway

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/scheduler"
	"github.com/TokenFlux/TokenRouter/internal/usage"
)

// pool_status.go builds a read-only, sanitized view of the upstream pool behind
// each group, for end users of groups an administrator opted in.
//
// Nothing that identifies a provider leaves the server: no id, name, email,
// credentials, proxy or error text. Providers are numbered 1..n inside their
// group by ascending id, so a label stays put while the pool is unchanged.

// SettingKeyPoolStatusVisibleGroups holds the JSON array of group ids whose
// pool is shown to users. Missing or unparsable means no group (fail closed).
const SettingKeyPoolStatusVisibleGroups = "pikeway_pool_status_visible_groups"

// Pool account states shown to users.
const (
	PoolStateAvailable   = "available"   // schedulable, has a free slot
	PoolStateBusy        = "busy"        // schedulable, every slot in use
	PoolStateCooling     = "cooling"     // resting until Until
	PoolStateExhausted   = "exhausted"   // its own spend quota is used up
	PoolStatePaused      = "paused"      // taken out of scheduling by an admin
	PoolStateUserOff     = "user_off"    // switched off by the customer
	PoolStateUnavailable = "unavailable" // credentials broken or expired
)

// Reasons for PoolStateCooling.
const (
	PoolReasonRateLimited = "rate_limited"
	PoolReasonOverloaded  = "overloaded"
	PoolReasonTemporary   = "temporary"
	PoolReasonExpired     = "expired"
	PoolReasonError       = "error"
)

type PoolStatusWindow struct {
	Name string `json:"name"` // 5h, 7d, 7d_oi, ...
	// Scope: the models a window covers, when the vendor meters families apart.
	Scope       string     `json:"scope,omitempty"`      // gemini, 3p, ...
	ScopeName   string     `json:"scope_name,omitempty"` // the vendor's display name
	UsedPercent float64    `json:"used_percent"`
	ResetsAt    *time.Time `json:"resets_at,omitempty"`
	// Reset: the last known window has ended and no new one is known yet.
	Reset bool `json:"reset,omitempty"`
	// Requests and Tokens count what this gateway sent through the account in
	// the current window, by any user. Set only for exclusive groups. Never
	// carries cost: that is the operator's.
	Requests *int64 `json:"requests,omitempty"`
	Tokens   *int64 `json:"tokens,omitempty"`
}

type PoolStatusAccount struct {
	Number int `json:"number"`
	// Key, UserOff and Shared are set only when the group's users may switch.
	Key      string             `json:"key,omitempty"` // opaque handle, see poolAccountKey
	UserOff  bool               `json:"user_off,omitempty"`
	Shared   bool               `json:"shared,omitempty"` // also serves another group
	Platform string             `json:"platform"`
	Kind     string             `json:"kind"`           // subscription | api
	Plan     string             `json:"plan,omitempty"` // Pro, Max, Ultra, ...; raw vendor value for some platforms
	State    string             `json:"state"`
	Reason   string             `json:"reason,omitempty"`
	Until    *time.Time         `json:"until,omitempty"`
	Windows  []PoolStatusWindow `json:"windows"`
	InUse    int                `json:"in_use"`
	Capacity int                `json:"capacity"`
	Waiting  int                `json:"waiting"`
}

type PoolStatusSummary struct {
	Total       int `json:"total"`
	Available   int `json:"available"`
	Busy        int `json:"busy"`
	Cooling     int `json:"cooling"`
	Unavailable int `json:"unavailable"` // exhausted + paused + user_off + unavailable
}

type PoolStatusGroup struct {
	ID       int64               `json:"id"`
	Name     string              `json:"name"`
	Brand    string              `json:"brand,omitempty"` // display brand, may be empty
	Switch   bool                `json:"can_switch"`      // users may switch accounts
	Summary  PoolStatusSummary   `json:"summary"`
	Accounts []PoolStatusAccount `json:"accounts"`
}

type PoolStatusGroupOption struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Brand   string `json:"brand,omitempty"` // display brand, may be empty
	Visible bool   `json:"visible"`
	// UserSwitch: users may switch accounts; only possible for exclusive groups.
	UserSwitch bool `json:"user_switch"`
	Exclusive  bool `json:"exclusive"`
}

type poolAccountLister interface {
	ListAllWithFilters(ctx context.Context, platform, accountType, status, search string, groupID int64, privacyMode string) ([]provider.Record, error)
}

// PoolProviders reads pools and stores customer switches and quota figures.
type PoolProviders interface {
	poolAccountLister
	UpdateExtra(ctx context.Context, id int64, updates map[string]any) error
}

// PoolUsageQueries asks the vendor for a provider's current windows.
type PoolUsageQueries interface {
	GetUsage(ctx context.Context, providerID int64, force ...bool) (*provider.UsageInfo, error)
}

// Settings is the part of the settings store Pikeway features use.
type Settings interface {
	GetMultiple(ctx context.Context, keys []string) (map[string]string, error)
	Set(ctx context.Context, key, value string) error
}

type poolGroupLister interface {
	ListActive(ctx context.Context) ([]routing.Group, error)
}

type poolUserGroups interface {
	GetAvailableGroups(ctx context.Context, userID int64) ([]routing.Group, error)
}

type poolLoadReader interface {
	GetProvidersLoadBatch(ctx context.Context, accounts []scheduler.ProviderWithConcurrency) (map[int64]*scheduler.ProviderLoadInfo, error)
}

type poolUsageReader interface {
	GetProviderWindowStats(ctx context.Context, accountID int64, startTime time.Time) (*usage.ProviderStats, error)
}

type PoolStatusService struct {
	mu       sync.Mutex // serializes changes of the group sets and account switches
	accounts poolAccountLister
	groups   poolGroupLister
	settings Settings
	users    poolUserGroups
	load     poolLoadReader
	usage    poolUsageReader

	updateExtra func(ctx context.Context, accountID int64, updates map[string]any) error
	keySecret   []byte // see poolAccountKey

	// refresh asks the vendor for an account's current windows and stores them.
	refresh   func(ctx context.Context, accountID int64, antigravity bool) error
	refreshMu sync.Mutex
	refreshed map[int64]time.Time // last attempt per account
	goFn      func(name string, fn func()) bool
	now       func() time.Time
}

// NewPoolStatusService builds the pool page service. goFn starts a named
// background task and may refuse it during shutdown.
func NewPoolStatusService(providers PoolProviders, groups poolGroupLister, settings Settings, users poolUserGroups,
	load poolLoadReader, usage poolUsageReader, usageQueries PoolUsageQueries, goFn func(name string, fn func()) bool,
) *PoolStatusService {
	return &PoolStatusService{
		accounts: providers, groups: groups, settings: settings, users: users, load: load, usage: usage, goFn: goFn,
		now: time.Now, updateExtra: providers.UpdateExtra, keySecret: newPoolAccountKeySecret(),
		refresh: func(ctx context.Context, id int64, antigravity bool) error {
			info, err := usageQueries.GetUsage(ctx, id)
			if err != nil || !antigravity {
				return err
			}
			return storePoolAntigravityQuota(ctx, providers.UpdateExtra, id, info, time.Now())
		},
	}
}

// VisibleGroupIDs returns the admin's opted-in groups; any error means none.
func (s *PoolStatusService) VisibleGroupIDs(ctx context.Context) map[int64]bool {
	return s.groupSet(ctx, SettingKeyPoolStatusVisibleGroups)
}

func (s *PoolStatusService) groupSet(ctx context.Context, settingKey string) map[int64]bool {
	out := map[int64]bool{}
	if s == nil || s.settings == nil {
		return out
	}
	vals, err := s.settings.GetMultiple(ctx, []string{settingKey})
	if err != nil {
		return out
	}
	var ids []int64
	if json.Unmarshal([]byte(vals[settingKey]), &ids) != nil {
		return out
	}
	for _, id := range ids {
		if id > 0 {
			out[id] = true
		}
	}
	return out
}

// GroupOptions lists active groups with their visibility, for the admin page.
func (s *PoolStatusService) GroupOptions(ctx context.Context) ([]PoolStatusGroupOption, error) {
	groups, err := s.groups.ListActive(ctx)
	if err != nil {
		return nil, fmt.Errorf("list groups: %w", err)
	}
	visible, granted := s.VisibleGroupIDs(ctx), s.groupSet(ctx, SettingKeyPoolStatusUserSwitchGroups)
	out := make([]PoolStatusGroupOption, 0, len(groups))
	for _, g := range groups {
		out = append(out, PoolStatusGroupOption{ID: g.ID, Name: g.Name, Brand: g.DisplayBrand, Visible: visible[g.ID],
			UserSwitch: userSwitchAllowed(g, visible, granted), Exclusive: g.IsExclusive})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// SetGroupVisible shows or hides one group's pool, keeping the others. Hiding
// also revokes the users' account switch: they would have no page to use it on.
func (s *PoolStatusService) SetGroupVisible(ctx context.Context, groupID int64, visible bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !visible && s.groupSet(ctx, SettingKeyPoolStatusUserSwitchGroups)[groupID] {
		if err := s.changeGroupSet(ctx, SettingKeyPoolStatusUserSwitchGroups, groupID, false); err != nil {
			return err
		}
		if err := s.restoreGroup(ctx, groupID); err != nil {
			return err
		}
	}
	return s.changeGroupSet(ctx, SettingKeyPoolStatusVisibleGroups, groupID, visible)
}

// changeGroupSet adds or removes one group. The caller holds s.mu.
func (s *PoolStatusService) changeGroupSet(ctx context.Context, settingKey string, groupID int64, visible bool) error {
	current := s.groupSet(ctx, settingKey)
	if visible {
		current[groupID] = true
	} else {
		delete(current, groupID)
	}
	ids := make([]int64, 0, len(current))
	for id := range current {
		ids = append(ids, id)
	}
	kept, err := s.saveGroupSet(ctx, settingKey, ids)
	if err != nil {
		return err
	}
	if visible {
		for _, id := range kept {
			if id == groupID {
				return nil
			}
		}
		return ErrPoolStatusUnknownGroup
	}
	return nil
}

// ErrPoolStatusUnknownGroup: the group is not an active group.
var ErrPoolStatusUnknownGroup = fmt.Errorf("unknown or inactive group")

// saveGroupSet replaces a stored set. Unknown ids are dropped.
func (s *PoolStatusService) saveGroupSet(ctx context.Context, settingKey string, ids []int64) ([]int64, error) {
	groups, err := s.groups.ListActive(ctx)
	if err != nil {
		return nil, fmt.Errorf("list groups: %w", err)
	}
	known := make(map[int64]bool, len(groups))
	for _, g := range groups {
		known[g.ID] = true
	}
	seen := map[int64]bool{}
	kept := []int64{}
	for _, id := range ids {
		if known[id] && !seen[id] {
			seen[id] = true
			kept = append(kept, id)
		}
	}
	sort.Slice(kept, func(i, j int) bool { return kept[i] < kept[j] })
	raw, _ := json.Marshal(kept)
	if err := s.settings.Set(ctx, settingKey, string(raw)); err != nil {
		return nil, fmt.Errorf("save setting: %w", err)
	}
	return kept, nil
}

// ForUser returns the pool of every group the user may use and the admin
// opted in. An empty slice means there is nothing to show.
func (s *PoolStatusService) ForUser(ctx context.Context, userID int64) ([]PoolStatusGroup, error) {
	visible := s.VisibleGroupIDs(ctx)
	if len(visible) == 0 || s.users == nil {
		return []PoolStatusGroup{}, nil
	}
	groups, err := s.users.GetAvailableGroups(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("available groups: %w", err)
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].ID < groups[j].ID })
	granted := s.groupSet(ctx, SettingKeyPoolStatusUserSwitchGroups)
	out := []PoolStatusGroup{}
	for _, g := range groups {
		if !visible[g.ID] {
			continue
		}
		pg, err := s.group(ctx, g, userSwitchAllowed(g, visible, granted))
		if err != nil {
			return nil, err
		}
		out = append(out, pg)
	}
	return out, nil
}

func (s *PoolStatusService) group(ctx context.Context, g routing.Group, canSwitch bool) (PoolStatusGroup, error) {
	accounts, err := s.accounts.ListAllWithFilters(ctx, "", "", "", "", g.ID, "")
	if err != nil {
		return PoolStatusGroup{}, fmt.Errorf("list accounts of group %d: %w", g.ID, err)
	}
	pool := make([]provider.Record, 0, len(accounts))
	for _, a := range accounts {
		// Admin-disabled accounts are not part of the pool.
		if a.Status == provider.StatusDisabled {
			continue
		}
		pool = append(pool, a)
	}
	sort.Slice(pool, func(i, j int) bool { return pool[i].ID < pool[j].ID })

	loads := map[int64]*scheduler.ProviderLoadInfo{}
	if s.load != nil && len(pool) > 0 {
		req := make([]scheduler.ProviderWithConcurrency, 0, len(pool))
		for _, a := range pool {
			req = append(req, scheduler.ProviderWithConcurrency{ID: a.ID, MaxConcurrency: a.Concurrency})
		}
		// Load is best effort: without Redis the pool still shows.
		if got, err := s.load.GetProvidersLoadBatch(ctx, req); err == nil && got != nil {
			loads = got
		}
	}

	now := s.now()
	s.refreshEnded(pool, now)
	pg := PoolStatusGroup{ID: g.ID, Name: g.Name, Brand: g.DisplayBrand, Switch: canSwitch, Accounts: make([]PoolStatusAccount, 0, len(pool))}
	for i := range pool {
		pa := poolAccountView(&pool[i], loads[pool[i].ID], now)
		pa.Number = i + 1
		if canSwitch {
			pa.Key = s.poolAccountKey(g.ID, pool[i].ID)
			pa.UserOff = pool[i].PikewayUserOff()
			pa.Shared = poolAccountShared(&pool[i], g.ID)
		}
		if g.IsExclusive {
			s.addWindowUsage(ctx, pool[i].ID, pa.Windows, now)
		}
		pg.Accounts = append(pg.Accounts, pa)
		pg.Summary.Total++
		switch pa.State {
		case PoolStateAvailable:
			pg.Summary.Available++
		case PoolStateBusy:
			pg.Summary.Busy++
		case PoolStateCooling:
			pg.Summary.Cooling++
		default:
			pg.Summary.Unavailable++
		}
	}
	return pg, nil
}

// poolRefreshEvery bounds vendor queries per account: an idle account may have
// no new window to report, however often it is asked.
const poolRefreshEvery = time.Hour

// refreshEnded queries, in the background, the accounts whose known window has
// ended, and Antigravity accounts whose stored quota is old. It runs only while somebody looks at the page; the page's next poll
// shows the result.
func (s *PoolStatusService) refreshEnded(pool []provider.Record, now time.Time) {
	if s.refresh == nil {
		return
	}
	type query struct {
		id          int64
		antigravity bool
	}
	var due []query
	s.refreshMu.Lock()
	if s.refreshed == nil {
		s.refreshed = map[int64]time.Time{}
	}
	for i := range pool {
		a := &pool[i]
		if !poolCanRefresh(a) {
			continue
		}
		if a.Platform == capability.PlatformAntigravity {
			if now.Sub(s.refreshed[a.ID]) >= poolAntigravityRefreshEvery &&
				now.Sub(readPoolAntigravityQuota(a).At) >= poolAntigravityRefreshEvery {
				s.refreshed[a.ID] = now
				due = append(due, query{a.ID, true})
			}
			continue
		}
		if now.Sub(s.refreshed[a.ID]) < poolRefreshEvery {
			continue
		}
		for _, w := range poolWindows(a, now) {
			if w.Reset {
				s.refreshed[a.ID] = now
				due = append(due, query{a.ID, false})
				break
			}
		}
	}
	s.refreshMu.Unlock()
	if len(due) == 0 {
		return
	}
	work := func() {
		defer func() {
			if r := recover(); r != nil {
				slog.Error("pool_status_refresh_panic", "panic", r)
			}
		}()
		for _, q := range due {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			if err := s.refresh(ctx, q.id, q.antigravity); err != nil {
				slog.Warn("pool_status_refresh_failed", "account_id", q.id, "error", err)
			}
			cancel()
		}
	}
	if s.goFn == nil {
		go work()
		return
	}
	s.goFn("PikewayPoolRefresh", work)
}

// poolCanRefresh: Claude and Antigravity OAuth accounts in service. One whose proxy did not
// load is skipped: the usage query would go out from this server's own address.
func poolCanRefresh(a *provider.Record) bool {
	return (a.Platform == capability.PlatformAnthropic || a.Platform == capability.PlatformAntigravity) && a.Type == capability.ProviderTypeOAuth && a.Status == provider.StatusActive &&
		(a.ProxyID == nil || a.Proxy != nil)
}

// poolWindowDurations: windows whose start follows from the reset time. 7d_oi
// is left out on purpose: the usage totals cover every model, not only Fable.
var poolWindowDurations = map[string]time.Duration{
	"5h":     5 * time.Hour,
	"7d":     7 * 24 * time.Hour,
	"weekly": 7 * 24 * time.Hour,
}

// addWindowUsage fills request and token totals, best effort. A window without
// a known current reset time gets none.
func (s *PoolStatusService) addWindowUsage(ctx context.Context, accountID int64, windows []PoolStatusWindow, now time.Time) {
	if s.usage == nil {
		return
	}
	for i := range windows {
		w := &windows[i]
		d, ok := poolWindowDurations[w.Name]
		if !ok || w.ResetsAt == nil || w.Scope != "" { // totals are not per model family
			continue
		}
		start := w.ResetsAt.Add(-d)
		if start.After(now) {
			continue
		}
		stats, err := s.usage.GetProviderWindowStats(ctx, accountID, start)
		if err != nil || stats == nil {
			continue
		}
		requests, tokens := stats.Requests, stats.Tokens
		w.Requests, w.Tokens = &requests, &tokens
	}
}

func poolAccountView(a *provider.Record, load *scheduler.ProviderLoadInfo, now time.Time) PoolStatusAccount {
	pa := PoolStatusAccount{
		Platform: a.Platform,
		Kind:     poolAccountKind(a.Type),
		Plan:     poolAccountPlan(a),
		Capacity: a.Concurrency,
		Windows:  poolWindows(a, now),
	}
	if load != nil {
		pa.InUse = load.CurrentConcurrency
		pa.Waiting = load.WaitingCount
	}
	pa.State, pa.Reason, pa.Until = poolAccountState(a, now)
	if pa.State == PoolStateAvailable && pa.Capacity > 0 && pa.InUse >= pa.Capacity {
		pa.State = PoolStateBusy
	}
	return pa
}

func poolAccountKind(accountType string) string {
	switch accountType {
	case capability.ProviderTypeOAuth, capability.ProviderTypeSetupToken:
		return "subscription"
	default:
		return "api"
	}
}

// poolAccountState mirrors Record.IsSchedulable, naming the first gate that
// holds the account out. Resting gates report the latest time any of them ends.
func poolAccountState(a *provider.Record, now time.Time) (state, reason string, until *time.Time) {
	if !a.IsActive() {
		return PoolStateUnavailable, PoolReasonError, nil
	}
	if a.AutoPauseOnExpired && a.ExpiresAt != nil && !now.Before(*a.ExpiresAt) {
		return PoolStateUnavailable, PoolReasonExpired, nil
	}
	if !a.Schedulable {
		return PoolStatePaused, "", nil
	}
	if a.PikewayUserOff() {
		return PoolStateUserOff, "", nil
	}
	type rest struct {
		reason string
		until  *time.Time
	}
	var latest *rest
	for _, r := range []rest{
		{PoolReasonRateLimited, a.RateLimitResetAt},
		{PoolReasonOverloaded, a.OverloadUntil},
		{PoolReasonTemporary, a.TempUnschedulableUntil},
	} {
		if r.until == nil || !now.Before(*r.until) {
			continue
		}
		if latest == nil || r.until.After(*latest.until) {
			r := r
			latest = &r
		}
	}
	if latest != nil {
		t := *latest.until
		return PoolStateCooling, latest.reason, &t
	}
	if a.IsAPIKeyOrBedrock() && a.IsQuotaExceeded() {
		return PoolStateExhausted, "", nil
	}
	return PoolStateAvailable, "", nil
}

// poolWindows reads the vendor quota windows the scheduler already samples,
// dropping windows whose reset has passed (their reading is stale).
func poolWindows(a *provider.Record, now time.Time) []PoolStatusWindow {
	if a.Platform == capability.PlatformAntigravity {
		return poolAntigravityWindows(a, now)
	}
	out := []PoolStatusWindow{}
	for _, c := range provider.PikewayQuotaWindows(a, now) {
		if c == nil {
			continue
		}
		w := PoolStatusWindow{Name: c.Window, UsedPercent: c.UsedPercent}
		if c.Until != nil && !now.Before(*c.Until) {
			// The window has reset since the last sample: nothing is used.
			w.UsedPercent = 0
			w.Reset = true
		} else if c.Until != nil {
			t := *c.Until
			w.ResetsAt = &t
		}
		out = append(out, w)
	}
	return out
}
