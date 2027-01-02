package httpapi

import (
	"github.com/gin-gonic/gin"

	"github.com/TokenFlux/TokenRouter/internal/pikeway"
	"github.com/TokenFlux/TokenRouter/internal/server/adminapi"
	"github.com/TokenFlux/TokenRouter/internal/server/httpx"
)

// loop_guard.go lets administrators turn the gateway's loop checks on and off.

// LoopGuardHandler serves the switch.
type LoopGuardHandler struct{ service *pikeway.LoopGuardService }

// NewLoopGuardHandler returns the handler of the switch.
func NewLoopGuardHandler(service *pikeway.LoopGuardService) *LoopGuardHandler {
	return &LoopGuardHandler{service: service}
}

// Get returns the stored state.
func (h *LoopGuardHandler) Get(c *gin.Context) {
	view, err := h.service.View(c.Request.Context())
	if err != nil {
		httpx.ErrorFrom(c, err)
		return
	}
	httpx.Success(c, view)
}

// Update stores a new state.
func (h *LoopGuardHandler) Update(c *gin.Context) {
	var input pikeway.LoopGuardInput
	if err := c.ShouldBindJSON(&input); err != nil {
		httpx.BadRequest(c, "Invalid request body")
		return
	}
	view, err := h.service.Update(c.Request.Context(), *input.Enabled)
	if err != nil {
		httpx.ErrorFrom(c, err)
		return
	}
	httpx.Success(c, view)
}

// RegisterLoopGuardRoutes adds the switch to the administrator routes.
func RegisterLoopGuardRoutes(admin *gin.RouterGroup, h *LoopGuardHandler) {
	adminapi.Register(admin, ManagementOperations["loop_guard.get"], h.Get)
	adminapi.Register(admin, ManagementOperations["loop_guard.update"], h.Update)
}
