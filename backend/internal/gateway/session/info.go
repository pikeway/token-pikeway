package session

// info.go defines SessionInfo, one description of the conversation a request
// belongs to. Clients state it in many headers and body fields; extract.go reads
// them, identity.go decides which identifier may serve which purpose, and
// log.go describes the outcome without printing identifiers.
//
// Every identifier here is asserted by the client. Only CallerScope comes from
// the authenticated request.

const (
	// Client types reported in SessionInfo.ClientType. They describe the request
	// format a client claims and never authorize anything.
	ClientTypeClaudeCode  = "claude-code"
	ClientTypeCodex       = "codex"
	ClientTypeGeminiCLI   = "gemini-cli"
	ClientTypeOpenCode    = "opencode"
	ClientTypeAntigravity = "antigravity"
	ClientTypeDSH         = "dsh"
	ClientTypeRoo         = "roo"
	ClientTypeCline       = "cline"
	ClientTypeHermes      = "hermes"
	ClientTypeCursor      = "cursor"
	ClientTypeGeneric     = "generic"

	// SourceInferred is SessionInfo.Source when no client field named a session
	// and the identifier was derived from request content.
	SourceInferred = "inferred"

	// Keys of SessionInfo.Metadata.
	MetadataThreadID         = "thread_id"          // Codex thread; agents of one session differ only here
	MetadataTaskID           = "task_id"            // Roo or Cline task
	MetadataActionID         = "action_id"          // Roo action within the task
	MetadataParentSubagentID = "parent_subagent_id" // Hermes agent that spawned this one
	MetadataParentAgentID    = "parent_agent_id"    // agent that spawned this one, within the session
	MetadataSubagentKind     = "subagent_kind"      // Codex subagent kind, such as collab_spawn
	MetadataRequestKind      = "request_kind"       // Codex request kind; compaction for every client
	MetadataInferredFrom     = "inferred_from"      // evidence behind SourceInferred

	// Values of Metadata[MetadataInferredFrom].
	InferredFromContent      = "content"       // system prompt and first user message
	InferredFromSystemPrompt = "system_prompt" // shared by every conversation of an application

	requestKindCompaction = "compaction"

	// Levels a request can have in its session tree.
	TopLevel   Level = "top_level"  // conversation of the user
	Agent      Level = "agent"      // conversation spawned by another one
	Fork       Level = "fork"       // branch that starts from another conversation's history
	Compaction Level = "compaction" // request that summarizes a conversation's history
)

// Level is the place of a request in its session tree.
type Level string

// SessionInfo describes the conversation a request belongs to. ForPurpose
// returns the identifier to use; reading ClientSessionID directly skips the
// distinction between declared and inferred identifiers.
type SessionInfo struct {
	// ClientSessionID is the identifier the client sent, or a labelled digest when
	// Source is SourceInferred. Agents can share the identifier of their session.
	ClientSessionID string
	// Source names the header or body field ClientSessionID came from. It is never
	// client-controlled text and is empty when the request identifies nothing.
	Source string
	// ParentSessionID is the conversation that spawned this one or that it was
	// forked from. It equals ClientSessionID for an agent sharing that identifier.
	ParentSessionID string
	// RootSessionID is the top of the session tree. It is empty when the client
	// neither declares it nor implies it by sharing a session identifier.
	RootSessionID string
	// AgentID is the agent running the request, empty for the main agent.
	AgentID string
	// ForkID is the conversation this one was forked from.
	ForkID string
	// CompactionID identifies a compaction when the client names it. Level also
	// recognizes compactions that carry only a marker.
	CompactionID string
	ClientType   string // one of the ClientType constants
	// CallerScope separates tenants. It is empty until the caller of
	// ExtractSessionInfo supplies the authenticated API key.
	CallerScope string
	Metadata    map[string]string // additional signals by Metadata key; may be nil
	// RoutingKey is the affinity key of the ingress, derived with the formula its
	// stored provider bindings use. ForPurpose prefers it for Routing, so a new
	// identifier source never moves a running conversation.
	RoutingKey string
	// IsExplicit reports that the client declared ClientSessionID as the identity
	// of a conversation. It is false for digests, for previous_response_id, which
	// names one turn, and for prompt_cache_key, which conversations can share.
	IsExplicit bool
}

// Level classifies the request. A compaction of an agent or a fork is a
// Compaction, and a fork that also names an agent is a Fork.
func (s SessionInfo) Level() Level {
	switch {
	case s.CompactionID != "" || s.Metadata[MetadataRequestKind] == requestKindCompaction:
		return Compaction
	case s.ForkID != "":
		return Fork
	case s.AgentID != "" || s.ParentSessionID != "" || s.Metadata[MetadataSubagentKind] != "":
		return Agent
	default:
		return TopLevel
	}
}

// conversationID separates the threads and agents that share one session
// identifier. Identifiers contain no control characters, so NUL cannot occur
// inside either component.
func (s SessionInfo) conversationID() string {
	branch := s.Metadata[MetadataThreadID]
	if branch == "" {
		branch = s.AgentID
	}
	if branch == "" || branch == s.ClientSessionID {
		return s.ClientSessionID
	}
	return s.ClientSessionID + "\x00" + branch
}

// setMetadata records a nonempty signal.
func (s *SessionInfo) setMetadata(key, value string) {
	if value == "" {
		return
	}
	if s.Metadata == nil {
		s.Metadata = make(map[string]string)
	}
	s.Metadata[key] = value
}
