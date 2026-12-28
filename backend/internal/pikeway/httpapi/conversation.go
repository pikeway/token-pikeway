package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/TokenFlux/TokenRouter/internal/pikeway"
	"github.com/TokenFlux/TokenRouter/internal/server/adminapi"
	"github.com/TokenFlux/TokenRouter/internal/server/httpx"
)

// conversation.go serves the conversation log to administrators.

type ConversationHandler struct {
	log *pikeway.ConversationLog
}

func NewConversationHandler(log *pikeway.ConversationLog) *ConversationHandler {
	return &ConversationHandler{log: log}
}

// List GET /api/v1/admin/conversations
func (h *ConversationHandler) List(c *gin.Context) {
	num := func(value string) int64 {
		n, _ := strconv.ParseInt(value, 10, 64)
		return n
	}
	at := func(value string) time.Time {
		t, _ := time.Parse(time.RFC3339, value)
		return t
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	rows, err := h.log.List(ctx, pikeway.ConversationFilter{
		UserID: num(c.Query("user_id")), ProviderID: num(c.Query("provider_id")), Conversation: c.Query("conversation"), Query: c.Query("q"),
		From: at(c.Query("from")), To: at(c.Query("to")), BeforeID: num(c.Query("before_id")), LatestOnly: c.Query("latest") == "1", Limit: int(num(c.Query("limit"))),
	})
	if err != nil {
		slog.Error("conversation_log_list_failed", "error", err)
		httpx.InternalError(c, "Failed to load conversations")
		return
	}
	httpx.Success(c, gin.H{"items": rows})
}

// Get GET /api/v1/admin/conversations/:id
func (h *ConversationHandler) Get(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		httpx.BadRequest(c, "Invalid id")
		return
	}
	d, err := h.log.Get(c.Request.Context(), id)
	if errors.Is(err, pikeway.ErrConversationNotFound) {
		httpx.NotFound(c, "Conversation not found")
		return
	}
	if err != nil {
		slog.Error("conversation_log_get_failed", "id", id, "error", err)
		httpx.InternalError(c, "Failed to load conversation")
		return
	}
	httpx.Success(c, d)
}

// GetSettings GET /api/v1/admin/conversations/settings
func (h *ConversationHandler) GetSettings(c *gin.Context) {
	status, err := h.log.Status(c.Request.Context())
	if err != nil {
		slog.Error("conversation_log_status_failed", "error", err)
		httpx.InternalError(c, "Failed to load settings")
		return
	}
	httpx.Success(c, status)
}

type conversationSettingsInput struct {
	Enabled       *bool `json:"enabled" binding:"required"`
	RetentionDays int   `json:"retention_days" binding:"required"`
	MaxGB         int   `json:"max_gb" binding:"required"`
}

// UpdateSettings PUT /api/v1/admin/conversations/settings
func (h *ConversationHandler) UpdateSettings(c *gin.Context) {
	var in conversationSettingsInput
	if err := c.ShouldBindJSON(&in); err != nil {
		httpx.BadRequest(c, "Invalid request body")
		return
	}
	next := pikeway.ConversationSettings{Enabled: *in.Enabled, RetentionDays: in.RetentionDays, MaxGB: in.MaxGB}
	err := h.log.SaveSettings(c.Request.Context(), next)
	if errors.Is(err, pikeway.ErrConversationSettings) {
		httpx.BadRequest(c, err.Error())
		return
	}
	if err != nil {
		slog.Error("conversation_log_settings_save_failed", "error", err)
		httpx.InternalError(c, "Failed to save settings")
		return
	}
	httpx.Success(c, next)
}

// RegisterConversationRoutes mounts the administrators' conversation log.
func RegisterConversationRoutes(admin *gin.RouterGroup, h *ConversationHandler) {
	adminapi.Register(admin, ManagementOperations["conversations.settings.list"], h.GetSettings)
	adminapi.Register(admin, ManagementOperations["conversations.settings.update"], h.UpdateSettings)
	adminapi.Register(admin, ManagementOperations["conversations.list"], h.List)
	adminapi.Register(admin, ManagementOperations["conversations.get"], h.Get)
}
