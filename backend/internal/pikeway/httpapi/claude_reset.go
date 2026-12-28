package httpapi

import (
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/TokenFlux/TokenRouter/internal/pikeway"
	"github.com/TokenFlux/TokenRouter/internal/server/adminapi"
	"github.com/TokenFlux/TokenRouter/internal/server/httpx"
)

// claude_reset.go serves the limit resets of Claude providers to administrators.

type ClaudeResetHandler struct {
	service *pikeway.ClaudeResetService
}

func NewClaudeResetHandler(s *pikeway.ClaudeResetService) *ClaudeResetHandler {
	return &ClaudeResetHandler{service: s}
}

// Get GET /api/v1/admin/providers/:id/claude/reset-credits
func (h *ClaudeResetHandler) Get(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		httpx.BadRequest(c, "Invalid provider ID")
		return
	}
	credits, err := h.service.Query(c.Request.Context(), id)
	if httpx.ErrorFrom(c, err) {
		return
	}
	httpx.Success(c, credits)
}

type claudeResetRedeemInput struct {
	// OperationKey names one confirmation: repeating it returns the first outcome
	// and never consumes a second credit.
	OperationKey string `json:"operation_key" binding:"required"`
}

// Redeem POST /api/v1/admin/providers/:id/claude/reset-credits/redeem
func (h *ClaudeResetHandler) Redeem(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		httpx.BadRequest(c, "Invalid provider ID")
		return
	}
	var in claudeResetRedeemInput
	if err := c.ShouldBindJSON(&in); err != nil {
		httpx.BadRequest(c, "operation_key is required")
		return
	}
	outcome, err := h.service.Redeem(c.Request.Context(), id, in.OperationKey)
	if httpx.ErrorFrom(c, err) {
		return
	}
	httpx.Success(c, outcome)
}

// RegisterClaudeResetRoutes mounts the limit resets of Claude providers.
func RegisterClaudeResetRoutes(admin *gin.RouterGroup, h *ClaudeResetHandler) {
	adminapi.Register(admin, ManagementOperations["providers.claude.reset_credits.list"], h.Get)
	adminapi.Register(admin, ManagementOperations["providers.claude.reset_credits.redeem.create"], h.Redeem)
}
