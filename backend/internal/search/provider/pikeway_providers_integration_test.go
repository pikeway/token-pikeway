//go:build integration

package provider

import (
	"context"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/testutil/rediscontainer"
)

// pikeway_providers_integration_test.go repeats the supplier HTTP and reservation
// scenarios from pikeway_providers_test.go against a dedicated real Redis.
func TestPikewaySupplierRealRedis(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	container, err := rediscontainer.Run(ctx, rediscontainer.DefaultImage)
	if container != nil {
		t.Cleanup(func() {
			cleanup, stop := context.WithTimeout(context.Background(), 30*time.Second)
			defer stop()
			require.NoError(t, container.Terminate(cleanup))
		})
	}
	require.NoError(t, err)
	address, err := container.ConnectionString(ctx)
	require.NoError(t, err)
	options, err := redis.ParseURL(address)
	require.NoError(t, err)
	rdb := redis.NewClient(options)
	t.Cleanup(func() { require.NoError(t, rdb.Close()) })
	pikewaySupplierReservationScenarios(t, rdb)
}
