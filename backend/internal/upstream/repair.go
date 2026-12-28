package upstream

import (
	"context"
	"sync"
)

// repair.go tracks corrected requests across ordinary retries on the same provider.

const (
	RepairCredentials RepairKind = iota
	RepairSignature
	RepairToolHistory
	RepairThinkingBudget
	RepairCredits
	RepairEndpoint
	RepairEncrypted
	RepairCompact
	// RepairConnection replays an unchanged request after its established
	// connection was reset before any output.
	RepairConnection
)

// RepairKind represents a change to the request or credential that can make
// an otherwise terminal exchange succeed. Ordinary retries have no repair kind.
type RepairKind uint8

type (
	repairKey   struct{}
	repairScope struct {
		budget *RepairBudget
		id     int64
	}
)

// RepairBudget lives across the selected provider's ordinary retry windows.
type RepairBudget struct {
	mu     sync.Mutex
	used   map[int64]uint64
	cooled int64 // provider that a failure without a stated cause has cooled
}

// Bind selects the request-local allowance for this provider.
func (b *RepairBudget) Bind(ctx context.Context, providerID int64) context.Context {
	return context.WithValue(ctx, repairKey{}, repairScope{b, providerID})
}

// RepairUsed lets a repeated attempt rebuild an already repaired request
// without retaining customer content or consuming another provider's budget.
func RepairUsed(ctx context.Context, kind RepairKind) bool {
	scope, ok := ctx.Value(repairKey{}).(repairScope)
	if !ok {
		return false
	}
	b := scope.budget
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.used[scope.id]&(uint64(1)<<kind) != 0
}

// TakeRepair returns permission for one corrected replay per provider and
// repair kind. Standalone callers retain their local single-exchange guards.
func TakeRepair(ctx context.Context, kind RepairKind) bool {
	if ctx.Err() != nil {
		return false
	}
	scope, ok := ctx.Value(repairKey{}).(repairScope)
	if !ok {
		return true
	}
	b := scope.budget
	b.mu.Lock()
	defer b.mu.Unlock()
	bit := uint64(1) << kind
	if b.used[scope.id]&bit != 0 {
		return false
	}
	if b.used == nil {
		b.used = make(map[int64]uint64)
	}
	b.used[scope.id] |= bit
	return true
}

// ClaimUnexplainedCooldown reports whether this request may cool the selected
// provider for a failure that names no cause. When the same failure follows the
// request to another provider, the request is the likely cause, so only the first
// provider is cooled; one that is limited for everyone is cooled by the next
// request that reaches it first. Callers without a request budget may cool.
func ClaimUnexplainedCooldown(ctx context.Context) bool {
	scope, ok := ctx.Value(repairKey{}).(repairScope)
	if !ok {
		return true
	}
	b := scope.budget
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cooled == 0 {
		b.cooled = scope.id
	}
	return b.cooled == scope.id
}
