package contextcache

import (
	"context"
	"crypto/rand"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/TokenFlux/TokenRouter/internal/routing"
)

const (
	// MaxTTL is the longest lifetime one request can buy. Storage is charged in
	// advance, so this also bounds a single charge.
	MaxTTL = 24 * time.Hour

	namePrefix = "cachedContents/"
	// changeLease outlives one upstream change and the write that records it.
	changeLease = 2 * time.Minute
)

var (
	// ErrNotFound covers unknown, expired, deleted, and foreign caches alike.
	ErrNotFound = errors.New("cached content not found")
	// ErrBusy reports that another change of the same cache is in progress.
	ErrBusy = errors.New("cached content is being changed")

	publicID = regexp.MustCompile(`^[a-z0-9]{1,64}$`)
)

// Entry is one cache visible to the API key that created it.
type Entry struct {
	ID           int64
	PublicID     string
	APIKeyID     int64
	GroupID      int64
	ProviderID   int64
	UpstreamName string
	Model        string // model after the key alias, which every use must repeat
	// UpstreamModel sets the storage price of a later extension.
	UpstreamModel string
	DisplayName   string
	Tokens        int
	Pricing       routing.PricingUsageFields // pricing choice made at creation
	CreatedAt     time.Time
	UpdatedAt     time.Time
	ExpireTime    time.Time
}

// Store persists caches. Reads never return deleted or expired entries.
type Store interface {
	Create(ctx context.Context, entry *Entry) error
	Get(ctx context.Context, apiKeyID, groupID int64, publicID string) (*Entry, error)
	// List returns entries newest first, starting below before when it is positive.
	List(ctx context.Context, apiKeyID, groupID, before int64, limit int) ([]*Entry, error)
	// Lock reserves an unchanged entry for one change until the lease ends.
	Lock(ctx context.Context, entry *Entry, lease time.Duration) (bool, error)
	// Unlock ends the change and records the expiration held by entry.
	Unlock(ctx context.Context, entry *Entry) error
	Delete(ctx context.Context, id int64) error
}

// Caches resolves and changes stored entries.
type Caches struct{ Store }

// Name returns the resource name shown to the client.
func (e *Entry) Name() string { return namePrefix + e.PublicID }

// NewCaches binds the entry store.
func NewCaches(store Store) *Caches { return &Caches{Store: store} }

// NewPublicID returns an unguessable name part for a new cache.
func NewPublicID() string { return strings.ToLower(rand.Text()) }

// Resolve returns the live entry that a key may use from its current group.
func (c *Caches) Resolve(ctx context.Context, apiKeyID int64, groupID *int64, name string) (*Entry, error) {
	id := strings.TrimPrefix(strings.TrimSpace(name), namePrefix)
	if c == nil || groupID == nil || !publicID.MatchString(id) {
		return nil, ErrNotFound
	}
	return c.Get(ctx, apiKeyID, *groupID, id)
}

// Begin reserves an entry for one change. Concurrent changes would otherwise
// each charge an extension measured from the same old expiration.
func (c *Caches) Begin(ctx context.Context, entry *Entry) error {
	locked, err := c.Lock(ctx, entry, changeLease)
	if err == nil && !locked {
		err = ErrBusy
	}
	return err
}

// Expiration bounds the time Google reports by the one that was requested.
func Expiration(reported, requested time.Time) time.Time {
	if reported.IsZero() || reported.After(requested) {
		return requested
	}
	return reported
}

// StorageTokenHours measures tokens kept for a duration.
func StorageTokenHours(tokens int, kept time.Duration) float64 {
	return float64(max(tokens, 0)) * max(kept, 0).Hours()
}
