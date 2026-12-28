package pikeway

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/TokenFlux/TokenRouter/internal/provider"
)

// pool_antigravity.go keeps Antigravity quota for the pool page. TokenRouter
// asks Google for it only when an administrator looks and keeps it in memory;
// here the last answer is stored in Extra like the other vendors' windows.

// Google has no push: the stored figures age, so a viewed page asks again.
const poolAntigravityRefreshEvery = 10 * time.Minute

type poolAntigravityWindow struct {
	Window      string     `json:"window"` // 5h, 7d
	Utilization float64    `json:"utilization"`
	ResetsAt    *time.Time `json:"resets_at,omitempty"`
}

type poolAntigravityGroup struct {
	Key     string                  `json:"key"` // gemini, 3p
	Windows []poolAntigravityWindow `json:"windows"`
}

type poolAntigravityQuota struct {
	At     time.Time              `json:"at"`
	Groups []poolAntigravityGroup `json:"groups"`
}

func readPoolAntigravityQuota(a *provider.Record) poolAntigravityQuota {
	var q poolAntigravityQuota
	raw, ok := a.Extra[provider.PikewayAntigravityQuotaExtraKey]
	if !ok {
		return q
	}
	b, err := json.Marshal(raw)
	if err != nil || json.Unmarshal(b, &q) != nil {
		return poolAntigravityQuota{}
	}
	return q
}

func poolAntigravityWindows(a *provider.Record, now time.Time) []PoolStatusWindow {
	out := []PoolStatusWindow{}
	for _, g := range readPoolAntigravityQuota(a).Groups {
		for _, w := range g.Windows {
			pw := PoolStatusWindow{Name: w.Window, Scope: g.Key, UsedPercent: w.Utilization}
			if w.ResetsAt != nil && !now.Before(*w.ResetsAt) {
				pw.UsedPercent, pw.Reset = 0, true
			} else if w.ResetsAt != nil {
				t := *w.ResetsAt
				pw.ResetsAt = &t
			}
			out = append(out, pw)
		}
	}
	return out
}

// poolAntigravityGroups flattens the quota summary of a usage query.
func poolAntigravityGroups(summary *provider.AntigravityQuotaSummary) []poolAntigravityGroup {
	if summary == nil {
		return nil
	}
	var out []poolAntigravityGroup
	for _, family := range []struct {
		key   string
		quota *provider.AntigravityQuotaGroup
	}{{"gemini", summary.Gemini}, {"3p", summary.ClaudeGPT}} {
		if family.quota == nil {
			continue
		}
		g := poolAntigravityGroup{Key: family.key}
		for _, w := range []struct {
			name  string
			quota *provider.AntigravityModelQuota
		}{{"5h", family.quota.FiveHour}, {"7d", family.quota.Weekly}} {
			if w.quota == nil {
				continue
			}
			pw := poolAntigravityWindow{Window: w.name, Utilization: float64(w.quota.Utilization)}
			if at, err := time.Parse(time.RFC3339, w.quota.ResetTime); err == nil {
				pw.ResetsAt = &at
			}
			g.Windows = append(g.Windows, pw)
		}
		if len(g.Windows) > 0 {
			out = append(out, g)
		}
	}
	return out
}

// storePoolAntigravityQuota keeps the previous figures when Google sent none.
func storePoolAntigravityQuota(ctx context.Context, update func(context.Context, int64, map[string]any) error, id int64, info *provider.UsageInfo, now time.Time) error {
	if info == nil {
		return fmt.Errorf("no antigravity usage")
	}
	groups := poolAntigravityGroups(info.AntigravityQuotaSummary)
	if len(groups) == 0 {
		return fmt.Errorf("no antigravity quota summary (error code %q)", info.ErrorCode)
	}
	return update(ctx, id, map[string]any{
		provider.PikewayAntigravityQuotaExtraKey: poolAntigravityQuota{At: now.UTC(), Groups: groups},
	})
}
