package ws

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMessageLimit(t *testing.T) {
	pool := NewWSConnPool(nil)
	record := func(value string) int64 {
		pool.RecordMessageLimit(7, http.Header{MaxMessageBytesHeader: {value}})
		return pool.MessageLimit(7)
	}
	require.Zero(t, pool.MessageLimit(7))
	require.EqualValues(t, 127<<20, record("134217728"))
	require.Zero(t, pool.MessageLimit(8))
	for _, invalid := range []string{"", "x", "-1", "1024", "99999999999"} {
		record("134217728")
		require.Zero(t, record(invalid), invalid)
	}
	pool.messageLimits.byProvider.Store(int64(7), messageLimit{bytes: 128 << 20, seen: time.Now().Add(-25 * time.Hour)})
	require.Zero(t, pool.MessageLimit(7))
	require.Zero(t, (*WSConnPool)(nil).MessageLimit(7))
}
