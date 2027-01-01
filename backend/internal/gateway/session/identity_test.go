package session

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestSessionInfoForPurpose checks which evidence each purpose accepts. Stored
// state and usage records need a declared session, routing also accepts the
// opening of a conversation, and hints need a tenant.
func TestSessionInfoForPurpose(t *testing.T) {
	const scope = "key:7"
	inferred := func(evidence string) SessionInfo {
		return SessionInfo{
			ClientSessionID: "digest", Source: SourceInferred, CallerScope: scope,
			Metadata: map[string]string{MetadataInferredFrom: evidence},
		}
	}
	// want lists the result for UsageLog, Routing, StateAccess and AffinityHint.
	for name, test := range map[string]struct {
		info SessionInfo
		want [4]string
	}{
		"none":     {SessionInfo{CallerScope: scope}, [4]string{}},
		"declared": {SessionInfo{ClientSessionID: "s", IsExplicit: true, CallerScope: scope}, [4]string{"s", "s", "s", "key:7|s"}},
		"no tenant": {
			SessionInfo{ClientSessionID: "s", IsExplicit: true}, [4]string{"s", "s", "s", ""},
		},
		"agent": {
			SessionInfo{ClientSessionID: "s", IsExplicit: true, AgentID: "a", CallerScope: scope},
			[4]string{"s", "s", "s\x00a", "key:7|s"},
		},
		"thread": {
			SessionInfo{ClientSessionID: "s", IsExplicit: true, AgentID: "a", Metadata: map[string]string{MetadataThreadID: "t"}},
			[4]string{"s", "s", "s\x00t", ""},
		},
		"response chain": {SessionInfo{ClientSessionID: "resp_1", Source: "previous_response_id", CallerScope: scope}, [4]string{"", "", "", "key:7|resp_1"}},
		"key of the ingress": {
			SessionInfo{ClientSessionID: "s", IsExplicit: true, RoutingKey: "stored", CallerScope: scope}, [4]string{"s", "stored", "s", "key:7|s"},
		},
		"key without a session": {SessionInfo{RoutingKey: "stored"}, [4]string{"", "stored", "", ""}},
		"inferred from content": {inferred(InferredFromContent), [4]string{"", "digest", "", "key:7|digest"}},
		"inferred from system":  {inferred(InferredFromSystemPrompt), [4]string{"", "", "", "key:7|digest"}},
	} {
		t.Run(name, func(t *testing.T) {
			for i, purpose := range []IdentityPurpose{UsageLog, Routing, StateAccess, AffinityHint} {
				id, ok := test.info.ForPurpose(purpose)
				require.Equal(t, test.want[i], id, "purpose %d", purpose)
				require.Equal(t, test.want[i] != "", ok, "purpose %d", purpose)
			}
		})
	}
	_, ok := SessionInfo{ClientSessionID: "s", IsExplicit: true, CallerScope: scope}.ForPurpose(IdentityPurpose(99))
	require.False(t, ok, "an unknown purpose gets nothing")
}

// TestSessionInfoDeclaredRouting lists what lets a declared session replace the
// ingress key: a client that keeps one identifier, a declaration and a tenant.
func TestSessionInfoDeclaredRouting(t *testing.T) {
	info := SessionInfo{ClientSessionID: "s", IsExplicit: true, CallerScope: "key:7", RoutingKey: "stored"}
	for _, client := range []string{ClientTypeRoo, ClientTypeCline, ClientTypeHermes, ClientTypeCursor, ClientTypeGeminiCLI, ClientTypeAntigravity} {
		info.ClientType = client
		id, ok := info.DeclaredRouting()
		require.True(t, ok, client)
		require.Equal(t, "key:7|s", id)
	}
	inferred, anonymous := info, info
	inferred.IsExplicit = false
	anonymous.CallerScope = ""
	unlisted := []SessionInfo{inferred, anonymous}
	for _, client := range []string{ClientTypeClaudeCode, ClientTypeCodex, ClientTypeOpenCode, ClientTypeDSH, ClientTypeGeneric, ""} {
		info.ClientType = client
		unlisted = append(unlisted, info)
	}
	for _, info := range unlisted {
		_, ok := info.DeclaredRouting()
		require.False(t, ok, "%+v", info)
	}
}

// TestSessionInfoAffinityHintSeparatesTenants gives two tenants the same opening
// prompt. Their hints differ although the inferred identifier is equal.
func TestSessionInfoAffinityHintSeparatesTenants(t *testing.T) {
	body := []byte(`{"messages":[{"role":"user","content":"hello"}]}`)
	first := ExtractSessionInfo(nil, body, map[string]string{MetaAPIKeyID: "1"})
	second := ExtractSessionInfo(nil, body, map[string]string{MetaAPIKeyID: "2"})
	require.Equal(t, first.ClientSessionID, second.ClientSessionID)
	firstHint, _ := first.ForPurpose(AffinityHint)
	secondHint, _ := second.ForPurpose(AffinityHint)
	require.NotEqual(t, firstHint, secondHint)
}
