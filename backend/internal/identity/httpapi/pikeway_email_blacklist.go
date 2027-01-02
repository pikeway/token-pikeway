package httpapi

import (
	"context"

	"github.com/gin-gonic/gin"

	"github.com/TokenFlux/TokenRouter/internal/identity"
	"github.com/TokenFlux/TokenRouter/internal/server/adminapi"
	response "github.com/TokenFlux/TokenRouter/internal/server/httpx"
)

// pikeway_email_blacklist.go exposes private list persistence, matching previews and a
// separately confirmed batch-disable action through administrator HTTP and MCP.

var emailBlacklistOperations = defineEmailBlacklistOperations()

type emailBlacklistAdministration interface {
	GetRegistrationEmailBlacklist(context.Context) ([]string, error)
	SetRegistrationEmailBlacklist(context.Context, []string) ([]string, []string, error)
	FindActiveUsersByBlacklistedEmails(context.Context, []string) ([]identity.User, error)
	BatchDisableUsers(context.Context, []int64) (int, error)
}

type EmailBlacklistRequest struct {
	Emails []string `json:"emails" binding:"required,max=20000"` // Complete mailbox addresses; an empty array clears the list.
}

type EmailBlacklistResponse struct {
	Emails []string `json:"emails"` // Saved private mailbox list.
	Max    int      `json:"max"`    // Maximum number of entries.
}

type UpdateEmailBlacklistResponse struct {
	EmailBlacklistResponse
	Added []string `json:"added"` // Newly saved entries eligible for a separate matching preview.
}

type BlacklistedEmailUser struct {
	ID       int64  `json:"id"`       // Matching ordinary user identifier.
	Email    string `json:"email"`    // Stored mailbox spelling.
	Username string `json:"username"` // Account display name.
}

type BlacklistedEmailUsersResponse struct {
	Items []BlacklistedEmailUser `json:"items"` // Active ordinary accounts matching the supplied mailboxes.
}

type BatchDisableUsersRequest struct {
	UserIDs []int64 `json:"user_ids" binding:"required,max=20000"` // Explicitly selected account IDs.
	Confirm bool    `json:"confirm" binding:"required"`            // Must be true to authorize account disabling.
}

type BatchDisableUsersResponse struct {
	Affected int `json:"affected"` // Accounts actually disabled after current-state rechecks.
}

// GetRegistrationEmailBlacklist returns the private administrator list.
func (h *AdminUserHandler[K]) GetRegistrationEmailBlacklist(c *gin.Context) {
	service, ok := h.adminService.(emailBlacklistAdministration)
	if !ok {
		response.ErrorFrom(c, identity.ErrServiceUnavailable)
		return
	}
	emails, err := service.GetRegistrationEmailBlacklist(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, EmailBlacklistResponse{Emails: emails, Max: identity.MaxRegistrationEmailBlacklistSize})
}

// UpdateRegistrationEmailBlacklist saves policy without mutating existing users.
func (h *AdminUserHandler[K]) UpdateRegistrationEmailBlacklist(c *gin.Context) {
	var req EmailBlacklistRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "emails must be an array of complete addresses")
		return
	}
	service, ok := h.adminService.(emailBlacklistAdministration)
	if !ok {
		response.ErrorFrom(c, identity.ErrServiceUnavailable)
		return
	}
	emails, added, err := service.SetRegistrationEmailBlacklist(c.Request.Context(), req.Emails)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, UpdateEmailBlacklistResponse{EmailBlacklistResponse: EmailBlacklistResponse{Emails: emails, Max: identity.MaxRegistrationEmailBlacklistSize}, Added: added})
}

