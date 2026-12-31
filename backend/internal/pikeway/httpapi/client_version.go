package httpapi

import (
	"context"
	"errors"

	"github.com/gin-gonic/gin"

	"github.com/TokenFlux/TokenRouter/internal/pikeway"
	"github.com/TokenFlux/TokenRouter/internal/server/adminapi"
	"github.com/TokenFlux/TokenRouter/internal/server/httpx"
)

// client_version.go exposes administrator client release controls without credentials.

type clientVersionService interface {
	Refresh(context.Context) error
	Snapshot() pikeway.ClientVersionView
	Update(context.Context, pikeway.ClientVersionInput) (pikeway.ClientVersionView, error)
}

type ClientVersionHandler struct{ service clientVersionService }

func NewClientVersionHandler(service *pikeway.ClientVersionService) *ClientVersionHandler {
	return &ClientVersionHandler{service: service}
}

func (h *ClientVersionHandler) Get(c *gin.Context) {
	if err := h.service.Refresh(c.Request.Context()); err != nil {
		httpx.ErrorFrom(c, err)
		return
	}
	httpx.Success(c, h.service.Snapshot())
}

func (h *ClientVersionHandler) Update(c *gin.Context) {
	var input pikeway.ClientVersionInput
	if err := c.ShouldBindJSON(&input); err != nil {
		httpx.BadRequest(c, "Invalid request body")
		return
	}
	value, err := h.service.Update(c.Request.Context(), input)
	if errors.Is(err, pikeway.ErrClientVersion) {
		httpx.BadRequest(c, "Client version must be empty or a supported stable three-part release")
		return
	}
	if err != nil {
		httpx.ErrorFrom(c, err)
		return
	}
	httpx.Success(c, value)
}

func RegisterClientVersionRoutes(admin *gin.RouterGroup, h *ClientVersionHandler) {
	adminapi.Register(admin, ManagementOperations["client_version.get"], h.Get)
	adminapi.Register(admin, ManagementOperations["client_version.update"], h.Update)
}
