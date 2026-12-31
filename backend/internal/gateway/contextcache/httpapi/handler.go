package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	keyhttp "github.com/TokenFlux/TokenRouter/internal/apikey/httpapi"
	"github.com/TokenFlux/TokenRouter/internal/gateway/admission"
	"github.com/TokenFlux/TokenRouter/internal/gateway/contextcache"
	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/generatecontent"
	"github.com/TokenFlux/TokenRouter/internal/identity/httpapi/authctx"
	"github.com/TokenFlux/TokenRouter/internal/protocol/gemini"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// handler.go admits cache operations and serves the ones that only read or
// delete. Callers see gateway-owned names and never learn which provider holds
// a cache. Every operation is limited to the API key and group that created it.

const (
	// Google answers an unknown and a foreign cache alike, and so does the gateway.
	notFoundMessage    = "CachedContent not found (or permission denied)"
	unavailableMessage = "The provider holding this cached content is unavailable"
	internalMessage    = "Service temporarily unavailable"

	defaultPageSize = 50
	maxPageSize     = 1000

	// recordTimeout bounds local bookkeeping after an upstream change.
	recordTimeout = 15 * time.Second
)

// Upstream performs the cache calls at Google.
type Upstream interface {
	CreateCachedContent(ctx context.Context, target *gatewayprovider.ExecutionProvider, model, displayName string, request *gemini.CachedContentCreate, read func(string) string) (gemini.CachedContentResource, error)
	ExtendCachedContent(ctx context.Context, target *gatewayprovider.ExecutionProvider, name string, ttl time.Duration, read func(string) string) (gemini.CachedContentResource, error)
	DeleteCachedContent(ctx context.Context, target *gatewayprovider.ExecutionProvider, name string, read func(string) string) error
}

// Handler serves the cachedContents resource.
type Handler struct {
	gatewayhttp.Operation

	Caches   *contextcache.Caches
	Upstream Upstream
	Guard    *admission.APICostGuard
	// Bound returns the provider holding a cache, or an error when it is unusable.
	Bound func(ctx context.Context, groupID *int64, id int64, platform string) (*gatewayprovider.SelectionResult, error)
}

// request holds the identity and output state of one admitted operation.
type request struct {
	h       *Handler
	c       *gin.Context
	key     *apikey.APIKey
	subject authctx.AuthSubject
	log     *zap.Logger
	stream  bool // shared admission output marker, never set for this resource
}

type cacheView struct {
	Name          string    `json:"name"`
	Model         string    `json:"model"`
	DisplayName   string    `json:"displayName,omitempty"`
	CreateTime    time.Time `json:"createTime"`
	UpdateTime    time.Time `json:"updateTime"`
	ExpireTime    time.Time `json:"expireTime"`
	UsageMetadata struct {
		TotalTokenCount int `json:"totalTokenCount"`
	} `json:"usageMetadata"`
}

type listView struct {
	CachedContents []cacheView `json:"cachedContents,omitempty"`
	NextPageToken  string      `json:"nextPageToken,omitempty"`
}

// begin authenticates one operation. The returned cleanup is nil when the
// response has already been written.
func (h *Handler) begin(c *gin.Context, operation string) (*request, func()) {
	done, accepted := h.BeginRequest(c, "google")
	if !accepted {
		return nil, nil
	}
	key, ok := keyhttp.GetAPIKeyFromContext(c)
	subject, authenticated := authctx.GetAuthSubjectFromContext(c)
	if !ok || !authenticated || key.Group == nil || key.GroupID == nil {
		done()
		gatewayhttp.WriteGoogleError(c, http.StatusUnauthorized, "Invalid API key")
		return nil, nil
	}
	r := &request{h: h, c: c, key: key, subject: subject}
	r.log = gatewayhttp.RequestLogger(c, "handler.gemini_cached_contents."+operation,
		zap.Int64("user_id", subject.UserID), zap.Int64("api_key_id", key.ID), zap.Int64p("group_id", key.GroupID))
	if !h.Dependencies.Ensure(c, r.log) {
		done()
		return nil, nil
	}
	return r, done
}

func (r *request) fail(status int, message string) {
	gatewayhttp.WriteGoogleError(r.c, status, message)
}

// detached keeps bookkeeping alive after the client leaves, because the change
// at Google has already happened.
func (r *request) detached() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(r.c.Request.Context()), recordTimeout)
}

