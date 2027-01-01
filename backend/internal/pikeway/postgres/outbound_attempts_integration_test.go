//go:build integration

package postgres

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/pikeway"
	"github.com/TokenFlux/TokenRouter/internal/testutil/postgrescontainer"
)

// outbound_attempts_integration_test.go checks additive migration, nullable history,
// persistence, capacity accounting and shared retention against PostgreSQL.

func TestConversationOutboundAttempts(t *testing.T) {
	db := postgrescontainer.New(t)
	store := NewConversationStore(db)
	ctx := t.Context()
	var userID int64
	require.NoError(t, db.QueryRow(`INSERT INTO users (email,password_hash) VALUES ('outbound@example.test','x') RETURNING id`).Scan(&userID))
	entry := &pikeway.ConversationEntry{At: time.Now().Add(-48 * time.Hour), UserID: userID, Request: []byte(`{"messages":[]}`)}
	require.NoError(t, store.Save(ctx, entry))
	var oldID int64
	require.NoError(t, db.QueryRow(`SELECT max(id) FROM pikeway_conversation_requests`).Scan(&oldID))
	old, err := store.Get(ctx, oldID)
	require.NoError(t, err)
	require.Nil(t, old.OutboundAttempts)
	before, err := store.Usage(ctx)
	require.NoError(t, err)
	entry.At = time.Now()
	entry.OutboundAttempts = []byte(`{"schema":1,"attempts":[{"number":1,"provider_id":9,"status":429},{"number":2,"provider_id":10,"status":200}],"dropped":0,"incomplete":0}`)
	require.NoError(t, store.Save(ctx, entry))
	var newID int64
	require.NoError(t, db.QueryRow(`SELECT max(id) FROM pikeway_conversation_requests`).Scan(&newID))
	detail, err := store.Get(ctx, newID)
	require.NoError(t, err)
	require.JSONEq(t, string(entry.OutboundAttempts), string(detail.OutboundAttempts))
	after, err := store.Usage(ctx)
	require.NoError(t, err)
	require.Greater(t, after.Bytes, before.Bytes)
	deleted, err := store.DeleteBefore(ctx, time.Now().Add(-24*time.Hour))
	require.NoError(t, err)
	require.Equal(t, int64(1), deleted)
	_, err = store.Get(ctx, oldID)
	require.ErrorIs(t, err, pikeway.ErrConversationNotFound)
	detail, err = store.Get(ctx, newID)
	require.NoError(t, err)
	require.JSONEq(t, string(entry.OutboundAttempts), string(detail.OutboundAttempts))
}
