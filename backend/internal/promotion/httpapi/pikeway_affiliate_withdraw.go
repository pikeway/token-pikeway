package httpapi

import (
	"encoding/json"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/TokenFlux/TokenRouter/internal/identity/httpapi/authctx"
	"github.com/TokenFlux/TokenRouter/internal/promotion"
	"github.com/TokenFlux/TokenRouter/internal/server/adminapi"
	"github.com/TokenFlux/TokenRouter/internal/server/httpx"
)

var pikewayAffiliateWithdrawOperation = adminapi.Define(adminapi.Operation{
	ID: "affiliates.users.withdraw.create", Access: adminapi.SuperOnly, Module: "affiliates",
	Title: "Register offline affiliate withdrawal", TitleZH: "登记线下返利提现",
	Description: "Registers a payout already made outside this system; never sends money or credits balance. Requires confirm=true, a positive amount rounded to eight decimals and Idempotency-Key. Atomically thaws due rebates, deducts available quota and records snapshots with the administrator. Replays return the original receipt; changing user or amount for a key returns a conflict.",
	Method:      "POST", Path: "/api/v1/admin/affiliates/users/:user_id/withdraw",
	Sensitive: true, Idempotent: true, BrowserPath: "/admin/affiliates/transfers",
	Input:  adminapi.Arguments("/api/v1/admin/affiliates/users/:user_id/withdraw", nil, (*PikewayAffiliateWithdrawRequest)(nil)),
	Output: adminapi.JSONResponse((*promotion.PikewayAffiliateWithdrawal)(nil)),
})

// pikeway_affiliate_withdraw.go registers an already completed offline payout.

type PikewayAffiliateWithdrawRequest struct {
	Amount  json.Number `json:"amount" binding:"required"`
	Confirm bool        `json:"confirm" binding:"required"`
}

// JSONSchemaDefinition preserves exact decimal string input alongside JSON
// numbers, both accepted by json.Number without a float conversion.
func (PikewayAffiliateWithdrawRequest) JSONSchemaDefinition() map[string]any {
	return map[string]any{
		"type": "object", "additionalProperties": false,
		"required": []string{"amount", "confirm"},
		"properties": map[string]any{
			"amount": map[string]any{"anyOf": []any{
				map[string]any{"type": "number"},
				map[string]any{"type": "string", "pattern": `^[0-9]+(\.[0-9]+)?$`, "maxLength": 40},
			}},
			"confirm": map[string]any{"type": "boolean", "const": true},
		},
	}
}

func pikewayRegisterAffiliateWithdrawal(group *gin.RouterGroup, endpoint *AffiliateHandler) {
	adminapi.Register(group, pikewayAffiliateWithdrawOperation, endpoint.PikewayWithdraw)
}

func (h *AffiliateHandler) PikewayWithdraw(c *gin.Context) {
	userID, err := strconv.ParseInt(c.Param("user_id"), 10, 64)
	if err != nil || userID <= 0 {
		httpx.BadRequest(c, "Invalid user_id")
		return
	}
	var input PikewayAffiliateWithdrawRequest
	if err := httpx.BindJSONStrict(c, &input); err != nil || !input.Confirm {
		httpx.BadRequest(c, "Explicit confirmation and amount required")
		return
	}
	subject, ok := authctx.GetAuthSubjectFromContext(c)
	if !ok {
		httpx.Unauthorized(c, "Administrator identity required")
		return
	}
	receipt, replay, err := h.affiliateService.PikewayRegisterOfflineWithdrawal(c.Request.Context(), subject.UserID, userID, input.Amount.String(), c.GetHeader("Idempotency-Key"))
	if err != nil {
		httpx.ErrorFrom(c, err)
		return
	}
	if replay {
		c.Header("X-Idempotency-Replayed", "true")
	}
	httpx.Success(c, receipt)
}
