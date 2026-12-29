package httpapi

import (
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/TokenFlux/TokenRouter/internal/pikeway"
	"github.com/TokenFlux/TokenRouter/internal/server/adminapi"
	"github.com/TokenFlux/TokenRouter/internal/server/httpx"
)

// platform_quota.go serves one user's spending limits per provider platform.

type PlatformQuotaHandler struct{ service *pikeway.PlatformQuotaService }

type platformQuotaInput struct {
	// Quotas is the complete set by platform; platforms left out lose their limit.
	Quotas map[string]pikeway.PlatformQuota `json:"quotas" binding:"required"`
}

func NewPlatformQuotaHandler(s *pikeway.PlatformQuotaService) *PlatformQuotaHandler {
	return &PlatformQuotaHandler{service: s}
}

// AdminGet GET /api/v1/admin/platform-quotas/users/:id
func (h *PlatformQuotaHandler) AdminGet(c *gin.Context) {
	id, ok := platformQuotaUser(c)
	if !ok {
		return
	}
	quotas, err := h.service.User(c.Request.Context(), id)
	if err != nil {
		httpx.InternalError(c, "Failed to load")
		return
	}
	httpx.Success(c, gin.H{"platforms": quotas})
}

// AdminSet PUT /api/v1/admin/platform-quotas/users/:id
func (h *PlatformQuotaHandler) AdminSet(c *gin.Context) {
	id, ok := platformQuotaUser(c)
	if !ok {
		return
	}
	var in platformQuotaInput
	if err := c.ShouldBindJSON(&in); err != nil {
		httpx.BadRequest(c, "Invalid request body")
		return
	}
	if err := h.service.SetUser(c.Request.Context(), id, in.Quotas); err != nil {
		httpx.ErrorFrom(c, err)
		return
	}
	h.AdminGet(c)
}

func platformQuotaUser(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		httpx.BadRequest(c, "Invalid user id")
		return 0, false
	}
	return id, true
}

// RegisterPlatformQuotaRoutes mounts the limits on the administrators' API.
func RegisterPlatformQuotaRoutes(admin *gin.RouterGroup, h *PlatformQuotaHandler) {
	adminapi.Register(admin, ManagementOperations["platform_quotas.users.get"], h.AdminGet)
	adminapi.Register(admin, ManagementOperations["platform_quotas.users.update"], h.AdminSet)
}
