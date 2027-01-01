package provider

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// TestReauthorizeKeepsUpstreamAccount rejects a login of another account before
// anything is saved and accepts the same or an unknown account.
func TestReauthorizeKeepsUpstreamAccount(t *testing.T) {
	type values = map[string]any
	for _, test := range []struct {
		name, platform           string
		storedCreds, storedExtra values
		creds, extra             values
		rejected                 bool
	}{
		{name: "OpenAI other workspace", platform: capability.PlatformOpenAI, storedCreds: values{"chatgpt_account_id": "a", "chatgpt_user_id": "u"}, creds: values{"chatgpt_account_id": "b", "chatgpt_user_id": "u"}, rejected: true},
		{name: "OpenAI other member", platform: capability.PlatformOpenAI, storedCreds: values{"chatgpt_account_id": "a", "chatgpt_user_id": "u"}, creds: values{"chatgpt_account_id": "a", "chatgpt_user_id": "v"}, rejected: true},
		{name: "OpenAI same account", platform: capability.PlatformOpenAI, storedCreds: values{"chatgpt_account_id": "a"}, creds: values{"chatgpt_account_id": "a", "chatgpt_user_id": "u"}},
		{name: "OpenAI account unknown", platform: capability.PlatformOpenAI, creds: values{"chatgpt_account_id": "a"}},
		{name: "Claude other account", platform: capability.PlatformAnthropic, storedExtra: values{"account_uuid": "a"}, extra: values{"account_uuid": "b"}, rejected: true},
		{name: "Claude other organization", platform: capability.PlatformAnthropic, storedExtra: values{"account_uuid": "a", "org_uuid": "o"}, extra: values{"account_uuid": "a", "org_uuid": "p"}, rejected: true},
		{name: "Claude login without identity", platform: capability.PlatformAnthropic, storedExtra: values{"account_uuid": "a"}},
		{name: "Antigravity other email", platform: capability.PlatformAntigravity, storedCreds: values{"email": "a@example.com"}, creds: values{"email": "b@example.com"}, rejected: true},
		{name: "Antigravity email case", platform: capability.PlatformAntigravity, storedCreds: values{"email": "A@example.com"}, creds: values{"email": "a@example.com"}},
		{name: "Grok other subject", platform: capability.PlatformGrok, storedCreds: values{"sub": "a"}, creds: values{"sub": "b"}, rejected: true},
		{name: "Qoder other user", platform: capability.PlatformQoder, storedCreds: values{"uid": "a"}, creds: values{"uid": "b"}, rejected: true},
		{name: "Gemini project change", platform: capability.PlatformGemini, storedCreds: values{"project_id": "a"}, creds: values{"project_id": "b"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := &reauthorizeStoreStub{}
			service := NewManagedRefreshService(ManagedRefreshOptions{Store: store, Warn: func(string, ...any) {}, Error: func(string, ...any) {}})
			credentials := values{"access_token": "new"}
			for key, value := range test.creds {
				credentials[key] = value
			}
			_, err := service.Reauthorize(context.Background(), &Record{
				ID: 8, Platform: test.platform, Type: capability.ProviderTypeOAuth, Credentials: test.storedCreds, Extra: test.storedExtra,
			}, ManagedReauthorizationInput{Credentials: credentials, Extra: test.extra})
			if test.rejected {
				require.ErrorIs(t, err, ErrOAuthAccountMismatch)
				require.Empty(t, store.extraPatches)
				require.Nil(t, store.updatedInput)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, store.updatedInput)
		})
	}
}
