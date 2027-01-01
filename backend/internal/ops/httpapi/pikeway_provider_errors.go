package httpapi

import (
	"github.com/gin-gonic/gin"

	"github.com/TokenFlux/TokenRouter/internal/ops"
	"github.com/TokenFlux/TokenRouter/internal/server/adminapi"
	response "github.com/TokenFlux/TokenRouter/internal/server/httpx"
)

// pikeway_provider_errors.go exposes bounded provider attempt counts under the
// existing administrator middleware and MCP read-operation catalog.

var pikewayProviderErrorsOperation = adminapi.Define(adminapi.Operation{
	ID: "ops.pikeway_provider_errors.query", Access: adminapi.SuperOnly, Module: "ops", Title: "Provider upstream failure attempts",
	Description: "Count retained upstream failure attempts by provider and server-calendar day, including recovered retries and streamed errors with HTTP 200. Excludes final request failures, legacy summaries and count-token probes. This is observed data, not a complete audit. Status observed permits zero counts; disabled monitoring, query failures and timeouts return null counts. Available through read_operation.",
	TitleZH:     "提供商上游失败尝试", Output: adminapi.JSONResponse((*ops.PikewayProviderErrorResponse)(nil)),
	Method: "POST", Path: "/api/v1/admin/ops/pikeway/provider-errors", ReadOnly: true, Response: "json", BrowserPath: "/admin/providers",
	Input: adminapi.Arguments("/api/v1/admin/ops/pikeway/provider-errors", []string{}, (*PikewayProviderErrorsRequest)(nil)),
})

type PikewayProviderErrorsRequest struct {
	ProviderIDs []int64 `json:"provider_ids" binding:"required,min=1,max=500"`
	Days        int     `json:"days" binding:"required,min=1,max=90"`
}

func registerPikewayProviderErrorRoutes(group *gin.RouterGroup, endpoint *OpsHandler) {
	adminapi.Register(group, pikewayProviderErrorsOperation, endpoint.PikewayProviderErrors)
}

func (h *OpsHandler) PikewayProviderErrors(c *gin.Context) {
	var req PikewayProviderErrorsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid provider error query")
		return
	}
	if h.opsService == nil {
		response.Error(c, 503, "Ops service unavailable")
		return
	}
	out, err := h.opsService.PikewayProviderErrors(c.Request.Context(), req.ProviderIDs, req.Days)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, out)
}
