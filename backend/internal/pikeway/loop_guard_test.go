package pikeway

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/settings"
)

func TestLoopGuardService(t *testing.T) {
	ctx := context.Background()
	repo := &clientVersionRepository{values: map[string]string{}}
	store := settings.New(repo)
	service := NewLoopGuardService(store)
	require.True(t, service.Enabled(ctx), "on by default")

	view, err := service.Update(ctx, false)
	require.NoError(t, err)
	require.False(t, view.Enabled)
	require.False(t, service.Enabled(ctx), "this process uses the new state at once")
	require.Equal(t, "false", repo.values[LoopGuardKey])
	require.False(t, NewLoopGuardService(store).Enabled(ctx), "the state is stored")

	repo.values[LoopGuardKey] = "true"
	require.False(t, service.Enabled(ctx), "requests use the copy")
	service.expires.Store(time.Now().UnixNano())
	require.True(t, service.Enabled(ctx))

	_, err = service.Update(ctx, false)
	require.NoError(t, err)
	repo.readErr = errors.New("database is down")
	service.expires.Store(0)
	require.False(t, service.Enabled(ctx), "a failed read keeps the last state")
	_, err = service.View(ctx)
	require.Error(t, err)

	repo.writeErr = errors.New("read only")
	_, err = service.Update(ctx, true)
	require.Error(t, err)
	require.False(t, service.Enabled(ctx), "a failed write changes nothing")
}
