//go:build integration

package identity_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	keyredis "github.com/TokenFlux/TokenRouter/internal/apikey/rediscache"
	"github.com/TokenFlux/TokenRouter/internal/config"
	"github.com/TokenFlux/TokenRouter/internal/identity"
	identitypostgres "github.com/TokenFlux/TokenRouter/internal/identity/postgres"
	identityredis "github.com/TokenFlux/TokenRouter/internal/identity/rediscache"
	identitytestkit "github.com/TokenFlux/TokenRouter/internal/identity/testkit"
	"github.com/TokenFlux/TokenRouter/internal/settings"
	settingspostgres "github.com/TokenFlux/TokenRouter/internal/settings/postgres"
	"github.com/TokenFlux/TokenRouter/internal/testutil/rediscontainer"
)

// pikeway_email_blacklist_scenario_integration_test.go exercises pikeway_registration_email_blacklist.go,
// pikeway_admin_email_blacklist.go and postgres/pikeway_email_blacklist.go using real PG and Redis.

// pikewayBlacklistEmail supplies already-verified local challenge proof without sending mail.
type pikewayBlacklistEmail struct{ identity.AuthEmail }

// allowOrdinaryMCPGrants turns off the role check, so a test can leave an ordinary
// account with credentials and prove that disabling it still revokes them.
func allowOrdinaryMCPGrants(t *testing.T, db *sql.DB) {
	t.Helper()
	_, err := db.ExecContext(t.Context(), `ALTER TABLE mcp_oauth_grants DISABLE TRIGGER mcp_oauth_role_check;
ALTER TABLE mcp_access_tokens DISABLE TRIGGER mcp_token_role_check`)
	require.NoError(t, err)
}