// entry resolves the cache named in the path.
func (r *request) entry() *contextcache.Entry {
	entry, err := r.h.Caches.Resolve(r.c.Request.Context(), r.key.ID, r.key.GroupID, r.c.Param("id"))
	switch {
	case err == nil:
		return entry
	case errors.Is(err, contextcache.ErrNotFound):
		r.fail(http.StatusForbidden, notFoundMessage)
	default:
		r.log.Error("gemini_cached_contents.read_failed", zap.Error(err))
		r.fail(http.StatusServiceUnavailable, internalMessage)
	}
	return nil
}

// owner returns the provider that holds entry, or nil when it cannot be used.
func (r *request) owner(entry *contextcache.Entry) *gatewayprovider.ExecutionProvider {
	selected, err := r.h.Bound(r.c.Request.Context(), r.key.GroupID, entry.ProviderID, capability.PlatformGemini)
	if err != nil || selected == nil || !generatecontent.SupportsCachedContent(selected.Provider) {
		r.log.Warn("gemini_cached_contents.owner_unavailable", zap.Int64("provider_id", entry.ProviderID), zap.Error(err))
		return nil
	}
	return selected.Provider
}

// Get returns one cache.
func (h *Handler) Get(c *gin.Context) {
	r, done := h.begin(c, "get")
	if r == nil {
		return
	}
	defer done()
	if entry := r.entry(); entry != nil {
		c.JSON(http.StatusOK, view(entry))
	}
}

// List returns the caches of the calling key, newest first.
func (h *Handler) List(c *gin.Context) {
	r, done := h.begin(c, "list")
	if r == nil {
		return
	}
	defer done()
	size, err := strconv.Atoi(c.DefaultQuery("pageSize", "0"))
	if err != nil || size < 0 {
		r.fail(http.StatusBadRequest, "pageSize must be a non-negative integer")
		return
	}
	if size == 0 {
		size = defaultPageSize
	}
	size = min(size, maxPageSize)
	var before int64
	if token := c.Query("pageToken"); token != "" {
		if before, err = strconv.ParseInt(token, 36, 64); err != nil || before <= 0 {
			r.fail(http.StatusBadRequest, "pageToken is invalid")
			return
		}
	}
	entries, err := h.Caches.List(c.Request.Context(), r.key.ID, *r.key.GroupID, before, size+1)
	if err != nil {
		r.log.Error("gemini_cached_contents.list_failed", zap.Error(err))
		r.fail(http.StatusServiceUnavailable, internalMessage)
		return
	}
	out := listView{}
	if len(entries) > size {
		entries = entries[:size]
		out.NextPageToken = strconv.FormatInt(entries[size-1].ID, 36)
	}
	for _, entry := range entries {
		out.CachedContents = append(out.CachedContents, view(entry))
	}
	c.JSON(http.StatusOK, out)
}

// Delete removes a cache. Storage already paid for is not refunded. When the
// provider is gone, forgetting the binding is all that can be done.
func (h *Handler) Delete(c *gin.Context) {
	r, done := h.begin(c, "delete")
	if r == nil {
		return
	}
	defer done()
	entry := r.entry()
	if entry == nil {
		return
	}
	if owner := r.owner(entry); owner != nil {
		err := h.Upstream.DeleteCachedContent(c.Request.Context(), owner, entry.UpstreamName, c.GetHeader)
		if failure, ok := errors.AsType[*generatecontent.CachedContentError](err); err != nil && (!ok || !failure.NotFound()) {
			r.log.Warn("gemini_cached_contents.delete_failed", zap.Int64("provider_id", entry.ProviderID), zap.Error(err))
			r.fail(http.StatusBadGateway, "The cached content could not be deleted upstream")
			return
		}
	}
	ctx, cancel := r.detached()
	defer cancel()
	if err := h.Caches.Delete(ctx, entry.ID); err != nil {
		r.log.Error("gemini_cached_contents.forget_failed", zap.Error(err))
		r.fail(http.StatusServiceUnavailable, internalMessage)
		return
	}
	c.JSON(http.StatusOK, struct{}{})
}

func view(entry *contextcache.Entry) cacheView {
	out := cacheView{
		Name: entry.Name(), Model: "models/" + entry.Model, DisplayName: entry.DisplayName,
		CreateTime: entry.CreatedAt.UTC(), UpdateTime: entry.UpdatedAt.UTC(), ExpireTime: entry.ExpireTime.UTC(),
	}
	out.UsageMetadata.TotalTokenCount = entry.Tokens
	return out
}