// FindBlacklistedEmailUsers previews matching accounts without disabling them.
func (h *AdminUserHandler[K]) FindBlacklistedEmailUsers(c *gin.Context) {
	var req EmailBlacklistRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "emails must be an array of complete addresses")
		return
	}
	service, ok := h.adminService.(emailBlacklistAdministration)
	if !ok {
		response.ErrorFrom(c, identity.ErrServiceUnavailable)
		return
	}
	users, err := service.FindActiveUsersByBlacklistedEmails(c.Request.Context(), req.Emails)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	items := make([]BlacklistedEmailUser, 0, len(users))
	for _, user := range users {
		items = append(items, BlacklistedEmailUser{ID: user.ID, Email: user.Email, Username: user.Username})
	}
	response.Success(c, BlacklistedEmailUsersResponse{Items: items})
}

// BatchDisableUsers requires explicit confirmation independently of list saving.
func (h *AdminUserHandler[K]) BatchDisableUsers(c *gin.Context) {
	var req BatchDisableUsersRequest
	if err := c.ShouldBindJSON(&req); err != nil || !req.Confirm {
		response.BadRequest(c, "explicit confirmation and user_ids are required")
		return
	}
	service, ok := h.adminService.(emailBlacklistAdministration)
	if !ok {
		response.ErrorFrom(c, identity.ErrServiceUnavailable)
		return
	}
	affected, err := service.BatchDisableUsers(c.Request.Context(), req.UserIDs)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, BatchDisableUsersResponse{Affected: affected})
}

// defineEmailBlacklistOperations declares schemas once across independent routers.
func defineEmailBlacklistOperations() map[string]*adminapi.Operation {
	operations := make(map[string]*adminapi.Operation)
	for _, route := range []struct {
		id, title, method, path string
		readOnly                bool
		input, output           any
	}{
		{"settings.registration_email_blacklist.get", "Get Registration Email Blacklist", "GET", "/api/v1/admin/settings/registration-email-blacklist", true, nil, (*EmailBlacklistResponse)(nil)},
		{"settings.registration_email_blacklist.update", "Update Registration Email Blacklist", "PUT", "/api/v1/admin/settings/registration-email-blacklist", false, (*EmailBlacklistRequest)(nil), (*UpdateEmailBlacklistResponse)(nil)},
		{"users.email_blacklist_matches.create", "Find Blacklisted Email Users", "POST", "/api/v1/admin/users/blacklist-matches", true, (*EmailBlacklistRequest)(nil), (*BlacklistedEmailUsersResponse)(nil)},
		{"users.batch_disable.create", "Disable Selected Ordinary Users", "POST", "/api/v1/admin/users/batch-disable", false, (*BatchDisableUsersRequest)(nil), (*BatchDisableUsersResponse)(nil)},
	} {
		operations[route.id] = adminapi.Define(adminapi.Operation{
			ID: route.id, Access: adminapi.SuperOnly, Module: "users", Title: route.title,
			Description: "Manage exact registration mailbox policy and separately confirmed ordinary-user disabling. Saving a list never disables accounts. Administrators and deleted accounts are excluded from disabling.",
			Method:      route.method, Path: route.path, ReadOnly: route.readOnly, Sensitive: !route.readOnly,
			Response: "json", BrowserPath: "/admin/settings", Input: adminapi.Arguments(route.path, []string{}, route.input), Output: adminapi.JSONResponse(route.output),
		})
	}
	return operations
}

// registerEmailBlacklistRoutes binds actual routes to their stable MCP metadata.
func registerEmailBlacklistRoutes[K any](admin *gin.RouterGroup, endpoint *AdminUserHandler[K]) {
	adminapi.Register(admin, emailBlacklistOperations["settings.registration_email_blacklist.get"], endpoint.GetRegistrationEmailBlacklist)
	adminapi.Register(admin, emailBlacklistOperations["settings.registration_email_blacklist.update"], endpoint.UpdateRegistrationEmailBlacklist)
	adminapi.Register(admin, emailBlacklistOperations["users.email_blacklist_matches.create"], endpoint.FindBlacklistedEmailUsers)
	adminapi.Register(admin, emailBlacklistOperations["users.batch_disable.create"], endpoint.BatchDisableUsers)
}
