package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	postgresinfra "github.com/TokenFlux/TokenRouter/internal/infra/postgres"
	"github.com/TokenFlux/TokenRouter/internal/moderation"
)

// group_scope.go keeps the selected-group scope of the moderation settings free
// of deleted groups.

// RemoveGroupFromScope drops a deleted group from the saved moderation scope
// through the deletion's executor. A leftover identifier would make every later
// save of the settings fail its group check. All other saved fields keep their
// exact JSON; absent or malformed settings are left alone, because they must not
// prevent the deletion.
func RemoveGroupFromScope(ctx context.Context, exec postgresinfra.Executor, groupID int64) error {
	raw, err := lockModerationConfig(ctx, exec)
	if err != nil {
		return err
	}
	var config map[string]json.RawMessage
	var groupIDs []int64
	if json.Unmarshal([]byte(raw), &config) != nil || json.Unmarshal(config["group_ids"], &groupIDs) != nil || !slices.Contains(groupIDs, groupID) {
		return nil
	}
	config["group_ids"], err = json.Marshal(slices.DeleteFunc(groupIDs, func(id int64) bool { return id == groupID }))
	if err != nil {
		return err
	}
	updated, err := json.Marshal(config)
	if err != nil {
		return err
	}
	_, err = exec.ExecContext(ctx, "UPDATE settings SET value = $2, updated_at = NOW() WHERE key = $1", moderation.SettingKeyContentModerationConfig, string(updated))
	return err
}

// lockModerationConfig reads the settings row under FOR UPDATE, so concurrent
// group deletions remove their identifiers one after another. A missing row
// returns empty text.
func lockModerationConfig(ctx context.Context, exec postgresinfra.Executor) (raw string, err error) {
	rows, err := exec.QueryContext(ctx, "SELECT value FROM settings WHERE key = $1 FOR UPDATE", moderation.SettingKeyContentModerationConfig)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	if rows.Next() {
		if err := rows.Scan(&raw); err != nil {
			return "", err
		}
	}
	return raw, rows.Err()
}
