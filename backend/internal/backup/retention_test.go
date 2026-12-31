package backup

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Monthly archive tests seed completed records through the settings fixture and
// check date selection, separate retention pools, and protected deletion.

// archiveService seeds records and returns a service using the same settings.
func archiveService(t *testing.T, records ...BackupRecord) (*BackupService, *runtimeSettings) {
	t.Helper()
	data, err := json.Marshal(records)
	require.NoError(t, err)
	repo := &runtimeSettings{values: map[string]string{settingKeyBackupRecords: string(data)}}
	service := runtimeBackup(repo, &runtimeArchive{})
	t.Cleanup(service.Stop)
	return service, repo
}

// archiveRecord builds a completed backup without stored objects.
func archiveRecord(id, startedAt string, archive *BackupMonthlyArchive) BackupRecord {
	return BackupRecord{ID: id, Status: "completed", StartedAt: startedAt, ExpiresAt: "2027-01-01T00:00:00Z", MonthlyArchive: archive}
}

// recordIDs returns stored identifiers in their persisted order.
func recordIDs(t *testing.T, service *BackupService) []string {
	t.Helper()
	records, err := service.loadRecords(context.Background())
	require.NoError(t, err)
	ids := make([]string, 0, len(records))
	for _, record := range records {
		ids = append(ids, record.ID)
	}
	return ids
}

// TestNormalizeMonthlyArchive checks accepted and rejected archive settings.
func TestNormalizeMonthlyArchive(t *testing.T) {
	require.NoError(t, normalizeMonthlyArchive(nil))
	cfg := &BackupMonthlyArchiveConfig{Enabled: true, Days: []int{15, 1, 15}}
	require.NoError(t, normalizeMonthlyArchive(cfg))
	require.Equal(t, []int{1, 15}, cfg.Days)
	for _, invalid := range []BackupMonthlyArchiveConfig{
		{Enabled: true}, {Days: []int{0}}, {Days: []int{32}}, {Days: []int{1}, RetainCount: -1},
	} {
		require.Error(t, normalizeMonthlyArchive(&invalid))
	}
}

// TestAssignMonthlyArchive covers first, deferred, repeated, and short-month
// dates. Schedule time zones decide the calendar date of a backup.
func TestAssignMonthlyArchive(t *testing.T) {
	for _, tc := range []struct {
		name       string
		startedAt  string
		cron       string
		checkpoint string
		days       []int
		monthEnd   bool
		want       []string
		next       string // checkpoint after processing
	}{
		{name: "selected date", startedAt: "2026-03-15T02:00:00Z", days: []int{1, 15}, checkpoint: "2026-03-14", want: []string{"2026-03-15"}, next: "2026-03-15"},
		{name: "missed dates share one archive", startedAt: "2026-03-17T02:00:00Z", days: []int{1, 15}, checkpoint: "2026-02-28", want: []string{"2026-03-01", "2026-03-15"}, next: "2026-03-17"},
		{name: "already processed", startedAt: "2026-03-15T05:00:00Z", days: []int{15}, checkpoint: "2026-03-15", next: "2026-03-15"},
		{name: "not due", startedAt: "2026-03-14T02:00:00Z", days: []int{15}, checkpoint: "2026-03-13", next: "2026-03-14"},
		{name: "short month", startedAt: "2026-02-28T02:00:00Z", days: []int{30, 31}, monthEnd: true, checkpoint: "2026-02-27", want: []string{"2026-02-28"}, next: "2026-02-28"},
		{name: "schedule time zone", startedAt: "2026-03-14T18:00:00Z", cron: "CRON_TZ=Asia/Shanghai 0 2 * * *", days: []int{15}, checkpoint: "2026-03-14", want: []string{"2026-03-15"}, next: "2026-03-15"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, repo := archiveService(t, archiveRecord("one", tc.startedAt, nil))
			repo.values[settingKeyBackupArchiveCheckpoint] = tc.checkpoint
			if tc.cron == "" {
				tc.cron = "CRON_TZ=UTC 0 2 * * *"
			}
			schedule := &BackupScheduleConfig{CronExpr: tc.cron, MonthlyArchive: &BackupMonthlyArchiveConfig{Enabled: true, Days: tc.days, IncludeMonthEnd: tc.monthEnd, RetainCount: 3}}
			require.NoError(t, service.assignMonthlyArchive(context.Background(), "one", schedule))
			require.Equal(t, tc.next, repo.values[settingKeyBackupArchiveCheckpoint])
			record, err := service.GetBackupRecord(context.Background(), "one")
			require.NoError(t, err)
			if tc.want == nil {
				require.Nil(t, record.MonthlyArchive)
				return
			}
			require.Equal(t, &BackupMonthlyArchive{Dates: tc.want, RetainCount: 3}, record.MonthlyArchive)
			require.Empty(t, record.ExpiresAt)
		})
	}
}

