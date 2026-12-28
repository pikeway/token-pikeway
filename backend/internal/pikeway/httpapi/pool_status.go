package httpapi

import (
	"errors"
	"log/slog"
	"strconv"

	"github.com/gin-gonic/gin"

	audithttp "github.com/TokenFlux/TokenRouter/internal/audit/httpapi"
	"github.com/TokenFlux/TokenRouter/internal/billing"
	"github.com/TokenFlux/TokenRouter/internal/identity/httpapi/authctx"
	"github.com/TokenFlux/TokenRouter/internal/pikeway"
	"github.com/TokenFlux/TokenRouter/internal/server/adminapi"
	"github.com/TokenFlux/TokenRouter/internal/server/httpx"
)

// pool_status.go serves the customers' pool page and its administrator switches.

type PoolStatusHandler struct {
	service *pikeway.PoolStatusService
}

func NewPoolStatusHandler(s *pikeway.PoolStatusService) *PoolStatusHandler {
	return &PoolStatusHandler{service: s}
}

// List GET /api/v1/pool-status: the pools of the caller's opted-in groups.
func (h *PoolStatusHandler) List(c *gin.Context) {
	subject, ok := authctx.GetAuthSubjectFromContext(c)
	if !ok {
		httpx.Unauthorized(c, "User not authenticated")
		return
	}
	groups, err := h.service.ForUser(c.Request.Context(), subject.UserID)
	if err != nil {
		httpx.InternalError(c, "Failed to load pool status")
		return
	}
	httpx.Success(c, gin.H{"groups": groups})
}

// AdminConfig GET /api/v1/admin/pool-status/config
func (h *PoolStatusHandler) AdminConfig(c *gin.Context) {
	groups, err := h.service.GroupOptions(c.Request.Context())
	if err != nil {
		httpx.InternalError(c, "Failed to load groups")
		return
	}
	httpx.Success(c, gin.H{"groups": groups})
}

type poolStatusGroupInput struct {
	Visible bool `json:"visible"`
}

// AdminSetGroup PUT /api/v1/admin/pool-status/groups/:id {"visible": bool}
func (h *PoolStatusHandler) AdminSetGroup(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		httpx.BadRequest(c, "Invalid group id")
		return
	}
	var in poolStatusGroupInput
	if err := c.ShouldBindJSON(&in); err != nil {
		httpx.BadRequest(c, "Invalid request body")
		return
	}
	if err := h.service.SetGroupVisible(c.Request.Context(), id, in.Visible); err != nil {
		if errors.Is(err, pikeway.ErrPoolStatusUnknownGroup) {
			httpx.BadRequest(c, "Unknown or inactive group")
			return
		}
		httpx.InternalError(c, "Failed to save")
		return
	}
	httpx.Success(c, gin.H{"id": id, "visible": in.Visible})
}

type poolSwitchInput struct {
	Enabled *bool `json:"enabled" binding:"required"`
}

// SwitchAccount PUT /api/v1/pool-status/groups/:id/accounts/:key {"enabled": bool}
func (h *PoolStatusHandler) SwitchAccount(c *gin.Context) {
	subject, ok := authctx.GetAuthSubjectFromContext(c)
	if !ok {
		httpx.Unauthorized(c, "User not authenticated")
		return
	}
	groupID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || groupID <= 0 {
		httpx.BadRequest(c, "Invalid group id")
		return
	}
	var in poolSwitchInput
	if err := c.ShouldBindJSON(&in); err != nil {
		httpx.BadRequest(c, "Invalid request body")
		return
	}
	accountID, err := h.service.SwitchAccount(c.Request.Context(), subject.UserID, groupID, c.Param("key"), *in.Enabled)
	audithttp.SetAuditAction(c, "pool_status.account.switch")
	switch {
	case err == nil:
		slog.Info("pool_account_switch_requested", "provider_id", accountID, "user_id", subject.UserID, "enabled", *in.Enabled)
		httpx.Success(c, gin.H{"enabled": *in.Enabled})
	case errors.Is(err, pikeway.ErrPoolSwitchNotAllowed):
		httpx.Forbidden(c, err.Error())
	case errors.Is(err, pikeway.ErrPoolSwitchNotFound):
		httpx.NotFound(c, err.Error())
	case errors.Is(err, pikeway.ErrPoolSwitchShared):
		httpx.BadRequest(c, err.Error())
	default:
		slog.Error("pool_account_switch_failed", "account_id", accountID, "error", err)
		httpx.InternalError(c, "Failed to save")
	}
}

type poolUserSwitchInput struct {
	Allowed bool `json:"allowed"`
}

// AdminSetUserSwitch PUT /api/v1/admin/pool-status/groups/:id/user-switch {"allowed": bool}
func (h *PoolStatusHandler) AdminSetUserSwitch(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		httpx.BadRequest(c, "Invalid group id")
		return
	}
	var in poolUserSwitchInput
	if err := c.ShouldBindJSON(&in); err != nil {
		httpx.BadRequest(c, "Invalid request body")
		return
	}
	if err := h.service.SetGroupUserSwitch(c.Request.Context(), id, in.Allowed); err != nil {
		if errors.Is(err, pikeway.ErrPoolSwitchNotAllowed) {
			httpx.BadRequest(c, "The group must be active, exclusive and have its pool visible")
			return
		}
		slog.Error("pool_user_switch_save_failed", "group_id", id, "error", err)
		httpx.InternalError(c, "Failed to save")
		return
	}
	httpx.Success(c, gin.H{"id": id, "allowed": in.Allowed})
}

// AdminRestoreAccount POST /api/v1/admin/pool-status/accounts/:id/restore
func (h *PoolStatusHandler) AdminRestoreAccount(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		httpx.BadRequest(c, "Invalid account id")
		return
	}
	if err := h.service.RestoreAccount(c.Request.Context(), id); err != nil {
		if errors.Is(err, billing.ErrProviderNotFound) {
			httpx.NotFound(c, "Provider not found")
			return
		}
		slog.Error("pool_account_restore_failed", "account_id", id, "error", err)
		httpx.InternalError(c, "Failed to save")
		return
	}
	httpx.Success(c, gin.H{"id": id})
}

// RegisterUserRoutes mounts the customers' pool page. heavy limits its queries.
func RegisterUserRoutes(authenticated *gin.RouterGroup, h *PoolStatusHandler, heavy gin.HandlerFunc) {
	g := authenticated.Group("/pool-status", heavy)
	g.GET("", h.List)
	g.PUT("/groups/:id/accounts/:key", h.SwitchAccount)
}

// RegisterAdminRoutes mounts the administrator switches of the pool page.
func RegisterAdminRoutes(admin *gin.RouterGroup, h *PoolStatusHandler) {
	adminapi.Register(admin, ManagementOperations["pool_status.config.list"], h.AdminConfig)
	adminapi.Register(admin, ManagementOperations["pool_status.groups.update"], h.AdminSetGroup)
	adminapi.Register(admin, ManagementOperations["pool_status.groups.user_switch.update"], h.AdminSetUserSwitch)
	adminapi.Register(admin, ManagementOperations["pool_status.providers.restore.create"], h.AdminRestoreAccount)
}