func TestEmailBlacklistSavePreviewDisableAndCache(t *testing.T) {
	db, client := identityDatabase(t)
	ctx := t.Context()
	allowOrdinaryMCPGrants(t, db)
	users := identitypostgres.NewUserStore(client, db)
	store := settings.New(settingspostgres.NewSettingRepository(client))
	policy := identitytestkit.Settings(store, &config.Config{})
	ordinary := mustCreateUser(t, client, &identity.User{Email: "a.b+old@googlemail.com"})
	adminUser := mustCreateUser(t, client, &identity.User{Email: "ab+admin@gmail.com", Role: identity.RoleAdmin})
	staff := mustCreateUser(t, client, &identity.User{Email: "ab+staff@gmail.com"})
	_, err := db.ExecContext(ctx, `WITH r AS (INSERT INTO admin_roles(name) VALUES('Support') RETURNING id)
INSERT INTO user_admin_roles(user_id,role_id) SELECT $1,id FROM r`, staff.ID)
	require.NoError(t, err)
	alreadyDisabled := mustCreateUser(t, client, &identity.User{Email: "ab+disabled@gmail.com", Status: identity.StatusDisabled})
	distinct := mustCreateUser(t, client, &identity.User{Email: "a.b@example.com"})
	deleted := mustCreateUser(t, client, &identity.User{Email: "ab+deleted@gmail.com"})
	_, err = db.ExecContext(ctx, `UPDATE users SET deleted_at=NOW() WHERE id=$1`, deleted.ID)
	require.NoError(t, err)
	rdb := rediscontainer.New(t)
	keys := newKeyStoreFixture(client, db)
	key := &apikey.APIKey{UserID: ordinary.ID, Key: "sk-email-blacklist-integration-key", Name: "blacklist", Status: "active"}
	require.NoError(t, keys.Create(ctx, key))
	cache := keyredis.NewAPIKeyCache(rdb)
	keyService := apikey.NewAPIKeyService(keys, users, nil, nil, nil, cache, &apikey.Options{APIKeyAuth: apikey.APIKeyAuthCacheConfig{L1Size: 1024, L1TTLSeconds: 60, L2TTLSeconds: 60, Singleflight: true}})
	t.Cleanup(keyService.Stop)
	keyService.Start()
	warm, err := keyService.GetByKey(ctx, key.Key)
	require.NoError(t, err)
	require.Equal(t, identity.StatusActive, warm.User.Status)
	admin := identity.NewUserAdmin(identity.AdminDependencies{Users: users, Invalidator: keyService})
	_, _, err = policy.SetRegistrationEmailBlacklist(ctx, []string{"AB@gmail.com", "ab@example.com"})
	require.NoError(t, err)
	stillActive, err := users.GetByID(ctx, ordinary.ID)
	require.NoError(t, err)
	require.True(t, stillActive.IsActive(), "saving policy must not disable existing accounts")
	matches, err := admin.FindActiveUsersByBlacklistedEmails(ctx, []string{"ab@gmail.com", "ab@example.com"})
	require.NoError(t, err)
	require.Len(t, matches, 1, "skip administrators, staff, deleted users and non-Gmail dotted mailboxes")
	require.Equal(t, ordinary.ID, matches[0].ID)
	var grantID int64
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO mcp_oauth_grants(user_id,client_id,client_name,resource,name,permissions) VALUES($1,'blacklist-client','client','https://example.invalid/mcp','grant','[]') RETURNING id`, ordinary.ID).Scan(&grantID))
	_, err = db.ExecContext(ctx, `INSERT INTO mcp_oauth_sessions(kind,signature,family_id,grant_id,payload,expires_at,active) VALUES('access','blacklist-signature','blacklist-family',$1,'{}',NOW()+INTERVAL '1 hour',TRUE)`, grantID)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO mcp_access_tokens(user_id,name,token_hash,token_ciphertext,token_prefix,permissions) VALUES($1,'blacklist-token','blacklist-hash','ciphertext','prefix','[]')`, ordinary.ID)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `DELETE FROM auth_cache_invalidation_outbox`)
	require.NoError(t, err)
	affected, err := admin.BatchDisableUsers(ctx, []int64{ordinary.ID, ordinary.ID, adminUser.ID, staff.ID, deleted.ID, alreadyDisabled.ID, -1})
	require.NoError(t, err)
	require.Equal(t, 1, affected)
	loaded, err := keyService.GetByKey(ctx, key.Key)
	require.NoError(t, err)
	require.Equal(t, identity.StatusDisabled, loaded.User.Status, "real Redis/L1 authentication cache must reload account state")
	var live int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM mcp_oauth_grants WHERE id=$1 AND revoked_at IS NULL`, grantID).Scan(&live))
	require.Zero(t, live)
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM mcp_oauth_sessions WHERE grant_id=$1 AND active`, grantID).Scan(&live))
	require.Zero(t, live)
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM mcp_access_tokens WHERE user_id=$1 AND revoked_at IS NULL`, ordinary.ID).Scan(&live))
	require.Zero(t, live)
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM auth_cache_invalidation_outbox`).Scan(&live))
	require.Positive(t, live)
	ordinary.Status = identity.StatusActive
	require.NoError(t, users.Update(ctx, ordinary, identity.UserUpdateFields{Status: true}))
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM mcp_oauth_grants WHERE id=$1 AND revoked_at IS NULL`, grantID).Scan(&live))
	require.Zero(t, live, "reactivation must not revive revoked application grants")
	loadedUser, err := users.GetByID(ctx, distinct.ID)
	require.NoError(t, err)
	loadedUser.Status = identity.StatusDisabled
	require.NoError(t, users.Update(ctx, loadedUser, identity.UserUpdateFields{Status: true}))
}

func TestEmailBlacklistRevocationFailureRollsBackUsers(t *testing.T) {
	db, client := identityDatabase(t)
	ctx := t.Context()
	allowOrdinaryMCPGrants(t, db)
	user := mustCreateUser(t, client, &identity.User{Email: "rollback@example.com"})
	_, err := db.ExecContext(ctx, `INSERT INTO mcp_oauth_grants(user_id,client_id,client_name,resource,name,permissions) VALUES($1,'rollback-client','client','https://example.invalid/mcp','grant','[]')`, user.ID)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `CREATE FUNCTION reject_blacklist_revocation() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected revocation failure'; END $$;
