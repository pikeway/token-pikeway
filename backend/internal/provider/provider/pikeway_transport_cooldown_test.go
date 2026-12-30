package provider

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/provider"
)

// pikeway_transport_cooldown_test.go checks both local and durable transport penalty boundaries.

type pikewayCooldownStore struct{ calls int }

func TestPikewayTransportCooldown(t *testing.T) {
	for _, platform := range []string{"openai", "grok"} {
		for _, disabled := range []bool{false, true} {
			state := provider.NewRuntimeBlockState(time.Now)
			store := &pikewayCooldownStore{}
			health := &TransportHealth{Runtime: state, Store: store, Pikeway: PikewayTransportOptions{DisableOpenAITransportErrorCooldown: disabled}}
			record := &provider.Record{ID: 1, Platform: platform}
			health.Persistent(context.Background(), record, "connection refused", time.Minute)
			want := !disabled || platform != "openai"
			require.Equal(t, want, state.Blocked(1, nil))
			require.Equal(t, want, store.calls > 0)
		}
	}
}

func (s *pikewayCooldownStore) SetTempUnschedulable(context.Context, int64, time.Time, string) error {
	s.calls++
	return nil
}
