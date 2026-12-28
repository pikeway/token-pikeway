package httpapi

import "github.com/TokenFlux/TokenRouter/internal/server/adminapi"

// management_operations.go describes Pikeway's administrative operations for MCP
// discovery and permission selection.

// ManagementOperations supplies permission identities and parameter descriptions.
var ManagementOperations = map[string]*adminapi.Operation{
	"pool_status.config.list": adminapi.Define(adminapi.Operation{
		ID: "pool_status.config.list", Module: "groups", Title: "List pool page visibility",
		Description: "Lists active groups with two flags: whether their users see the pool page, and whether they may switch accounts.",
		Method:      "GET", Path: "/api/v1/admin/pool-status/config", ReadOnly: true, Response: "json", BrowserPath: "/admin/groups",
		Input: adminapi.Arguments("/api/v1/admin/pool-status/config", nil, nil),
	}),
	"pool_status.groups.update": adminapi.Define(adminapi.Operation{
		ID: "pool_status.groups.update", Module: "groups", Title: "Show or hide a group's pool",
		Description: "Shows or hides one group's pool page. Hiding also revokes the users' account switch and turns the accounts they switched off back on.",
		Method:      "PUT", Path: "/api/v1/admin/pool-status/groups/:id", Response: "json", BrowserPath: "/admin/groups",
		Input: adminapi.Arguments("/api/v1/admin/pool-status/groups/:id", nil, (*poolStatusGroupInput)(nil)),
	}),
	"pool_status.groups.user_switch.update": adminapi.Define(adminapi.Operation{
		ID: "pool_status.groups.user_switch.update", Module: "groups", Title: "Let users switch accounts",
		Description: "Grants or revokes the users' account switch for an exclusive group with a visible pool. Revoking turns the accounts they switched off back on.",
		Method:      "PUT", Path: "/api/v1/admin/pool-status/groups/:id/user-switch", Response: "json", BrowserPath: "/admin/groups",
		Input: adminapi.Arguments("/api/v1/admin/pool-status/groups/:id/user-switch", nil, (*poolUserSwitchInput)(nil)),
	}),
	"pool_status.providers.restore.create": adminapi.Define(adminapi.Operation{
		ID: "pool_status.providers.restore.create", Module: "providers", Title: "Undo a customer's switch",
		Description: "Turns a provider that a customer switched off back on. The administrator's own scheduling switch is unchanged.",
		Method:      "POST", Path: "/api/v1/admin/pool-status/accounts/:id/restore", Response: "json", BrowserPath: "/admin/providers",
		Input: adminapi.Arguments("/api/v1/admin/pool-status/accounts/:id/restore", nil, nil),
	}),
}
