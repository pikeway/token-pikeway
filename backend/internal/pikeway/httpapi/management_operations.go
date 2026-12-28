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
	"conversations.list": adminapi.Define(adminapi.Operation{
		ID: "conversations.list", Module: "audit-logs", Title: "Search recorded conversations",
		Description: "Lists recorded gateway requests with a preview of what the user typed, newest first. Contains customers' content.",
		Method:      "GET", Path: "/api/v1/admin/conversations", ReadOnly: true, Sensitive: true, Response: "json", BrowserPath: "/admin/conversations",
		Input: adminapi.Arguments("/api/v1/admin/conversations", []string{"user_id", "provider_id", "conversation", "q", "from", "to", "before_id", "latest", "limit"}, nil),
	}),
	"conversations.get": adminapi.Define(adminapi.Operation{
		ID: "conversations.get", Module: "audit-logs", Title: "Read one recorded request",
		Description: "Returns one recorded request with its messages, headers and reply. Contains customers' content.",
		Method:      "GET", Path: "/api/v1/admin/conversations/:id", ReadOnly: true, Sensitive: true, Response: "json", BrowserPath: "/admin/conversations",
		Input: adminapi.Arguments("/api/v1/admin/conversations/:id", nil, nil),
	}),
	"conversations.settings.list": adminapi.Define(adminapi.Operation{
		ID: "conversations.settings.list", Module: "audit-logs", Title: "Read conversation recording settings",
		Description: "Returns whether conversations are recorded, how long they are kept, the size limit and the current size.",
		Method:      "GET", Path: "/api/v1/admin/conversations/settings", ReadOnly: true, Response: "json", BrowserPath: "/admin/conversations",
		Input: adminapi.Arguments("/api/v1/admin/conversations/settings", nil, nil),
	}),
	"conversations.settings.update": adminapi.Define(adminapi.Operation{
		ID: "conversations.settings.update", Module: "audit-logs", Title: "Change conversation recording",
		Description: "Turns recording on or off and sets the retention in days and the size limit in GB. Entries beyond either limit are deleted at once.",
		Method:      "PUT", Path: "/api/v1/admin/conversations/settings", Sensitive: true, Response: "json", BrowserPath: "/admin/conversations",
		Input: adminapi.Arguments("/api/v1/admin/conversations/settings", nil, (*conversationSettingsInput)(nil)),
	}),
	"providers.claude.reset_credits.list": adminapi.Define(adminapi.Operation{
		ID: "providers.claude.reset_credits.list", Module: "providers", Title: "Read Claude limit resets",
		Description: "Asks Anthropic how many limit resets a Claude OAuth provider holds and whether one can be used now. Consumes nothing.",
		Method:      "GET", Path: "/api/v1/admin/providers/:id/claude/reset-credits", ReadOnly: true, Response: "json", BrowserPath: "/admin/providers",
		Input: adminapi.Arguments("/api/v1/admin/providers/:id/claude/reset-credits", nil, nil),
	}),
	"providers.claude.reset_credits.redeem.create": adminapi.Define(adminapi.Operation{
		ID: "providers.claude.reset_credits.redeem.create", Module: "providers", Title: "Use a Claude limit reset",
		Description: "Irreversibly consumes the next limit reset of a Claude OAuth provider. Repeating the same operation_key returns the first outcome and consumes nothing more.",
		Method:      "POST", Path: "/api/v1/admin/providers/:id/claude/reset-credits/redeem", Sensitive: true, Response: "json", BrowserPath: "/admin/providers",
		Input: adminapi.Arguments("/api/v1/admin/providers/:id/claude/reset-credits/redeem", nil, (*claudeResetRedeemInput)(nil)),
	}),
	"antigravity_gate.list": adminapi.Define(adminapi.Operation{
		ID: "antigravity_gate.list", Module: "groups", Title: "List Antigravity-only groups",
		Description: "Returns the mode of every group reserved for the official Antigravity client: log or block. Groups that are absent accept any client.",
		Method:      "GET", Path: "/api/v1/admin/antigravity-gate", ReadOnly: true, Response: "json", BrowserPath: "/admin/groups",
		Input: adminapi.Arguments("/api/v1/admin/antigravity-gate", nil, nil),
	}),
	"antigravity_gate.groups.update": adminapi.Define(adminapi.Operation{
		ID: "antigravity_gate.groups.update", Module: "groups", Title: "Reserve a group for Antigravity",
		Description: "Sets one group's mode: off accepts any client, log only writes other clients to the server log, block refuses them with 403.",
		Method:      "PUT", Path: "/api/v1/admin/antigravity-gate/groups/:id", Response: "json", BrowserPath: "/admin/groups",
		Input: adminapi.Arguments("/api/v1/admin/antigravity-gate/groups/:id", nil, (*antigravityGateInput)(nil)),
	}),
}