// TestCleanupKeepsArchivesSeparate applies both pools together. Permanent archives
// survive, counted archives follow the current limit, and ordinary backups keep theirs.
func TestCleanupKeepsArchivesSeparate(t *testing.T) {
	counted := func() *BackupMonthlyArchive { return &BackupMonthlyArchive{RetainCount: 3} }
	seed := []BackupRecord{
		archiveRecord("permanent", "2025-01-01T00:00:00Z", &BackupMonthlyArchive{}),
		archiveRecord("a1", "2025-02-01T00:00:00Z", counted()),
		archiveRecord("a2", "2025-03-01T00:00:00Z", counted()),
		archiveRecord("o1", "2025-03-02T00:00:00Z", nil),
		archiveRecord("o2", "2025-03-03T00:00:00Z", nil),
	}
	t.Run("current limit", func(t *testing.T) {
		service, _ := archiveService(t, seed...)
		schedule := &BackupScheduleConfig{RetainCount: 1, MonthlyArchive: &BackupMonthlyArchiveConfig{Enabled: true, RetainCount: 1}}
		require.NoError(t, service.cleanupOldBackups(context.Background(), schedule))
		require.Equal(t, []string{"o2", "a2", "permanent"}, recordIDs(t, service))
		record, err := service.GetBackupRecord(context.Background(), "a2")
		require.NoError(t, err)
		require.Equal(t, 1, record.MonthlyArchive.RetainCount)
	})
	t.Run("disabled keeps recorded limit", func(t *testing.T) {
		service, _ := archiveService(t, seed...)
		schedule := &BackupScheduleConfig{RetainDays: 1, MonthlyArchive: &BackupMonthlyArchiveConfig{RetainCount: 1}}
		require.NoError(t, service.cleanupOldBackups(context.Background(), schedule))
		require.Equal(t, []string{"a2", "a1", "permanent"}, recordIDs(t, service))
	})
}

// TestDeleteArchivedBackup requires explicit permission to remove an archive.
func TestDeleteArchivedBackup(t *testing.T) {
	service, _ := archiveService(t, archiveRecord("archive", "2025-01-01T00:00:00Z", &BackupMonthlyArchive{}))
	require.ErrorIs(t, service.DeleteBackup(context.Background(), "archive", false), ErrBackupArchiveProtected)
	require.Equal(t, []string{"archive"}, recordIDs(t, service))
	require.NoError(t, service.DeleteBackup(context.Background(), "archive", true))
	require.Empty(t, recordIDs(t, service))
}

// TestTrimBackupRecords keeps archives and the newest ordinary entries even when
// cleanup previously stored the list with its newest record first.
func TestTrimBackupRecords(t *testing.T) {
	start := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	records := []BackupRecord{archiveRecord("archive", "2024-01-01T00:00:00Z", &BackupMonthlyArchive{})}
	for day := maxBackupRecords + 1; day >= 0; day-- {
		records = append(records, archiveRecord(fmt.Sprint(day), start.AddDate(0, 0, day).Format(time.RFC3339), nil))
	}
	trimmed := trimBackupRecords(records)
	require.Len(t, trimmed, maxBackupRecords+1)
	require.Equal(t, "archive", trimmed[0].ID)
	require.Equal(t, fmt.Sprint(maxBackupRecords+1), trimmed[1].ID)
	require.Equal(t, "2", trimmed[len(trimmed)-1].ID)
}
