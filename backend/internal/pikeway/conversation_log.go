package pikeway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// conversation_log.go records what users send and what the model answers, so an
// administrator can look into an account after the fact. It is off until an
// administrator turns it on. Recording runs off the request path and may drop an
// entry under load; it never delays or fails a request.

const (
	conversationSettingsKey  = "pikeway_conversation_log"
	conversationQueueLen     = 256
	conversationQueueBytes   = 128 << 20
	conversationReloadEvery  = time.Minute // picks up a change made on another instance
	conversationCleanupEvery = time.Hour
	conversationDay          = 24 * time.Hour
)

// ErrConversationNotFound means the entry does not exist or has expired.
var ErrConversationNotFound = errors.New("conversation not found")

// ErrConversationSettings reports limits outside the accepted range.
var ErrConversationSettings = errors.New("retention_days must be 1 to 3650 and max_gb 1 to 10000")

// ConversationSettings is the administrator's choice.
type ConversationSettings struct {
	Enabled       bool `json:"enabled"`
	RetentionDays int  `json:"retention_days"` // older entries are deleted
	MaxGB         int  `json:"max_gb"`         // beyond it the oldest days go first
}

func defaultConversationSettings() ConversationSettings {
	return ConversationSettings{RetentionDays: 14, MaxGB: 20}
}

func (c ConversationSettings) valid() bool {
	return c.RetentionDays >= 1 && c.RetentionDays <= 3650 && c.MaxGB >= 1 && c.MaxGB <= 10000
}

// ConversationUsage is how much the log holds.
type ConversationUsage struct {
	Requests int64      `json:"requests"`
	Bytes    int64      `json:"bytes"`
	Oldest   *time.Time `json:"oldest,omitempty"`
}

// ConversationStatus is what the settings dialog shows.
type ConversationStatus struct {
	ConversationSettings
	Usage ConversationUsage `json:"usage"`
	Full  bool              `json:"full"` // one day alone exceeds the limit: recording is paused
}

// ConversationEntry is one finished gateway request.
type ConversationEntry struct {
	At               time.Time
	UserID           int64
	APIKeyID         int64
	GroupID          int64
	ProviderID       int64
	RequestID        string
	Protocol         string
	Path             string
	Model            string
	IP               string
	UserAgent        string
	Status           int
	Duration         time.Duration
	Request          []byte
	Response         []byte
	RequestHeaders   string          // JSON object of header names to all their values
	OutboundAttempts json.RawMessage // allowlisted dispatch metadata; never credentials or bodies
}

func (e *ConversationEntry) size() int64 {
	return int64(len(e.Request) + len(e.Response) + len(e.RequestHeaders) + len(e.OutboundAttempts))
}

type ConversationFilter struct {
	UserID       int64
	ProviderID   int64
	Conversation string
	Query        string
	From, To     time.Time
	BeforeID     int64 // paging: only older entries
	LatestOnly   bool  // one row per conversation, its last request
	Limit        int
}

type ConversationRow struct {
	ID           int64     `json:"id"`
	CreatedAt    time.Time `json:"created_at"`
	UserID       int64     `json:"user_id"`
	UserEmail    string    `json:"user_email"`
	APIKeyID     int64     `json:"api_key_id"`
	APIKeyName   string    `json:"api_key_name"`
	ProviderID   int64     `json:"provider_id"`
	ProviderName string    `json:"provider_name"`
	RequestID    string    `json:"request_id"`
	Conversation string    `json:"conversation"`
	Protocol     string    `json:"protocol"`
	Path         string    `json:"path"`
	Model        string    `json:"model"`
	IP           string    `json:"ip"`
	UserAgent    string    `json:"user_agent"`
	Status       int       `json:"status"`
	DurationMS   int64     `json:"duration_ms"`
	MessageCount int       `json:"message_count"`
	Preview      string    `json:"preview"`
}

// ConversationDetail carries the inbound request (minus cache_control and file
// data), the client-facing reply, and separately captured outbound HTTP metadata.
type ConversationDetail struct {
	ConversationRow
	Request          json.RawMessage `json:"request"`
	Response         string          `json:"response"`
	RequestHeaders   json.RawMessage `json:"request_headers"`   // null for records predating capture
	OutboundAttempts json.RawMessage `json:"outbound_attempts"` // null for records predating outbound capture
}

// ConversationStore keeps the entries.
type ConversationStore interface {
	Save(ctx context.Context, e *ConversationEntry) error
	List(ctx context.Context, f ConversationFilter) ([]ConversationRow, error)
	Get(ctx context.Context, id int64) (*ConversationDetail, error)
	Usage(ctx context.Context) (ConversationUsage, error)
	DeleteBefore(ctx context.Context, cutoff time.Time) (int64, error)
}

type conversationSettingsStore interface {
	GetMultiple(ctx context.Context, keys []string) (map[string]string, error)
	Set(ctx context.Context, key, value string) error
}

// ConversationLog queues entries, writes them and enforces the limits.
type ConversationLog struct {
	store    ConversationStore
	settings conversationSettingsStore
	now      func() time.Time

	current atomic.Pointer[ConversationSettings]
	full    atomic.Bool
	queue   chan *ConversationEntry
	queued  atomic.Int64  // bytes waiting or being written
	cleanup chan struct{} // asks for a cleanup before the hour is over
	cancel  context.CancelFunc
	done    sync.WaitGroup
}

// NewConversationLog builds a log that records nothing before Start.
func NewConversationLog(store ConversationStore, settings conversationSettingsStore) *ConversationLog {
	s := &ConversationLog{
		store: store, settings: settings, now: time.Now,
		queue: make(chan *ConversationEntry, conversationQueueLen), cleanup: make(chan struct{}, 1),
	}
	off := defaultConversationSettings()
	s.current.Store(&off)
	return s
}

