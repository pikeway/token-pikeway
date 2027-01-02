package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/lib/pq"

	dbent "github.com/TokenFlux/TokenRouter/ent"
	"github.com/TokenFlux/TokenRouter/internal/identity"
)

// pikeway_email_blacklist.go finds alias candidates and atomically disables ordinary
// accounts with permanent MCP revocation, sharing the single-user revocation path.

const (
	// ordinaryAccountSQL accepts only accounts holding the base user role. Anyone with the
	// administrator role or a custom staff role is protected from blacklist actions.
	ordinaryAccountSQL = `NOT EXISTS (SELECT 1 FROM user_admin_roles b JOIN admin_roles r ON r.id=b.role_id
 WHERE b.user_id=users.id AND r.builtin IS DISTINCT FROM 'user')`

	// mcpOwnerSQL locks an account allowed to hold MCP credentials: a super administrator
	// or staff granted mcp.use, matching MCPOAuthStore.IsAdministrator.
	mcpOwnerSQL = `SELECT id FROM users WHERE id=$1 AND (account_role(id)='admin' OR 'mcp.use'=ANY(admin_grants_for(id)))
 AND status='active' AND deleted_at IS NULL FOR SHARE`

	activeEmailAliasCandidatesSQL = `
WITH probes AS (SELECT DISTINCT unnest($1::text[]) AS probe), candidates AS (
 SELECT id,email,username,account_role(id) AS role,status,
 split_part(rtrim(lower(btrim(email)),'.'),'@',1) AS local_part,
 split_part(rtrim(lower(btrim(email)),'.'),'@',2) AS domain_part
 FROM users WHERE deleted_at IS NULL AND status='active' AND ` + ordinaryAccountSQL + `
)
SELECT c.id,c.email,c.username,c.role,c.status FROM candidates c JOIN probes p ON p.probe=
 replace(CASE WHEN strpos(c.local_part,'+')>1 THEN split_part(c.local_part,'+',1) ELSE c.local_part END,'.','')
 || '@' || replace(c.domain_part,'.','') ORDER BY c.id`
)

// ListActiveUsersByEmailAliasProbeKeys returns a broad set requiring alias rechecking.
func (r *UserStore) ListActiveUsersByEmailAliasProbeKeys(ctx context.Context, keys []string) ([]identity.User, error) {
	users := make([]identity.User, 0)
	if len(keys) == 0 {
		return users, nil
	}
	exec := IdentityTxAwareSQLExecutor(ctx, r.sql, r.client)
	rows, err := exec.QueryContext(ctx, activeEmailAliasCandidatesSQL, pq.Array(keys))
	if err != nil {
		return nil, fmt.Errorf("list users by email alias: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var user identity.User
		if err := rows.Scan(&user.ID, &user.Email, &user.Username, &user.Role, &user.Status); err != nil {
			return nil, err
		}
		users = append(users, user)
	}
	return users, rows.Err()
}

// BatchDisableUsers owns its transaction so callers invalidate only committed IDs.
// Account row locks precede the separate MCP query snapshot and revocation.
func (r *UserStore) BatchDisableUsers(ctx context.Context, userIDs []int64) ([]int64, error) {
	if len(userIDs) == 0 {
		return []int64{}, nil
	}
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	txCtx := dbent.NewTxContext(ctx, tx)
	exec := IdentityTxAwareSQLExecutor(txCtx, r.sql, r.client)
	rows, err := exec.QueryContext(txCtx, `UPDATE users SET status='disabled',updated_at=NOW()
WHERE id=ANY($1) AND deleted_at IS NULL AND status<>'disabled' AND `+ordinaryAccountSQL+` RETURNING id`, pq.Array(userIDs))
	if err != nil {
		return nil, err
	}
	disabled := make([]int64, 0, len(userIDs))
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		disabled = append(disabled, id)
	}
	readErr := rows.Err()
	closeErr := rows.Close()
	if readErr != nil {
		return nil, readErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if err := r.revokeUserMCPCredentials(txCtx, disabled); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	slices.Sort(disabled)
	return disabled, nil
}

// revokeUserMCPCredentials participates in the account owner's transaction.
// Both hand-issued tokens and OAuth families remain revoked after reactivation.
func (r *UserStore) revokeUserMCPCredentials(ctx context.Context, userIDs []int64) error {
	if len(userIDs) == 0 {
		return nil
	}
	exec := IdentityTxAwareSQLExecutor(ctx, r.sql, r.client)
	for _, query := range []string{
		`UPDATE mcp_access_tokens SET enabled=FALSE,revoked_at=COALESCE(revoked_at,NOW()),updated_at=NOW() WHERE user_id=ANY($1) AND revoked_at IS NULL`,
		`UPDATE mcp_oauth_grants SET enabled=FALSE,revoked_at=COALESCE(revoked_at,NOW()),updated_at=clock_timestamp() WHERE user_id=ANY($1) AND revoked_at IS NULL`,
		`UPDATE mcp_oauth_sessions SET active=FALSE WHERE grant_id IN (SELECT id FROM mcp_oauth_grants WHERE user_id=ANY($1)) AND active=TRUE`,
	} {
		if _, err := exec.ExecContext(ctx, query, pq.Array(userIDs)); err != nil {
			return fmt.Errorf("revoke disabled user MCP credentials: %w", err)
		}
	}
	return nil
}

// pikewayValidateRegistrationEmailBlacklist rechecks all account creation paths inside storage.
func (s *AuthState) pikewayValidateRegistrationEmailBlacklist(ctx context.Context, email string) error {
	if s.Rules == nil {
		return nil
	}
	return s.Rules.AuthValidateRegistrationEmailBlacklist(ctx, email)
}

// pikewayRevokeChangedUserMCP shares revocation ordering with batch disable.
// Role changes need nothing here: reconcile_admin_grants narrows or revokes credentials.
func (r *UserStore) pikewayRevokeChangedUserMCP(ctx context.Context, updated *dbent.User, fields identity.UserUpdateFields) error {
	if fields.Status && updated.Status != identity.StatusActive {
		return r.revokeUserMCPCredentials(ctx, []int64{updated.ID})
	}
	return nil
}

// pikewayLockMCPConsentUser prevents consent from committing after account revocation.
func (s *MCPOAuthStore) pikewayLockMCPConsentUser(ctx context.Context, userID int64) error {
	var id int64
	return s.query(ctx).QueryRowContext(ctx, mcpOwnerSQL, userID).Scan(&id)
}

// pikewayCreateMCPToken retains the owner lock until credential insertion commits.
func (s *MCPTokenStore) pikewayCreateMCPToken(ctx context.Context, token *identity.MCPToken, digest, sealed string) error {
	permissions, err := json.Marshal(token.Permissions)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var ownerID int64
	if err := tx.QueryRowContext(ctx, mcpOwnerSQL, token.UserID).Scan(&ownerID); err != nil {
		return err
	}
	stored, err := scanMCPToken(tx.QueryRowContext(ctx, `INSERT INTO mcp_access_tokens (
 user_id,name,token_hash,token_prefix,permissions,enabled,expires_at,skip_browser_confirmation,redact_tool_results,token_ciphertext
 ) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING `+mcpTokenColumns,
		token.UserID, token.Name, digest, token.Prefix, string(permissions), token.Enabled, token.ExpiresAt, token.SkipBrowserConfirmation, token.RedactToolResults, sealed))
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	*token = *stored
	return nil
}
