package backup

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/robfig/cron/v3"

	infraerrors "github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
)

// retention.go keeps selected monthly backups apart from ordinary retention. A
// scheduled backup becomes an archive when it is the first one completed on or
// after a selected date of the current month. Archives have their own count limit
// or stay permanently, and removing one requires an explicit request.

// BackupMonthlyArchiveConfig selects which scheduled backups are archived.
type BackupMonthlyArchiveConfig struct {
	Enabled         bool  `json:"enabled"`           // marks new scheduled backups
	Days            []int `json:"days"`              // selected days from 1 through 31
	IncludeMonthEnd bool  `json:"include_month_end"` // also selects the last day
	// RetainCount limits all counted archives together. Zero keeps new archives permanently.
	RetainCount int `json:"retain_count"`
}

// BackupMonthlyArchive records which selected dates one backup covers.
type BackupMonthlyArchive struct {
	Dates []string `json:"dates"` // covered calendar dates
	// RetainCount is the count limit in effect for this archive. Zero is permanent
	// and later settings never turn a permanent archive into a counted one.
	RetainCount int `json:"retain_count"`
}

// normalizeMonthlyArchive validates archive settings and sorts distinct dates.
// Absent settings are accepted as disabled archiving.
func normalizeMonthlyArchive(archive *BackupMonthlyArchiveConfig) error {
	if archive == nil {
		return nil
	}
	if archive.RetainCount < 0 {
		return infraerrors.BadRequest("INVALID_MONTHLY_ARCHIVE", "archive retention must not be negative")
	}
	for _, day := range archive.Days {
		if day < 1 || day > 31 {
			return infraerrors.BadRequest("INVALID_MONTHLY_ARCHIVE", "archive dates must be between 1 and 31")
		}
	}
	archive.Days = slices.Clone(archive.Days)
	slices.Sort(archive.Days)
	archive.Days = slices.Compact(archive.Days)
	if archive.Enabled && len(archive.Days) == 0 && !archive.IncludeMonthEnd {
		return infraerrors.BadRequest("INVALID_MONTHLY_ARCHIVE", "select at least one archive date")
	}
	return nil
}

// assignMonthlyArchive marks a completed scheduled backup when a selected date is
// due. The persisted checkpoint is the last processed date, so deleting an archive
// does not cause another backup from the same period to replace it. A failed
// checkpoint write can only produce an extra archive on the next run.
func (s *BackupService) assignMonthlyArchive(ctx context.Context, backupID string, schedule *BackupScheduleConfig) error {
	if schedule == nil || schedule.MonthlyArchive == nil || !schedule.MonthlyArchive.Enabled {
		return nil
	}
	location, err := scheduleLocation(schedule.CronExpr)
	if err != nil {
		return err
	}

	s.recordsMu.Lock()
	defer s.recordsMu.Unlock()
	records, err := s.loadRecordsLocked(ctx)
	if err != nil {
		return err
	}
	index := slices.IndexFunc(records, func(record BackupRecord) bool { return record.ID == backupID })
	if index < 0 {
		return ErrBackupNotFound
	}
	startedAt, err := time.Parse(time.RFC3339, records[index].StartedAt)
	if err != nil {
		return fmt.Errorf("parse backup start: %w", err)
	}
	startedAt = startedAt.In(location)
	today := startedAt.Format(time.DateOnly)
	checkpoint, err := s.settingRepo.GetValue(ctx, settingKeyBackupArchiveCheckpoint)
	if err != nil && !errors.Is(err, errSettingNotFound) {
		return fmt.Errorf("load archive checkpoint: %w", err)
	}
	if checkpoint >= today {
		return nil
	}

	due := slices.DeleteFunc(monthlyArchiveDates(startedAt, schedule.MonthlyArchive), func(date string) bool {
		return date <= checkpoint || date > today
	})
	if len(due) > 0 {
		records[index].MonthlyArchive = &BackupMonthlyArchive{Dates: due, RetainCount: schedule.MonthlyArchive.RetainCount}
		records[index].ExpiresAt = ""
		if err := s.saveRecordsLocked(ctx, records); err != nil {
			return err
		}
	}
	return s.settingRepo.Set(ctx, settingKeyBackupArchiveCheckpoint, today)
}

// scheduleLocation returns the time zone that decides the schedule's calendar date.
func scheduleLocation(expression string) (*time.Location, error) {
	schedule, err := cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow).Parse(expression)
	if err != nil {
		return nil, fmt.Errorf("parse backup schedule: %w", err)
	}
	if spec, ok := schedule.(*cron.SpecSchedule); ok {
		return spec.Location, nil
	}
	return time.Local, nil
}

// monthlyArchiveDates resolves selected days within the month containing at.
// Days missing from a short month resolve to its last day.
func monthlyArchiveDates(at time.Time, cfg *BackupMonthlyArchiveConfig) []string {
	date := func(day int) string {
		return time.Date(at.Year(), at.Month(), day, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
	}
	lastDay := time.Date(at.Year(), at.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
	dates := make([]string, 0, len(cfg.Days)+1)
	for _, day := range cfg.Days {
		dates = append(dates, date(min(day, lastDay)))
	}
	if cfg.IncludeMonthEnd {
		dates = append(dates, date(lastDay))
	}
	slices.Sort(dates)
	return slices.Compact(dates)
}

// archiveLimit returns the count limit for one archive, with zero meaning permanent.
// Enabled counted settings replace the recorded limit of counted archives; disabled
// or permanent settings leave the recorded limit unchanged.
func archiveLimit(archive *BackupMonthlyArchive, cfg *BackupMonthlyArchiveConfig) int {
	if archive.RetainCount > 0 && cfg != nil && cfg.Enabled && cfg.RetainCount > 0 {
		return cfg.RetainCount
	}
	return archive.RetainCount
}

// trimBackupRecords drops the oldest ordinary metadata above the stored limit.
// Archives are exempt because their metadata is needed to find and restore them.
// Input order is preserved, including lists that cleanup sorted by newest first.
func trimBackupRecords(records []BackupRecord) []BackupRecord {
	var ordinary []string
	for _, record := range records {
		if record.MonthlyArchive == nil {
			ordinary = append(ordinary, record.StartedAt)
		}
	}
	excess := len(ordinary) - maxBackupRecords
	if excess <= 0 {
		return records
	}
	slices.Sort(ordinary)
	oldestKept := ordinary[excess]
	return slices.DeleteFunc(records, func(record BackupRecord) bool {
		if excess == 0 || record.MonthlyArchive != nil || record.StartedAt >= oldestKept {
			return false
		}
		excess--
		return true
	})
}
