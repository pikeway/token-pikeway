package ops

import (
	"context"
	"fmt"
	"time"

	"github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
)

// pikeway_provider_errors.go exposes retained upstream failure attempts by
// provider and calendar day. Final request failures and legacy request rows
// never enter these counts. Failed or disabled observation keeps every count null.

type PikewayProviderErrorDay struct {
	Date           string `json:"date"`
	FailedAttempts *int64 `json:"failed_attempts"`
}

type PikewayProviderErrorStats struct {
	ProviderID int64                     `json:"provider_id"`
	Today      *int64                    `json:"today_failed_attempts"`
	Total      *int64                    `json:"total_failed_attempts"`
	History    []PikewayProviderErrorDay `json:"history"`
}

type PikewayProviderErrorResponse struct {
	Status     string                               `json:"status"`
	Definition string                               `json:"definition"`
	Timezone   string                               `json:"timezone"`
	StartTime  time.Time                            `json:"start_time"`
	EndTime    time.Time                            `json:"end_time"`
	Stats      map[int64]*PikewayProviderErrorStats `json:"stats"`
}

type PikewayProviderErrorCount struct {
	ProviderID int64
	Date       string
	Count      int64
}

type PikewayProviderErrorReader interface {
	PikewayProviderErrorCounts(context.Context, []int64, time.Time, time.Time, string) ([]PikewayProviderErrorCount, error)
}

// @project-doc docs/operations/ops_monitoring_and_alerting.md#provider_failed_attempts
// PikewayProviderErrors reads one bounded batch without inventing measurements
// when monitoring, storage, or the optional reader is unavailable.
func (s *OpsService) PikewayProviderErrors(ctx context.Context, ids []int64, days int) (*PikewayProviderErrorResponse, error) {
	if len(ids) == 0 || len(ids) > 500 || days < 1 || days > 90 {
		return nil, apperror.BadRequest("INVALID_PROVIDER_ERROR_RANGE", "Require 1–500 provider IDs and 1–90 calendar days")
	}
	unique := make([]int64, 0, len(ids))
	seen := map[int64]bool{}
	for _, id := range ids {
		if id <= 0 {
			return nil, apperror.BadRequest("INVALID_PROVIDER_ID", "Provider IDs must be positive")
		}
		if !seen[id] {
			seen[id] = true
			unique = append(unique, id)
		}
	}
	loc := time.Local
	if s != nil && s.cfg != nil && s.cfg.Timezone != "" {
		var err error
		loc, err = time.LoadLocation(s.cfg.Timezone)
		if err != nil {
			return nil, fmt.Errorf("provider error calendar: %w", err)
		}
	}
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	start := today.AddDate(0, 0, 1-days)
	out := &PikewayProviderErrorResponse{Status: "unavailable", Definition: "retained_upstream_failure_attempts", Timezone: loc.String(), StartTime: start, EndTime: now, Stats: map[int64]*PikewayProviderErrorStats{}}
	for _, id := range unique {
		row := &PikewayProviderErrorStats{ProviderID: id, History: make([]PikewayProviderErrorDay, days)}
		for i := range row.History {
			row.History[i].Date = start.AddDate(0, 0, i).Format("2006-01-02")
		}
		out.Stats[id] = row
	}
	if s == nil || !s.IsMonitoringEnabled(ctx) {
		out.Status = "monitoring_disabled"
		return out, nil
	}
	reader, ok := s.opsRepo.(PikewayProviderErrorReader)
	if !ok {
		return out, nil
	}
	queryCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	counts, err := reader.PikewayProviderErrorCounts(queryCtx, unique, start, now, loc.String())
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		out.Status = "query_failed"
		if queryCtx.Err() == context.DeadlineExceeded {
			out.Status = "timed_out"
		}
		return out, nil
	}
	pikewayApplyProviderErrorCounts(out, counts)
	return out, nil
}

func pikewayApplyProviderErrorCounts(out *PikewayProviderErrorResponse, counts []PikewayProviderErrorCount) {
	for _, row := range out.Stats {
		row.Total, row.Today = new(int64), new(int64)
		for i := range row.History {
			row.History[i].FailedAttempts = new(int64)
		}
	}
	for _, count := range counts {
		row := out.Stats[count.ProviderID]
		if row == nil {
			continue
		}
		for i := range row.History {
			if row.History[i].Date != count.Date {
				continue
			}
			*row.History[i].FailedAttempts += count.Count
			*row.Total += count.Count
			if i == len(row.History)-1 {
				*row.Today += count.Count
			}
			break
		}
	}
	out.Status = "observed"
}
