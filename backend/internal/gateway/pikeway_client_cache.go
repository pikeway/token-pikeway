package gateway

import "sync/atomic"

// pikeway_client_cache.go fences shared refreshes against newer settings publication.
// Each atomic snapshot acts as its own generation token. An expired reader may
// replace only the snapshot it observed before storage I/O, so a save or a newer
// refresh remains authoritative even after singleflight.Forget starts new work.

func pikewayPublishClientRefresh[T any](cache *atomic.Value, observed any, next *T) *T {
	if cache.CompareAndSwap(observed, next) {
		return next
	}
	current, ok := cache.Load().(*T)
	if !ok || current == nil {
		panic("client cache snapshot type changed")
	}
	return current
}
