package postgres

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"

	"github.com/TokenFlux/TokenRouter/internal/ops"
)

// TestListRequestDetailsSLAOnlyUsesSLAErrorScope requests error-only SLA
// drilldown with ignored 401/403 and an empty SQL fixture. It checks both count
// and page include status/upstream-context exclusion expressions, returning
// zero and no items.
func TestListRequestDetailsSLAOnlyUsesSLAErrorScope(t *testing.T) {
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	if err != nil {
		t.Fatalf("sqlmock.New error = %v", err)
	}
	// Close this SQL mock after all assertions or a fatal exit, keeping the
	// expected statements focused on shared count/page SLA expressions.
	defer func() { _ = db.Close() }()

	repo := &Store{db: db}
	start := time.Date(2026, 6, 18, 1, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)

	// Check ignored-status membership and stored upstream context in the error
	// branch of both count and page copies of the combined CTE.
	slaScopePattern := regexp.QuoteMeta("COALESCE(o.status_code, 0) IN (401, 403)") +
		`(?s).*` +
		regexp.QuoteMeta("o.upstream_status_code IS NOT NULL")

	mock.ExpectQuery(`(?s).*WITH combined AS.*`+slaScopePattern+`.*SELECT COUNT\(1\) FROM combined.*`).
		WithArgs(start, end, "error").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(int64(0)))

	mock.ExpectQuery(`(?s).*WITH combined AS.*`+slaScopePattern+`.*FROM combined.*LIMIT \$4 OFFSET \$5.*`).
		WithArgs(start, end, "error", 10, 0).
		WillReturnRows(emptyRequestDetailRows())

	items, total, err := repo.ListRequestDetails(context.Background(), &ops.OpsRequestDetailFilter{
		StartTime: &start,
		EndTime:   &end,
		Kind:      string(ops.OpsRequestKindError),
		SLAOnly:   true,
		IgnoredStatusCodes: []int{
			401,
			403,
		},
		Page:     1,
		PageSize: 10,
	})
	if err != nil {
		t.Fatalf("ListRequestDetails error = %v", err)
	}
	if total != 0 {
		t.Fatalf("total = %d, want 0", total)
	}
	if len(items) != 0 {
		t.Fatalf("items len = %d, want 0", len(items))
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}

// TestListRequestDetailsReturnsProviderName reads one row served by a known provider and one
// whose provider was deleted, so only the first carries a name.
func TestListRequestDetailsReturnsProviderName(t *testing.T) {
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	if err != nil {
		t.Fatalf("sqlmock.New error = %v", err)
	}
	defer func() { _ = db.Close() }()

	mock.ExpectQuery(`SELECT COUNT`).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(int64(2)))
	rows := emptyRequestDetailRows()
	for _, provider := range []struct {
		id   int64
		name any
	}{{7, "Primary"}, {8, nil}} {
		rows.AddRow("success", time.Now(), "", "openai", "m", nil, nil, nil, nil, nil, nil, nil, nil, nil, provider.id, nil, false, provider.name)
	}
	mock.ExpectQuery(`FROM providers p WHERE p.id = combined.provider_id`).WillReturnRows(rows)

	items, _, err := (&Store{db: db}).ListRequestDetails(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListRequestDetails error = %v", err)
	}
	if len(items) != 2 || items[0].ProviderName != "Primary" || items[1].ProviderName != "" {
		t.Fatalf("unexpected provider names: %+v", items)
	}
}

// emptyRequestDetailRows allocates an empty SQL fixture with the full
// request-detail scan columns.
func emptyRequestDetailRows() *sqlmock.Rows {
	return sqlmock.NewRows([]string{
		"kind",
		"created_at",
		"request_id",
		"platform",
		"model",
		"duration_ms",
		"ttft_ms",
		"status_code",
		"error_id",
		"phase",
		"severity",
		"message",
		"user_id",
		"api_key_id",
		"provider_id",
		"group_id",
		"stream",
		"provider_name",
	})
}
