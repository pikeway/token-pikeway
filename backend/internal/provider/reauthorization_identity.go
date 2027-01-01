package provider

import (
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

var (
	// ErrOAuthAccountMismatch rejects a reauthorization that signed in to another
	// upstream account. The provider's usage, quota and session bindings belong to
	// the stored account, so the other account needs a provider of its own.
	ErrOAuthAccountMismatch = apperror.Conflict("OAUTH_ACCOUNT_MISMATCH",
		"the login belongs to a different upstream account than this provider; sign in to the original account or create a new provider")

	// oauthIdentityKeys names the fields that identify the upstream account by
	// platform. Claude stores them in Extra, other platforms in Credentials. Gemini
	// logins do not report the account, so Gemini has no entry.
	oauthIdentityKeys = map[string][]string{
		capability.PlatformOpenAI:      {"chatgpt_account_id", "chatgpt_user_id"},
		capability.PlatformAnthropic:   {"account_uuid", "org_uuid"},
		capability.PlatformAntigravity: {"email"},
		capability.PlatformGrok:        {"sub"},
		capability.PlatformQoder:       {"uid"},
	}
)

// changesOAuthAccount reports whether the submitted login names another account
// than existing. An identity that either side lacks is no evidence of a change.
func changesOAuthAccount(existing *Record, credentials, extra map[string]any) bool {
	stored, submitted := existing.Credentials, credentials
	if existing.Platform == capability.PlatformAnthropic {
		stored, submitted = existing.Extra, extra
	}
	for _, key := range oauthIdentityKeys[existing.Platform] {
		before, _ := stored[key].(string)
		after, _ := submitted[key].(string)
		before, after = strings.TrimSpace(before), strings.TrimSpace(after)
		if before != "" && after != "" && !strings.EqualFold(before, after) {
			return true
		}
	}
	return false
}
