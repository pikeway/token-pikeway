package httpapi

import (
	"encoding/json/v2"
	"net/http"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	"github.com/TokenFlux/TokenRouter/internal/gateway/requeststate"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/codec/interactions"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// text_interactions.go admits Gemini Interactions requests. The strict decoder
// runs before moderation and provider selection, so a request for stored state,
// background work, audio, video or server tools costs nothing and affects no provider.

// GeminiInteractions handles the creation of a stateless interaction.
// @project-doc docs/interfaces/gemini_upstream.md#gemini_interactions_review
func (h *TextHandler) GeminiInteractions(c *gin.Context) {
	h.serveText(c, protocol.ProtocolGeminiInteractions)
}

func (h *TextHandler) prepareInteractions(c *gin.Context, in *textIngress) {
	apiKey, reqLog, body := in.key, in.log, in.body
	if err := requeststate.ValidateRequestObject(c.Request.Context(), body); err != nil {
		gatewayhttp.LogRequestBodyParseFailure(reqLog, body, err)
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", gatewayhttp.RequestBodyParseErrorMessage(err))
		return
	}
	requeststate.ClearBodyValidationMemo(c.Request.Context())
	body = h.prompt.ApplyUserPromptReplacementToBody(c.Request.Context(), body, string(protocol.ProtocolGeminiInteractions))
	request, err := interactions.DecodeRequest(body)
	if err != nil {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}
	if request.Model == "" {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "model is required")
		return
	}
	apiKey, err = gatewayhttp.ResolveClientGroupForRequest(c, h.bindings.ClientGroupFallback, apiKey, in.source)
	if err != nil {
		gatewayhttp.WriteClientGroupFallbackError(c, err, h.errorResponse)
		return
	}
	intent := request.ImageIntent()
	c.Request = c.Request.WithContext(requeststate.WithImageIntent(c.Request.Context(), intent))
	plan, admitted, err := gatewayhttp.BindTextRoute(c, apiKey.Group, h.Plan(c.Request.Context(), apiKey, request.Model), in.source, body)
	if err != nil {
		h.errorResponse(c, http.StatusForbidden, "permission_error", err.Error())
		return
	}
	reqLog = reqLog.With(zap.String("model", request.Model), zap.Bool("stream", request.Stream))
	if !h.moderateText(c, in, apiKey, reqLog, request.Model, request.Stream, body) {
		return
	}
	if intent.Explicit {
		release, acquired := h.ImageSlot(c, in.started, true)
		if !acquired {
			return
		}
		if release != nil {
			defer release()
		}
	}
	h.dispatchText(c, in, apiKey, reqLog, &textSession{
		groupMapping: plan.Mapping(), body: body, sessionHashBody: interactionSessionBody(request),
		reqModel: request.Model, reqStream: request.Stream, forwardBody: admitted,
	})
}

// interactionSessionBody writes the parts of a request that identify its
// conversation in the Responses form, which is what session resolution reads.
func interactionSessionBody(request *ir.Request) []byte {
	type turn struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	view := struct {
		Model        string `json:"model"`
		Instructions string `json:"instructions,omitzero"`
		CacheKey     string `json:"prompt_cache_key,omitzero"`
		Input        []turn `json:"input"`
	}{Model: request.Model, CacheKey: request.CacheKey}
	for _, part := range request.System {
		view.Instructions += part.Text
	}
	for _, message := range request.Messages {
		if message.Role != ir.RoleUser {
			continue
		}
		item := turn{Role: "user"}
		for _, part := range message.Parts {
			item.Content += part.Text
		}
		view.Input = append(view.Input, item)
	}
	// The decoder already rejected strings that are not valid UTF-8.
	body, _ := json.Marshal(view)
	return body
}