CREATE TRIGGER reject_blacklist_revocation BEFORE UPDATE ON mcp_oauth_grants FOR EACH ROW EXECUTE FUNCTION reject_blacklist_revocation()`)
	require.NoError(t, err)
	users := identitypostgres.NewUserStore(client, db)
	_, err = users.BatchDisableUsers(ctx, []int64{user.ID})
	require.ErrorContains(t, err, "injected revocation failure")
	current, err := users.GetByID(ctx, user.ID)
	require.NoError(t, err)
	require.True(t, current.IsActive())
	current.Status = identity.StatusDisabled
	require.Error(t, users.Update(ctx, current, identity.UserUpdateFields{Status: true}))
	current, err = users.GetByID(ctx, user.ID)
	require.NoError(t, err)
	require.True(t, current.IsActive())
}

func TestEmailBlacklistExistingOAuthLoginAndNewSignup(t *testing.T) {
	db, client := identityDatabase(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	users := identitypostgres.NewUserStore(client, db)
	store := settings.New(settingspostgres.NewSettingRepository(client))
	require.NoError(t, store.Set(ctx, settings.SettingKeyRegistrationEnabled, "true"))
	policy := identitytestkit.Settings(store, &config.Config{})
	_, _, err := policy.SetRegistrationEmailBlacklist(ctx, []string{"blocked@gmail.com", "new@gmail.com"})
	require.NoError(t, err)
	user := mustCreateUser(t, client, &identity.User{Email: "blocked@gmail.com"})
	cfg := &config.Config{}
	cfg.Auth.JWT.Secret = "blacklist-integration-secret"
	cfg.Auth.JWT.AccessTokenTTLMinutes = 60
	auth := identitytestkit.Auth(client, &identity.AuthDependencies{Users: users, Settings: policy, RefreshTokens: identityredis.NewRefreshTokenCache(rediscontainer.New(t)), Options: identitytestkit.AuthOptions(cfg)})
	pair, loggedIn, err := auth.AuthLoginOrRegisterVerifiedEmailOAuth(ctx, identity.EmailOAuthIdentityInput{ProviderType: "google", ProviderSubject: "existing-subject", Email: user.Email, EmailVerified: true}, "", "", "")
	require.NoError(t, err)
	require.NotNil(t, pair)
	require.Equal(t, user.ID, loggedIn.ID)
	user.Status = identity.StatusDisabled
	require.NoError(t, users.Update(ctx, user, identity.UserUpdateFields{Status: true}))
	_, _, err = auth.AuthLoginOrRegisterVerifiedEmailOAuth(ctx, identity.EmailOAuthIdentityInput{ProviderType: "google", ProviderSubject: "existing-subject", Email: user.Email, EmailVerified: true}, "", "", "")
	require.ErrorIs(t, err, identity.ErrUserNotActive)
	_, _, err = auth.AuthLoginOrRegisterVerifiedEmailOAuth(ctx, identity.EmailOAuthIdentityInput{ProviderType: "google", ProviderSubject: "new-subject", Email: "n.e.w+tag@googlemail.com", EmailVerified: true}, "", "", "")
	require.ErrorIs(t, err, identity.ErrEmailBlocked)
	_, _, err = auth.RegisterWithVerification(ctx, "n.e.w+tag@googlemail.com", "password", "", "", "", "")
	require.ErrorIs(t, err, identity.ErrEmailBlocked)
	_, err = auth.SendVerifyCodeAsync(ctx, "n.e.w+tag@googlemail.com")
	require.ErrorIs(t, err, identity.ErrEmailBlocked)
	auth.Email = pikewayBlacklistEmail{}
	_, err = auth.SendPendingOAuthVerifyCode(ctx, "n.e.w+tag@googlemail.com")
	require.ErrorIs(t, err, identity.ErrEmailBlocked)
	bindingUser := mustCreateUser(t, client, &identity.User{Email: "binding@oidc-connect.invalid"})
	require.ErrorIs(t, auth.SendEmailIdentityBindCode(ctx, bindingUser.ID, "n.e.w+tag@googlemail.com"), identity.ErrEmailBlocked)
	_, err = auth.BindEmailIdentity(ctx, bindingUser.ID, "n.e.w+tag@googlemail.com", "123456", "password")
	require.ErrorIs(t, err, identity.ErrEmailBlocked)
	require.ErrorIs(t, auth.AuthValidateRegistrationEmailPolicy(ctx, "n.e.w+tag@googlemail.com"), identity.ErrEmailBlocked)
}

func (pikewayBlacklistEmail) VerifyCode(context.Context, string, string) error { return nil }

// TestEmailBlacklistDisableWaitsForPriorUserLock verifies that revocation uses a
// fresh snapshot after account locking, including a grant committed while waiting.
func TestEmailBlacklistDisableWaitsForPriorUserLock(t *testing.T) {
	db, client := identityDatabase(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	allowOrdinaryMCPGrants(t, db)
	user := mustCreateUser(t, client, &identity.User{Email: "concurrent@example.com"})
	first, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = first.Rollback() }()
	_, err = first.ExecContext(ctx, `UPDATE users SET username='holding-user-lock' WHERE id=$1`, user.ID)
	require.NoError(t, err)
	var pid int
	require.NoError(t, first.QueryRowContext(ctx, `SELECT pg_backend_pid()`).Scan(&pid))
	users := identitypostgres.NewUserStore(client, db)
	done := make(chan error, 1)
	go func() { _, err := users.BatchDisableUsers(ctx, []int64{user.ID}); done <- err }()
	require.Eventually(t, func() bool {
		var waiting bool
		err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE $1=ANY(pg_blocking_pids(pid)) AND query LIKE 'UPDATE users SET status=%')`, pid).Scan(&waiting)
		return err == nil && waiting
	}, 10*time.Second, 10*time.Millisecond)
	_, err = first.ExecContext(ctx, `INSERT INTO mcp_oauth_grants(user_id,client_id,client_name,resource,name,permissions) VALUES($1,'concurrent-client','client','https://example.invalid/mcp','grant','[]')`, user.ID)
	require.NoError(t, err)
	require.NoError(t, first.Commit())
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	var live int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM mcp_oauth_grants WHERE user_id=$1 AND revoked_at IS NULL`, user.ID).Scan(&live))
	require.Zero(t, live, "grant committed by the prior user-lock holder must be revoked")
}
