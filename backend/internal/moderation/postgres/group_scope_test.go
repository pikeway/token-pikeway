package postgres

import (
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/moderation"
)

// TestRemoveGroupFromScope rewrites the settings only when they list the deleted
// group, and keeps unknown fields and large numbers unchanged.
func TestRemoveGroupFromScope(t *testing.T) {
	for name, tc := range map[string]struct {
		stored string // saved settings text; "-" means no row
		want   string // expected written text, empty for no write
	}{
		"listed":       {`{"future":12345678901234567890,"group_ids":[7,42,9]}`, `{"future":12345678901234567890,"group_ids":[7,9]}`},
		"last listed":  {`{"group_ids":[42]}`, `{"group_ids":[]}`},
		"not listed":   {`{"group_ids":[7]}`, ""},
		"no scope":     {`{"enabled":true}`, ""},
		"malformed":    {`{"group_ids":`, ""},
		"empty":        {"", ""},
		"no saved row": {"-", ""},
	} {
		t.Run(name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			t.Cleanup(func() { _ = db.Close() })
			rows := sqlmock.NewRows([]string{"value"})
			if tc.stored != "-" {
				rows.AddRow(tc.stored)
			}
			mock.ExpectQuery("SELECT value FROM settings .* FOR UPDATE").WithArgs(moderation.SettingKeyContentModerationConfig).WillReturnRows(rows)
			if tc.want != "" {
				mock.ExpectExec("UPDATE settings").WithArgs(moderation.SettingKeyContentModerationConfig, tc.want).WillReturnResult(sqlmock.NewResult(0, 1))
			}
			require.NoError(t, RemoveGroupFromScope(t.Context(), db, 42))
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
