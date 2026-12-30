package session

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestSessionInfoLevel classifies overlapping signals by the most specific one.
func TestSessionInfoLevel(t *testing.T) {
	kind := func(key, value string) map[string]string { return map[string]string{key: value} }
	for name, test := range map[string]struct {
		info SessionInfo
		want Level
	}{
		"empty":                {SessionInfo{}, TopLevel},
		"session":              {SessionInfo{ClientSessionID: "s", RootSessionID: "s"}, TopLevel},
		"ordinary request":     {SessionInfo{Metadata: kind(MetadataRequestKind, "turn")}, TopLevel},
		"agent":                {SessionInfo{AgentID: "a"}, Agent},
		"parent":               {SessionInfo{ParentSessionID: "p"}, Agent},
		"subagent kind":        {SessionInfo{Metadata: kind(MetadataSubagentKind, "review")}, Agent},
		"fork by an agent":     {SessionInfo{ForkID: "f", ParentSessionID: "f", AgentID: "a"}, Fork},
		"compaction of a fork": {SessionInfo{CompactionID: "c", ForkID: "f"}, Compaction},
		"marked compaction":    {SessionInfo{AgentID: "a", Metadata: kind(MetadataRequestKind, "compaction")}, Compaction},
	} {
		require.Equal(t, test.want, test.info.Level(), name)
	}
}
