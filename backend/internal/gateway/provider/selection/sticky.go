package selection

import (
	"context"
	"errors"
	"time"

	"github.com/TokenFlux/TokenRouter/internal/gateway/requeststate"
	schedulercore "github.com/TokenFlux/TokenRouter/internal/scheduler"
)

// Guardian affinity must consult the parent's own binding, even when the
// child has already prefetched a different provider in the same group.
func (s *Compatible) resolveOpenAIGuardianParentProviderID(ctx context.Context, groupID *int64) int64 {
	affinity, ok := requeststate.GuardianParentAffinityFromContext(ctx)
	if !ok || s == nil || s.cache == nil {
		return 0
	}
	id, err := s.cache.GetSessionProviderID(ctx, derefGroupID(groupID), schedulercore.StickyKey(affinity.CurrentSessionHash))
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

// resolveParentSessionProviderID returns the provider that last served the
// nearest known ancestor of a session. A session with a binding of its own keeps
// it, and the administrator setting is off by default.
func (s *Compatible) resolveParentSessionProviderID(ctx context.Context, groupID *int64) int64 {
	ancestors := requeststate.SessionFamilyFromContext(ctx).Ancestors
	if len(ancestors) == 0 || s.cache == nil {
		return 0
	}
	if state, _ := ctx.Value(candidatePolicyKey{}).(candidatePolicy); state.stickyID > 0 {
		return 0
	}
	if !s.schedulerParameters.Runtime(ctx).SessionParentAffinityEnabled {
		return 0
	}
	for _, ancestor := range ancestors {
		if id, err := s.cache.GetSessionProviderID(ctx, derefGroupID(groupID), schedulercore.StickyKey(ancestor)); err == nil && id > 0 {
			return id
		}
	}
	return 0
}

// RememberSessionFamily records the provider that served a session under the
// names its children refer to it by. It writes nothing while parent affinity is
// off.
func (s *Compatible) RememberSessionFamily(ctx context.Context, groupID *int64, providerID int64) error {
	own := requeststate.SessionFamilyFromContext(ctx).Own
	if len(own) == 0 || s.cache == nil || providerID <= 0 || !s.schedulerParameters.Runtime(ctx).SessionParentAffinityEnabled {
		return nil
	}
	var failures []error
	for _, name := range own {
		failures = append(failures, s.cache.SetSessionProviderID(ctx, derefGroupID(groupID), schedulercore.StickyKey(name), providerID, s.SessionStickyTTL()))
	}
	return errors.Join(failures...)
}

func (s *Compatible) getStickySessionProviderID(ctx context.Context, groupID *int64, hash string) (int64, error) {
	key := schedulercore.StickyKey(hash)
	if key == "" {
		return 0, nil
	}
	if group, ok := requeststate.PrefetchedStickyGroupIDFromContext(ctx); ok && group == derefGroupID(groupID) {
		if id, present := requeststate.PrefetchedStickyProviderIDFromContext(ctx); present {
			return id, nil
		}
	}
	if s.cache == nil {
		return 0, nil
	}
	return s.cache.GetSessionProviderID(ctx, derefGroupID(groupID), key)
}

func (s *Compatible) setStickySessionProviderID(ctx context.Context, groupID *int64, hash string, providerID int64, ttl time.Duration) error {
	key := schedulercore.StickyKey(hash)
	if s.cache == nil || key == "" || providerID <= 0 || requeststate.PreserveGuardianParentBinding(ctx, hash) {
		return nil
	}
	return s.cache.SetSessionProviderID(ctx, derefGroupID(groupID), key, providerID, ttl)
}

// ReplaceStickySession applies a late binding change of a finished request. It
// does nothing when the cache cannot compare and write in one step.
func (s *Compatible) ReplaceStickySession(ctx context.Context, groupID *int64, hash string, change schedulercore.StickyReplacement) error {
	key := schedulercore.StickyKey(hash)
	cache, ok := s.cache.(schedulercore.StickyReplaceCache)
	if !ok || key == "" || requeststate.PreserveGuardianParentBinding(ctx, hash) {
		return nil
	}
	return cache.ReplaceSessionProviderID(ctx, derefGroupID(groupID), key, change, s.SessionStickyTTL())
}

func (s *Compatible) refreshStickySessionTTL(ctx context.Context, groupID *int64, hash string, ttl time.Duration) error {
	key := schedulercore.StickyKey(hash)
	if s.cache == nil || key == "" {
		return nil
	}
	return s.cache.RefreshSessionTTL(ctx, derefGroupID(groupID), key, ttl)
}

func (s *Compatible) deleteStickySessionProviderID(ctx context.Context, groupID *int64, hash string) error {
	key := schedulercore.StickyKey(hash)
	if s.cache == nil || key == "" || requeststate.PreserveGuardianParentBinding(ctx, hash) {
		return nil
	}
	return s.cache.DeleteSessionProviderID(ctx, derefGroupID(groupID), key)
}
