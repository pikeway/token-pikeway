package pikeway

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// fakeConversationStore holds one size per day; day 0 is today.
type fakeConversationStore struct {
	ConversationStore
	now   time.Time
	days  map[int]int64
	saved int
	err   error
}

func (f *fakeConversationStore) Save(context.Context, *ConversationEntry) error {
	f.saved++
	return f.err
}

func (f *fakeConversationStore) Usage(context.Context) (ConversationUsage, error) {
	var u ConversationUsage
	for age, size := range f.days {
		u.Bytes += size
		u.Requests++
		at := f.at(age)
		if u.Oldest == nil || at.Before(*u.Oldest) {
			u.Oldest = &at
		}
	}
	return u, nil
}

func (f *fakeConversationStore) at(age int) time.Time {
	return f.now.Add(-time.Duration(age)*conversationDay - time.Hour)
}

func (f *fakeConversationStore) DeleteBefore(_ context.Context, cutoff time.Time) (int64, error) {
	var n int64
	for age := range f.days {
		if f.at(age).Before(cutoff) {
			delete(f.days, age)
			n++
		}
	}
	return n, nil
}

type fakeConversationSettings map[string]string

func (f fakeConversationSettings) GetMultiple(context.Context, []string) (map[string]string, error) {
	return f, nil
}

func (f fakeConversationSettings) Set(_ context.Context, key, value string) error {
	f[key] = value
	return nil
}

func TestConversationLogIsOffByDefault(t *testing.T) {
	saved := fakeConversationSettings{}
	s := NewConversationLog(&fakeConversationStore{}, saved)
	require.NoError(t, s.reload(t.Context()))
	require.False(t, s.Recording())
	require.Equal(t, ConversationSettings{RetentionDays: 14, MaxGB: 20}, *s.current.Load())
	require.False(t, (*ConversationLog)(nil).Recording())

	require.ErrorIs(t, s.SaveSettings(t.Context(), ConversationSettings{Enabled: true, MaxGB: 1}), ErrConversationSettings)
	require.Empty(t, saved)
	want := ConversationSettings{Enabled: true, RetentionDays: 90, MaxGB: 20}
	require.NoError(t, s.SaveSettings(t.Context(), want))
	require.True(t, s.Recording())

	other := NewConversationLog(&fakeConversationStore{}, saved) // another instance
	require.NoError(t, other.reload(t.Context()))
	require.Equal(t, want, *other.current.Load())
}

func TestConversationLogEnforce(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name string
		days map[int]int64 // age in days to GB
		keep []int
		full bool
	}{
		{"retention", map[int]int64{0: 1, 5: 1, 10: 1, 40: 1}, []int{0, 5}, false},
		{"size drops the oldest days", map[int]int64{0: 1, 1: 1, 2: 1, 3: 1, 4: 1}, []int{0, 1, 2}, false},
		{"today alone is too large", map[int]int64{0: 9, 1: 1}, []int{0}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeConversationStore{now: now, days: map[int]int64{}}
			for age, gb := range tc.days {
				store.days[age] = gb << 30
			}
			s := NewConversationLog(store, fakeConversationSettings{})
			s.now = func() time.Time { return now }
			s.current.Store(&ConversationSettings{Enabled: true, RetentionDays: 10, MaxGB: 3})
			require.NoError(t, s.enforce(t.Context()))
			var kept []int
			for age := range store.days {
				kept = append(kept, age)
			}
			require.ElementsMatch(t, tc.keep, kept)
			require.Equal(t, !tc.full, s.Recording())
			if tc.full { // raising the limit resumes recording
				s.current.Store(&ConversationSettings{Enabled: true, RetentionDays: 10, MaxGB: 20})
				require.NoError(t, s.enforce(t.Context()))
				require.True(t, s.Recording())
			}
		})
	}
}

func TestConversationLogEnqueueNeverBlocks(t *testing.T) {
	store := &fakeConversationStore{err: errors.New("test write failure")}
	s := NewConversationLog(store, fakeConversationSettings{})
	s.queue = make(chan *ConversationEntry, 1)
	entry := func() *ConversationEntry {
		return &ConversationEntry{Request: []byte("abc"), Response: []byte("ok"), RequestHeaders: `{}`}
	}
	for range 3 {
		s.Enqueue(entry())
	}
	require.Len(t, s.queue, 1)
	require.Equal(t, int64(7), s.queued.Load())
	(*ConversationLog)(nil).Enqueue(entry())

	s.queued.Store(conversationQueueBytes - 2)
	<-s.queue
	s.Enqueue(entry())
	require.Empty(t, s.queue) // over the byte limit
	s.queued.Store(0)

	s.Enqueue(entry())
	require.NoError(t, s.Start(t.Context()))
	require.NoError(t, s.Stop(t.Context())) // writes what is queued
	require.Equal(t, 1, store.saved)
	require.Zero(t, s.queued.Load()) // failed writes also release their bytes
}
