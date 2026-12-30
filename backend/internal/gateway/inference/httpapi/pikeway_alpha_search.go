package httpapi

import (
	"context"
	"sync"
	"time"
)

// pikeway_alpha_search.go bounds per-user standalone search admission before the
// shared user slots and funds. Waiting callers own no shared gateway resource.
// Entries are removed once all active and queued callers leave.

type pikewaySearchSlot struct {
	active  int
	waiting int
	changed chan struct{}
}

type pikewaySearchLimiter struct {
	mu    sync.Mutex
	users map[int64]*pikewaySearchSlot
}

func (l *pikewaySearchLimiter) acquire(ctx context.Context, userID int64, limit int, timeout time.Duration) func() {
	if limit <= 0 {
		return func() {}
	}
	if ctx.Err() != nil || userID <= 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	l.mu.Lock()
	if l.users == nil {
		l.users = make(map[int64]*pikewaySearchSlot)
	}
	slot := l.users[userID]
	if slot == nil {
		slot = &pikewaySearchSlot{changed: make(chan struct{})}
		l.users[userID] = slot
	}
	if slot.active >= limit && slot.waiting >= 20 {
		l.mu.Unlock()
		return nil
	}
	slot.waiting++
	for {
		if ctx.Err() != nil {
			slot.waiting--
			if slot.waiting == 0 && slot.active == 0 {
				delete(l.users, userID)
			}
			l.mu.Unlock()
			return nil
		}
		if slot.active < limit {
			slot.waiting--
			slot.active++
			l.mu.Unlock()
			return sync.OnceFunc(func() {
				l.mu.Lock()
				defer l.mu.Unlock()
				slot.active--
				close(slot.changed)
				slot.changed = make(chan struct{})
				if slot.waiting == 0 && slot.active == 0 {
					delete(l.users, userID)
				}
			})
		}
		changed := slot.changed
		l.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
		}
		l.mu.Lock()
	}
}
