package ops

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// pikeway_provider_errors_test.go verifies null on unavailable observation and
// measured zero only after a complete successful batch, including error-only days.
type pikewayErrorReaderFixture struct {
	OpsRepository
	err error
}

func (r pikewayErrorReaderFixture) PikewayProviderErrorCounts(_ context.Context, ids []int64, start, end time.Time, zone string) ([]PikewayProviderErrorCount, error) {
	if r.err != nil {
		return nil, r.err
	}
	date := end.In(start.Location()).Format("2006-01-02")
	return []PikewayProviderErrorCount{{ProviderID: ids[0], Date: date, Count: 3}}, nil
}

func TestPikewayProviderErrorsObservationPresence(t *testing.T) {
	for _, tc := range []struct {
		name     string
		service  *OpsService
		status   string
		observed bool
	}{
		{"no service", nil, "monitoring_disabled", false},
		{"disabled", &OpsService{cfg: &Options{}}, "monitoring_disabled", false},
		{"no reader", &OpsService{}, "unavailable", false},
		{"query failed", &OpsService{opsRepo: pikewayErrorReaderFixture{err: errors.New("fixture")}}, "query_failed", false},
		{"observed", &OpsService{opsRepo: pikewayErrorReaderFixture{}}, "observed", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := tc.service.PikewayProviderErrors(t.Context(), []int64{7, 8, 7}, 3)
			require.NoError(t, err)
			require.Equal(t, tc.status, out.Status)
			require.Len(t, out.Stats, 2)
			for _, row := range out.Stats {
				require.Len(t, row.History, 3)
				require.Equal(t, tc.observed, row.Total != nil)
				require.Equal(t, tc.observed, row.Today != nil)
				for _, day := range row.History {
					require.Equal(t, tc.observed, day.FailedAttempts != nil)
				}
			}
			if tc.observed {
				require.EqualValues(t, 3, *out.Stats[7].Today)
				require.EqualValues(t, 3, *out.Stats[7].Total)
				require.EqualValues(t, 0, *out.Stats[8].Total)
			}
		})
	}
	service := &OpsService{}
	_, err := service.PikewayProviderErrors(t.Context(), []int64{0}, 1)
	require.Error(t, err)
	_, err = service.PikewayProviderErrors(t.Context(), []int64{7}, 91)
	require.Error(t, err)
}
