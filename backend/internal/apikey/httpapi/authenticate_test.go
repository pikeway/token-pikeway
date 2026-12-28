package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	"github.com/TokenFlux/TokenRouter/internal/identity/httpapi/authctx"
	"github.com/TokenFlux/TokenRouter/internal/infra/telemetry"
)

// TestRecordAccessOwnershipDoesNotAuthenticate records loaded Key, actor and
// team identifiers into telemetry before admission. It checks those
// observations are populated while authenticated principal and subject context
// remain absent.
func TestRecordAccessOwnershipDoesNotAuthenticate(t *testing.T) {
	var latest telemetry.RequestRecord
	ctx := telemetry.WithRequestCapture(context.Background(), telemetry.RequestRecord{RequestID: "request", StartedAt: time.Now(), State: "running"}, func(record telemetry.RequestRecord) { latest = record })
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil).WithContext(ctx)
	teamID := int64(9)
	recordAccessOwnership(c, &apikey.AccessSnapshot{ActorUserID: 42, KeyID: 8, TeamID: &teamID})
	require.Equal(t, int64(42), latest.UserID)
	require.Equal(t, int64(8), latest.APIKeyID)
	require.Equal(t, teamID, latest.TeamID)
	_, authenticated := authctx.GetPrincipal(c)
	require.False(t, authenticated)
	_, subject := authctx.GetAuthSubjectFromContext(c)
	require.False(t, subject)
}

// lookupRepository answers credential lookups with a configured callback.
type lookupRepository struct {
	apikey.APIKeyRepository // unused repository methods require setup
	lookup                  func(context.Context) error
}

// GetByKeyForAuth returns no key and the callback's error.
func (r lookupRepository) GetByKeyForAuth(ctx context.Context, _ string) (*apikey.APIKey, error) {
	return nil, r.lookup(ctx)
}

// TestAuthenticateSeparatesClientFaultsFromServerErrors covers a client that
// leaves during the lookup, a credential PostgreSQL cannot accept, and a real
// storage failure, in both protocol shapes.
func TestAuthenticateSeparatesClientFaultsFromServerErrors(t *testing.T) {
	for _, google := range []bool{false, true} {
		run := func(credential string, lookup func(context.Context, context.CancelFunc) error) int {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			service := apikey.NewAPIKeyService(lookupRepository{lookup: func(ctx context.Context) error { return lookup(ctx, cancel) }}, nil, nil, nil, nil, nil, &apikey.Options{})
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil).WithContext(ctx)
			c.Request.Header.Set("x-goog-api-key", credential)
			_, ok := Authenticate(c, service, AuthenticationOptions{Google: google})
			require.False(t, ok)
			require.True(t, c.IsAborted())
			return recorder.Code
		}
		require.Equal(t, statusClientClosedRequest, run("sk-client-left", func(ctx context.Context, cancel context.CancelFunc) error {
			cancel()
			return ctx.Err()
		}))
		require.Equal(t, http.StatusInternalServerError, run("sk-storage-down", func(context.Context, context.CancelFunc) error {
			return errors.New("storage down")
		}))
		require.Equal(t, http.StatusUnauthorized, run("sk-\xff\xfe", func(context.Context, context.CancelFunc) error {
			t.Error("a non-UTF-8 credential must not reach the repository")
			return nil
		}))
	}
}