// Start runs the writer and the cleanup until Stop.
func (s *ConversationLog) Start(ctx context.Context) error {
	if err := s.reload(ctx); err != nil {
		slog.Warn("conversation_log_settings_failed", "error", err) // retried every minute
	}
	background, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.done.Go(func() { s.write(background) })
	s.done.Go(func() { s.maintain(background) })
	return nil
}

// Stop writes what is queued and waits, at most until ctx ends.
func (s *ConversationLog) Stop(ctx context.Context) error {
	if s.cancel == nil {
		return nil
	}
	s.cancel()
	done := make(chan struct{})
	go func() { s.done.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Recording reports whether new requests should be captured.
func (s *ConversationLog) Recording() bool {
	return s != nil && s.current.Load().Enabled && !s.full.Load()
}

// Enqueue hands an entry to the writer. It owns the entry's slices from here on.
func (s *ConversationLog) Enqueue(e *ConversationEntry) {
	if s == nil || e == nil {
		return
	}
	size := e.size()
	if s.queued.Add(size) > conversationQueueBytes {
		s.queued.Add(-size)
		s.dropped(e, "queue bytes")
		return
	}
	select {
	case s.queue <- e:
	default:
		s.queued.Add(-size)
		s.dropped(e, "queue length")
	}
}

func (s *ConversationLog) dropped(e *ConversationEntry, why string) {
	slog.Error("conversation_log_dropped", "reason", why, "user_id", e.UserID, "request_id", e.RequestID, "bytes", e.size())
}

func (s *ConversationLog) write(ctx context.Context) {
	for {
		select {
		case e := <-s.queue:
			s.save(e)
		case <-ctx.Done():
			for {
				select {
				case e := <-s.queue:
					s.save(e)
				default:
					return
				}
			}
		}
	}
}

func (s *ConversationLog) save(e *ConversationEntry) {
	defer s.queued.Add(-e.size())
	defer func() {
		if r := recover(); r != nil {
			slog.Error("conversation_log_panic", "panic", r, "request_id", e.RequestID)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := s.store.Save(ctx, e); err != nil {
		slog.Error("conversation_log_write_failed", "request_id", e.RequestID, "error", err)
	}
}

func (s *ConversationLog) maintain(ctx context.Context) {
	reload := time.NewTicker(conversationReloadEvery)
	defer reload.Stop()
	clean := time.NewTicker(conversationCleanupEvery)
	defer clean.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-reload.C:
			if err := s.reload(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("conversation_log_settings_failed", "error", err)
			}
			continue
		case <-clean.C:
		case <-s.cleanup:
		}
		if err := s.enforce(ctx); err != nil && ctx.Err() == nil {
			slog.Error("conversation_log_cleanup_failed", "error", err)
		}
	}
}

func (s *ConversationLog) reload(ctx context.Context) error {
	vals, err := s.settings.GetMultiple(ctx, []string{conversationSettingsKey})
	if err != nil {
		return err
	}
	next := defaultConversationSettings()
	if raw := vals[conversationSettingsKey]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &next); err != nil {
			return fmt.Errorf("decode settings: %w", err)
		}
		if !next.valid() {
			return ErrConversationSettings
		}
	}
	s.current.Store(&next)
	return nil
}

// enforce deletes entries past their retention, then the oldest days until the
// log fits its limit. The last 24 hours always stay; when they alone are too
// large, recording pauses so the log can never fill the disk.
func (s *ConversationLog) enforce(ctx context.Context) error {
	c, now := *s.current.Load(), s.now()
	deleted, err := s.store.DeleteBefore(ctx, now.Add(-time.Duration(c.RetentionDays)*conversationDay))
	if err != nil {
		return err
	}
	limit, newest := int64(c.MaxGB)<<30, now.Add(-conversationDay)
	for {
		usage, err := s.store.Usage(ctx)
		if err != nil {
			return err
		}
		if usage.Bytes <= limit {
			s.full.Store(false)
			break
		}
		if usage.Oldest == nil || !usage.Oldest.Before(newest) {
			if !s.full.Swap(true) {
				slog.Error("conversation_log_full", "bytes", usage.Bytes, "limit", limit)
			}
			break
		}
		cutoff := usage.Oldest.Add(conversationDay)
		if cutoff.After(newest) {
			cutoff = newest
		}
		n, err := s.store.DeleteBefore(ctx, cutoff)
		if err != nil {
			return err
		}
		deleted += n
	}
	if deleted > 0 {
		slog.Info("conversation_log_cleaned", "deleted", deleted)
	}
	return nil
}

// Status returns the settings and the current size.
func (s *ConversationLog) Status(ctx context.Context) (ConversationStatus, error) {
	usage, err := s.store.Usage(ctx)
	return ConversationStatus{ConversationSettings: *s.current.Load(), Usage: usage, Full: s.full.Load()}, err
}

// SaveSettings stores the administrator's choice and applies it here at once.
func (s *ConversationLog) SaveSettings(ctx context.Context, next ConversationSettings) error {
	if !next.valid() {
		return ErrConversationSettings
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err := s.settings.Set(ctx, conversationSettingsKey, string(raw)); err != nil {
		return err
	}
	s.current.Store(&next)
	select {
	case s.cleanup <- struct{}{}:
	default:
	}
	return nil
}

// List returns matching entries, newest first.
func (s *ConversationLog) List(ctx context.Context, f ConversationFilter) ([]ConversationRow, error) {
	return s.store.List(ctx, f)
}

// Get returns one entry in full, or ErrConversationNotFound.
func (s *ConversationLog) Get(ctx context.Context, id int64) (*ConversationDetail, error) {
	return s.store.Get(ctx, id)
}
