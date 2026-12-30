package identity

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

// pikeway_admin_email_blacklist_test.go verifies exact candidate rechecking and
// post-commit invalidation using actual changed IDs, including cancelled requests.

type pikewayBlacklistUsers struct {
	UserRepository
	candidates []User
	disabled   []int64
	requested  []int64
	failure    error
}

type pikewayBlacklistInvalidator struct {
	AdminInvalidator
	ids       []int64
	cancelled bool
}

func (r *pikewayBlacklistUsers) ListActiveUsersByEmailAliasProbeKeys(context.Context, []string) ([]User, error) {
	return r.candidates, nil
}

func (r *pikewayBlacklistUsers) BatchDisableUsers(_ context.Context, ids []int64) ([]int64, error) {
	r.requested = ids
	return r.disabled, r.failure
}

func (i *pikewayBlacklistInvalidator) InvalidateAuthCacheByUserID(ctx context.Context, id int64) {
	i.ids = append(i.ids, id)
	i.cancelled = ctx.Err() != nil
}

func TestPikewayBlacklistPreviewRechecksMailboxIdentity(t *testing.T) {
	users := &pikewayBlacklistUsers{candidates: []User{
		{ID: 1, Email: "a.b+tag@googlemail.com", Role: RoleUser, Status: StatusActive},
		{ID: 2, Email: "a.b@example.com", Role: RoleUser, Status: StatusActive},
		{ID: 3, Email: "ab+admin@gmail.com", Role: RoleAdmin, Status: StatusActive},
	}}
	admin := NewUserAdmin(AdminDependencies{Users: users})
	matches, err := admin.FindActiveUsersByBlacklistedEmails(t.Context(), []string{"ab@gmail.com", "ab@example.com"})
	require.NoError(t, err)
	require.Len(t, matches, 1)
	require.Equal(t, int64(1), matches[0].ID)
}

func TestPikewayBlacklistDisableInvalidatesOnlyCommittedIDs(t *testing.T) {
	users := &pikewayBlacklistUsers{disabled: []int64{2}}
	invalidator := &pikewayBlacklistInvalidator{}
	admin := NewUserAdmin(AdminDependencies{Users: users, Invalidator: invalidator})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	affected, err := admin.BatchDisableUsers(ctx, []int64{1, 2, 2, 0, -1})
	require.NoError(t, err)
	require.Equal(t, 1, affected)
	require.Equal(t, []int64{1, 2}, users.requested)
	require.Equal(t, []int64{2}, invalidator.ids)
	require.False(t, invalidator.cancelled)
	users.failure = errors.New("transaction rolled back")
	invalidator.ids = nil
	_, err = admin.BatchDisableUsers(t.Context(), []int64{2})
	require.Error(t, err)
	require.Empty(t, invalidator.ids)
}
