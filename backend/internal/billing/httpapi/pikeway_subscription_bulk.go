package httpapi

import (
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/TokenFlux/TokenRouter/internal/billing"
	"github.com/TokenFlux/TokenRouter/internal/idempotency"
	"github.com/TokenFlux/TokenRouter/internal/server/adminapi"
	"github.com/TokenFlux/TokenRouter/internal/server/httpx"
)

// pikeway_subscription_bulk.go exposes confirmed, durable batch maintenance.

var pikewaySubscriptionBulkOperation = adminapi.Define(adminapi.Operation{
	ID: "subscriptions.bulk_action.create", Access: adminapi.SuperOnly, Module: "subscriptions",
	Title: "Apply subscription batch action", TitleZH: "批量管理订阅",
	Description: "Requires confirm=true and Idempotency-Key. Applies signed additive extend, selected reset_quota windows, revoke, or restore to at most 100 positive subscription IDs. Deduplicates in first occurrence order. Each item commits independently with a durable result; a replay resumes unfinished items and returns saved successes and failures. A new key is required to intentionally retry failed items. Uses plan-grant renewal chains and rejects refund-held mutations.",
	Method:      "POST", Path: "/api/v1/admin/subscriptions/bulk-action",
	Sensitive: true, Idempotent: true, BrowserPath: "/admin/subscriptions",
	Input:  adminapi.Arguments("/api/v1/admin/subscriptions/bulk-action", nil, (*billing.PikewaySubscriptionBulkInput)(nil)),
	Output: adminapi.JSONResponse((*billing.PikewaySubscriptionBulkResult)(nil)),
})

func pikewayRegisterSubscriptionBulkRoutes(group *gin.RouterGroup, endpoint *AdminSubscriptionHandler) {
	adminapi.Register(group, pikewaySubscriptionBulkOperation, endpoint.PikewayBulkAction)
}

func (h *AdminSubscriptionHandler) PikewayBulkAction(c *gin.Context) {
	var input billing.PikewaySubscriptionBulkInput
	if err := httpx.BindJSONStrict(c, &input); err != nil {
		httpx.BadRequest(c, "Invalid request")
		return
	}
	if err := input.Validate(); err != nil {
		httpx.ErrorFrom(c, err)
		return
	}
	key, err := idempotency.NormalizeIdempotencyKey(c.GetHeader("Idempotency-Key"))
	if err != nil {
		httpx.ErrorFrom(c, err)
		return
	}
	if key == "" {
		httpx.BadRequest(c, "Idempotency-Key is required")
		return
	}
	actor := adminID(c)
	if actor <= 0 {
		httpx.Unauthorized(c, "Administrator identity required")
		return
	}
	identity := idempotency.BuildIdempotencyKeyHash("pikeway.subscriptions.bulk", strconv.FormatInt(actor, 10), "POST", "/api/v1/admin/subscriptions/bulk-action", key)
	result, replay, err := h.subscriptionService.PikewayBulkSubscriptionAction(c.Request.Context(), identity, &input)
	if err != nil {
		httpx.ErrorFrom(c, err)
		return
	}
	if replay {
		c.Header("X-Idempotency-Replayed", "true")
	}
	httpx.Success(c, result)
}
