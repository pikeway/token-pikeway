package httpapi

import (
	"errors"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/TokenFlux/TokenRouter/internal/pikeway"
	"github.com/TokenFlux/TokenRouter/internal/server/adminapi"
	"github.com/TokenFlux/TokenRouter/internal/server/httpx"
)

// antigravity_gate.go serves the administrator setting of the "Antigravity
// clients only" groups.

type AntigravityGateHandler struct {
	service *pikeway.AntigravityGateService
}

func NewAntigravityGateHandler(s *pikeway.AntigravityGateService) *AntigravityGateHandler {
	return &AntigravityGateHandler{service: s}
}

// AdminConfig GET /api/v1/admin/antigravity-gate: {"modes": {"<group id>": "log"|"block"}}
func (h *AntigravityGateHandler) AdminConfig(c *gin.Context) {
	modes, err := h.service.Modes(c.Request.Context())
	if err != nil {
		httpx.InternalError(c, "Failed to load")
		return
	}
	httpx.Success(c, gin.H{"modes": modes})
}

type antigravityGateInput struct {
	Mode string `json:"mode"`
}

// AdminSetGroup PUT /api/v1/admin/antigravity-gate/groups/:id {"mode": "off"|"log"|"block"}
func (h *AntigravityGateHandler) AdminSetGroup(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		httpx.BadRequest(c, "Invalid group id")
		return
	}
	var in antigravityGateInput
	if err := c.ShouldBindJSON(&in); err != nil {
		httpx.BadRequest(c, "Invalid request body")
		return
	}
	switch err := h.service.SetMode(c.Request.Context(), id, in.Mode); {
	case errors.Is(err, pikeway.ErrAntigravityGateMode), errors.Is(err, pikeway.ErrAntigravityGateGroup):
		httpx.BadRequest(c, err.Error())
	case err != nil:
		httpx.InternalError(c, "Failed to save")
	default:
		httpx.Success(c, gin.H{"id": id, "mode": in.Mode})
	}
}

// RegisterAntigravityGateRoutes mounts the setting on the administrators' API.
func RegisterAntigravityGateRoutes(admin *gin.RouterGroup, h *AntigravityGateHandler) {
	adminapi.Register(admin, ManagementOperations["antigravity_gate.list"], h.AdminConfig)
	adminapi.Register(admin, ManagementOperations["antigravity_gate.groups.update"], h.AdminSetGroup)
}
