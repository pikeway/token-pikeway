package session

import (
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"
)

// logFieldMap indexes the attributes of info by name.
func logFieldMap(info SessionInfo) map[string]any {
	fields := make(map[string]any)
	for _, attr := range LogFields(info) {
		fields[attr.Key] = attr.Value.Any()
	}
	return fields
}

// TestLogFieldsDescribeSession reports how a session was resolved and digests
// every identifier, so no client text reaches the log.
func TestLogFieldsDescribeSession(t *testing.T) {
	info := SessionInfo{
		ClientSessionID: "secret-session", Source: "Session-Id", ParentSessionID: "secret-parent",
		RootSessionID: "secret-session", AgentID: "secret-agent", ClientType: ClientTypeCodex,
		CallerScope: "key:7", IsExplicit: true,
		Metadata: map[string]string{
			MetadataThreadID: "secret-thread", MetadataTaskID: "secret-task", MetadataActionID: "secret-action",
			MetadataParentSubagentID: "secret-subagent", MetadataParentAgentID: "secret-planner",
			MetadataSubagentKind: "collab_spawn", MetadataRequestKind: "Secret kind",
		},
	}
	fields := logFieldMap(info)
	for key, want := range map[string]any{
		"client_type": ClientTypeCodex, "caller_scope": "key:7", "session_source": "Session-Id",
		"session_explicit": true, "session_level": string(Agent),
		MetadataSubagentKind: "collab_spawn", MetadataRequestKind: "other",
	} {
		require.Equal(t, want, fields[key], key)
	}
	for _, name := range []string{"session", "parent_session", "root_session", "agent", "thread", "task", "action", "parent_subagent", "parent_agent"} {
		require.NotEmpty(t, fields[name+"_sha256"], name)
	}
	require.Equal(t, fields["session_sha256"], fields["root_session_sha256"], "equal identifiers stay correlated")
	require.NotContains(t, slog.GroupValue(LogFields(info)...).String(), "ecret")
}

// TestLogFieldsOmitAbsentSignals keeps the resolution outcome for a request
// without a session and leaves out everything it did not send.
func TestLogFieldsOmitAbsentSignals(t *testing.T) {
	require.Equal(t, map[string]any{
		"client_type": ClientTypeGeneric, "caller_scope": "", "session_source": "",
		"session_explicit": false, "session_level": string(TopLevel),
	}, logFieldMap(ExtractSessionInfo(nil, nil, nil)))
}
