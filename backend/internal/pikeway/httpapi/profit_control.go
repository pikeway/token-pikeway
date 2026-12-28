package httpapi

import (
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/TokenFlux/TokenRouter/internal/pikeway"
	"github.com/TokenFlux/TokenRouter/internal/server/adminapi"
	"github.com/TokenFlux/TokenRouter/internal/server/httpx"
)

// profit_control.go serves the margin rules of the groups. Only administrators
// may read them: with the group's price they reveal the operator's costs.

type ProfitControlHandler struct {
	service *pikeway.ProfitControlService
}

func NewProfitControlHandler(s *pikeway.ProfitControlService) *ProfitControlHandler {
	return &ProfitControlHandler{service: s}
}

// AdminConfig GET /api/v1/admin/profit-control: {"groups": {"<group id>": rule}}
func (h *ProfitControlHandler) AdminConfig(c *gin.Context) {
	rules, err := h.service.Rules(c.Request.Context())
	if err != nil {
		httpx.InternalError(c, "Failed to load")
		return
	}
	httpx.Success(c, gin.H{"groups": rules})
}

// AdminSetGroup PUT /api/v1/admin/profit-control/groups/:id
func (h *ProfitControlHandler) AdminSetGroup(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		httpx.BadRequest(c, "Invalid group id")
		return
	}
	var in pikeway.ProfitControlRule
	if err := c.ShouldBindJSON(&in); err != nil {
		httpx.BadRequest(c, "Invalid request body")
		return
	}
	if err := h.service.SetRule(c.Request.Context(), id, in); err != nil {
		httpx.ErrorFrom(c, err)
		return
	}
	httpx.Success(c, in)
}

// RegisterProfitControlRoutes mounts the rules on the administrators' API.
func RegisterProfitControlRoutes(admin *gin.RouterGroup, h *ProfitControlHandler) {
	adminapi.Register(admin, ManagementOperations["profit_control.list"], h.AdminConfig)
	adminapi.Register(admin, ManagementOperations["profit_control.groups.update"], h.AdminSetGroup)
}
