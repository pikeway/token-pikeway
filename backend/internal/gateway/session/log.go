package session

import (
	"log/slog"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/upstream"
)

// log.go describes a resolved session for structured logs. Identifiers are
// client text and can link a person's requests, so logs carry a digest that
// still correlates the requests of one conversation.

// maxLoggedKindLength bounds a kind token written to logs.
const maxLoggedKindLength = 32

// LogFields returns attributes describing how info was resolved. Absent
// optional signals are omitted.
func LogFields(info SessionInfo) []slog.Attr {
	attrs := []slog.Attr{
		slog.String("client_type", info.ClientType),
		slog.String("caller_scope", info.CallerScope),
		slog.String("session_source", info.Source),
		slog.Bool("session_explicit", info.IsExplicit),
		slog.String("session_level", string(info.Level())),
	}
	for _, id := range []struct{ name, value string }{
		{"session", info.ClientSessionID},
		{"parent_session", info.ParentSessionID},
		{"root_session", info.RootSessionID},
		{"agent", info.AgentID},
		{"fork", info.ForkID},
		{"compaction", info.CompactionID},
		{"thread", info.Metadata[MetadataThreadID]},
		{"task", info.Metadata[MetadataTaskID]},
		{"action", info.Metadata[MetadataActionID]},
		{"parent_subagent", info.Metadata[MetadataParentSubagentID]},
		{"parent_agent", info.Metadata[MetadataParentAgentID]},
	} {
		if id.value != "" {
			attrs = append(attrs, slog.String(id.name+"_sha256", upstream.HashSensitiveValueForLog(id.value)))
		}
	}
	for _, key := range []string{MetadataInferredFrom, MetadataRequestKind, MetadataSubagentKind} {
		if kind := info.Metadata[key]; kind != "" {
			attrs = append(attrs, slog.String(key, loggedKind(kind)))
		}
	}
	return attrs
}

// loggedKind passes the short tokens clients use for kinds and hides other text
// a client put in the same field.
func loggedKind(kind string) string {
	valid := len(kind) <= maxLoggedKindLength && strings.IndexFunc(kind, func(r rune) bool {
		return (r < 'a' || r > 'z') && r != '_' && r != '-'
	}) < 0
	if !valid {
		return "other"
	}
	return kind
}
