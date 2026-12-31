package session

import (
	"net/textproto"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/gateway/clientmeta"
	"github.com/TokenFlux/TokenRouter/internal/protocol/anthropic"
	protocolgrok "github.com/TokenFlux/TokenRouter/internal/protocol/grok"
	protocolopenai "github.com/TokenFlux/TokenRouter/internal/protocol/openai"
)

// extract.go resolves the session of a request from headers, body and facts the
// caller knows. One ordered list decides which identifier wins; hierarchy and
// client signals are read independently, so they survive when another field
// supplies the identifier.

const (
	// Keys of the meta argument of ExtractSessionInfo. The values come from the
	// gateway, never from the client.
	MetaAPIKeyID    = "api_key_id"   // authenticated API key, the tenant of CallerScope
	MetaRequestPath = "request_path" // recognizes the legacy /responses/compact endpoint

	// Headers that identify a session or its place in a session tree.
	headerSession             = "X-Session-Id"
	headerSessionAffinity     = "X-Session-Affinity"
	headerOpenCodeSession     = "X-Opencode-Session"
	headerSlotSession         = "X-Slot-Session-Id"
	headerRequestID           = "X-Request-Id"
	headerCodexSession        = "Session-Id"
	headerCodexSessionLegacy  = "Session_id"
	headerCodexThread         = "Thread-Id"
	headerCodexWindow         = "X-Codex-Window-Id" // "<thread>:<window number>"
	headerClaudeCodeSession   = "X-Claude-Code-Session-Id"
	headerClaudeSession       = "X-Claude-Session-Id"
	headerConversation        = "X-Conversation-Id"
	headerConversationLegacy  = "Conversation_id"
	headerGoogleSession       = "X-Goog-Session-Id"
	headerAntigravitySession  = "X-Http-Session-Id"
	headerRooTask             = "X-Roo-Task-Id"
	headerRooAction           = "X-Roo-Action-Id"
	headerClineTask           = "X-Cline-Task-Id"
	headerTask                = "X-Task-Id"
	headerHermesParent        = "X-Hermes-Parent-Subagent-Id"
	headerClaudeAgent         = "X-Claude-Code-Agent-Id"
	headerClaudeParentAgent   = "X-Claude-Code-Parent-Agent-Id"
	headerAgent               = "X-Agent-Id"
	headerParentAgent         = "X-Parent-Agent-Id"
	headerParentTask          = "X-Parent-Task-Id"
	sourcePreviousResponse    = "previous_response_id"
	bodyCodexTurnMetadataPath = "client_metadata." + clientmeta.CodexTurnMetadataHeader
)

var (
	// sessionRequestIDPrefixes mark an X-Request-Id that names a session. Other
	// values change with every request.
	sessionRequestIDPrefixes = []string{"session-", "session_", "session:", "sess-", "sess_"}

	parentSessionHeaders = []string{
		clientmeta.CodexParentThreadIDHeader,
		"X-Parent-Session-Id",
		"X-Parent-Session-Affinity",
		"X-Parent-Slot-Session-Id",
		"X-Parent-Conversation-Id",
		"X-Parent-Thread-Id",
		"X-Parent-Id",
	}

	taskPaths     = withContainers("task_id", "taskId", "taskID")
	actionPaths   = withContainers("action_id", "actionId", "actionID")
	subagentPaths = withContainers("parent_subagent_id", "parentSubagentId")
	forkPaths     = withContainers(
		"forked_from_thread_id", "forked_from_id",
		"forkSource.sessionId", "fork_source.session_id",
		"previousSessionId", "previous_session_id",
	)
	parentPaths = append(withContainers(
		"parent_session_id", "parentSessionId", "parentSessionID",
		"parent_thread_id", "parentThreadId", "parentThreadID",
		"parent_conversation_id", "parentConversationId", "parentConversationID",
		"parent_session", "parentSession",
		"parent_id", "parentId", "parentID",
	), "labels.parent_cascade_id")
	parentTaskPaths = withContainers("parent_task_id", "parentTaskId", "parentTaskID")
	rootPaths       = append(withContainers(
		"root_session_id", "rootSessionId", "rootSessionID",
		"root_thread_id", "rootThreadId",
	), "labels.root_cascade_id")

	// clientUserAgents and clientTitles map what clients call themselves. Roo,
	// Cline and Hermes send X-Title with the User-Agent of their HTTP library.
	clientUserAgents = []struct{ prefix, client string }{
		{"claude-cli/", ClientTypeClaudeCode},
		{"claude-code/", ClientTypeClaudeCode},
		{"geminicli/", ClientTypeGeminiCLI},
		{"gemini-cli/", ClientTypeGeminiCLI},
		{"opencode/", ClientTypeOpenCode},
		{"antigravity/", ClientTypeAntigravity},
		{"deepseek-harness/", ClientTypeDSH},
		{"dsh/", ClientTypeDSH},
		{"roocode/", ClientTypeRoo},
		{"roo-code/", ClientTypeRoo},
		{"cline/", ClientTypeCline},
		{"hermes-agent/", ClientTypeHermes},
		{"hermes/", ClientTypeHermes},
		{"cursor/", ClientTypeCursor},
	}
	clientTitles = map[string]string{
		"roo code":     ClientTypeRoo,
		"cline":        ClientTypeCline,
		"hermes agent": ClientTypeHermes,
		"cursor":       ClientTypeCursor,
	}
)

// identifier is a session identifier with its origin.
type identifier struct {
	value    string
	source   string // header name or body path
	explicit bool   // see SessionInfo.IsExplicit
}

// claudeIdentity is what Claude Code packs into metadata.user_id.
type claudeIdentity struct {
	sessionID, source                       string
	parentSessionID, agentID, parentAgentID string
}

// signals holds the parsed inputs shared by the extraction steps.
type signals struct {
	headers textproto.MIMEHeader
	body    requestBody
	claude  claudeIdentity
	// headerTurn and bodyTurn are Codex turn metadata. The WebSocket transport
	// carries it in each frame.
	headerTurn, bodyTurn gjson.Result
}

// ExtractSessionInfo resolves the session of a request. The first valid
// identifier wins, in this order:
//
//  1. X-Session-Id and the other generic session headers
//  2. X-Request-Id, when its value names a session
//  3. Codex: Session-Id, turn metadata, body session_id, thread
//  4. Claude: metadata.session_id, or the session in metadata.user_id
//  5. X-Claude-Code-Session-Id and conversation headers
//  6. previous_response_id
//  7. Gemini and Antigravity: X-Goog-Session-Id, X-Http-Session-Id, labels.cascade_id
//  8. Roo and Cline task
//  9. conversation_id and other conversation fields, then prompt_cache_key
//  10. digest of the system prompt and first user message
//  11. digest of the system prompt
//  12. none: ClientSessionID and Source stay empty
//
// An invalid value lets the next one win. previous_response_id names a turn, so
// a client that sends it above a task or conversation field gets that turn as
// its identifier; the task stays available in Metadata.
//
// headers accepts an http.Header with canonical keys. meta holds the Meta
// values, and headers, body and meta may be nil. No input is retained.
func ExtractSessionInfo(headers map[string][]string, body []byte, meta map[string]string) SessionInfo {
	in := signals{headers: textproto.MIMEHeader(headers), body: parseBody(body)}
	in.claude = in.claudeIdentity()
	in.headerTurn = parseObject(in.headers.Get(clientmeta.CodexTurnMetadataHeader))
	frameTurn, _ := in.body.text(bodyCodexTurnMetadataPath)
	in.bodyTurn = parseObject(frameTurn)

	session := in.identifier()
	info := SessionInfo{
		ClientSessionID: session.value,
		Source:          session.source,
		IsExplicit:      session.explicit,
		ClientType:      in.clientType(),
		CallerScope:     callerScope(meta[MetaAPIKeyID]),
	}
	if session.value == "" {
		var evidence string
		if info.ClientSessionID, evidence = in.body.inferredID(); info.ClientSessionID != "" {
			info.Source = SourceInferred
			info.setMetadata(MetadataInferredFrom, evidence)
		}
	}
	in.addMetadata(&info)
	in.addHierarchy(&info)
	in.addCompaction(&info, body, meta[MetaRequestPath])
	return info
}

// withContainers lists each field at the top level, then inside the objects
// clients use for extra fields.
func withContainers(fields ...string) []string {
	paths := append([]string(nil), fields...)
	for _, container := range []string{"metadata.", "extra_body."} {
		for _, field := range fields {
			paths = append(paths, container+field)
		}
	}
	return paths
}

// sessionID validates raw and detaches it from the request it was read from.
func sessionID(raw string) string {
	return strings.Clone(SanitizeClientSessionID(raw))
}

// callerScope builds the tenant prefix. A value that is not an API key ID gives
// no scope, so a caller's mistake cannot merge tenants.
func callerScope(apiKeyID string) string {
	id, err := strconv.ParseInt(apiKeyID, 10, 64)
	if err != nil || id <= 0 {
		return ""
	}
	return "key:" + strconv.FormatInt(id, 10)
}

// parseObject parses a JSON object embedded in a string. The result does not
// exist for anything else.
func parseObject(raw string) gjson.Result {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, "{") || !gjson.Valid(raw) {
		return gjson.Result{}
	}
	return gjson.Parse(raw)
}

// objectID returns the first valid string identifier among fields of object.
func objectID(object gjson.Result, fields ...string) string {
	for _, field := range fields {
		if value := object.Get(field); value.Type == gjson.String {
			if id := sessionID(value.Str); id != "" {
				return id
			}
		}
	}
	return ""
}

// identifier walks the declared levels documented on ExtractSessionInfo.
func (in signals) identifier() identifier {
	header := func(names ...string) func() identifier {
		return func() identifier {
			value, name := in.header(names...)
			return identifier{value: value, source: name, explicit: true}
		}
	}
	field := func(paths ...string) func() identifier {
		return func() identifier {
			value, path := in.body.id(paths...)
			return identifier{value: value, source: path, explicit: true}
		}
	}
	for _, level := range []func() identifier{
		header(headerSession, headerSessionAffinity, headerOpenCodeSession, headerSlotSession),
		in.sessionRequestID,
		header(headerCodexSession, headerCodexSessionLegacy),
		func() identifier { return in.turnID("session_id") },
		field(
			"session_id", "sessionId", "sessionID", "client_metadata.session_id",
			"child_session_id", "childSessionId",
			"extra_body.session_id", "extra_body.sessionId", "extra_body.sessionID",
		),
		in.threadID,
		field("metadata.session_id", "metadata.sessionId", "metadata.sessionID", "metadata.child_session_id"),
		func() identifier {
			return identifier{value: in.claude.sessionID, source: in.claude.source, explicit: true}
		},
		header(headerClaudeCodeSession, headerClaudeSession, headerConversation, headerConversationLegacy, protocolgrok.ConversationIDHeader),
		in.previousResponseID,
		header(headerGoogleSession, headerAntigravitySession),
		field("labels.cascade_id"),
		header(headerRooTask, headerClineTask, headerTask),
		field(taskPaths...),
		field(withContainers(
			"conversation_id", "conversationId", "conversation.id", "conversation",
			"chat_id", "chatId", "thread_id", "threadId",
		)...),
		func() identifier {
			value, path := in.body.id("prompt_cache_key", "promptCacheKey")
			return identifier{value: value, source: path}
		},
	} {
		if found := level(); found.value != "" {
			return found
		}
	}
	return identifier{}
}

// header returns the first valid identifier among names.
func (in signals) header(names ...string) (value, name string) {
	for _, name := range names {
		if value := sessionID(in.headers.Get(name)); value != "" {
			return value, name
		}
	}
	return "", ""
}

// turnID returns the first valid identifier among Codex turn metadata fields.
func (in signals) turnID(fields ...string) identifier {
	if id := objectID(in.headerTurn, fields...); id != "" {
		return identifier{value: id, source: clientmeta.CodexTurnMetadataHeader, explicit: true}
	}
	if id := objectID(in.bodyTurn, fields...); id != "" {
		return identifier{value: id, source: bodyCodexTurnMetadataPath, explicit: true}
	}
	return identifier{}
}

func (in signals) sessionRequestID() identifier {
	id, name := in.header(headerRequestID)
	for _, prefix := range sessionRequestIDPrefixes {
		if len(id) > len(prefix) && strings.EqualFold(id[:len(prefix)], prefix) {
			return identifier{value: id, source: name, explicit: true}
		}
	}
	return identifier{}
}

// previousResponseID reads the response the request continues. Message and item
// identifiers in this field are client mistakes that name no conversation.
func (in signals) previousResponseID() identifier {
	id, _ := in.body.id(sourcePreviousResponse)
	if protocolopenai.ClassifyOpenAIPreviousResponseIDKind(id) != protocolopenai.OpenAIPreviousResponseIDKindResponseID {
		return identifier{}
	}
	return identifier{value: id, source: sourcePreviousResponse}
}

// threadID returns the Codex thread. The agents of a session send the same
// session ID, and only the thread tells them apart.
func (in signals) threadID() identifier {
	if id, name := in.header(headerCodexThread); id != "" {
		return identifier{value: id, source: name, explicit: true}
	}
	if id := objectID(in.headerTurn, "thread_id"); id != "" {
		return identifier{value: id, source: clientmeta.CodexTurnMetadataHeader, explicit: true}
	}
	window, _, _ := strings.Cut(in.headers.Get(headerCodexWindow), ":")
	if id := sessionID(window); id != "" {
		return identifier{value: id, source: headerCodexWindow, explicit: true}
	}
	if id, path := in.body.id("client_metadata.thread_id"); id != "" {
		return identifier{value: id, source: path, explicit: true}
	}
	return in.turnID("thread_id")
}

func (in signals) claudeIdentity() claudeIdentity {
	raw, path := in.body.text("metadata.user_id")
	parsed := anthropic.ParseMetadataUserID(raw)
	if parsed == nil {
		return claudeIdentity{}
	}
	object := parseObject(raw)
	return claudeIdentity{
		sessionID:       sessionID(parsed.SessionID),
		source:          path,
		parentSessionID: objectID(object, "parent_session_id"),
		agentID:         objectID(object, "agent_id", "subagent_id"),
		parentAgentID:   objectID(object, "parent_agent_id"),
	}
}

// addMetadata records the signals that keep a meaning of their own whether or
// not they also became the session identifier.
func (in signals) addMetadata(info *SessionInfo) {
	info.setMetadata(MetadataThreadID, in.threadID().value)
	info.setMetadata(MetadataTaskID, in.first([]string{headerRooTask, headerClineTask, headerTask}, taskPaths))
	info.setMetadata(MetadataActionID, in.first([]string{headerRooAction}, actionPaths))
	info.setMetadata(MetadataParentSubagentID, in.first([]string{headerHermesParent}, subagentPaths))
	parentAgent := in.first([]string{headerClaudeParentAgent, headerParentAgent}, []string{"metadata.parent_agent_id", "metadata.parentAgentId"})
	if parentAgent == "" {
		parentAgent = in.claude.parentAgentID
	}
	info.setMetadata(MetadataParentAgentID, parentAgent)
	info.setMetadata(MetadataSubagentKind, in.subagentKind())
	info.setMetadata(MetadataRequestKind, strings.ToLower(in.turnID("request_kind").value))
}

// first prefers headers over body fields.
func (in signals) first(headers, paths []string) string {
	if id, _ := in.header(headers...); id != "" {
		return id
	}
	id, _ := in.body.id(paths...)
	return id
}

// subagentKind returns the kind of Codex subagent. Codex labels its compaction
// requests in the same place, with the kind "compact".
func (in signals) subagentKind() string {
	kind, _ := in.header(clientmeta.OpenAISubagentHeader)
	if kind == "" {
		kind = in.turnID("subagent_kind").value
	}
	if kind = strings.ToLower(kind); kind == "false" || kind == "0" {
		return ""
	}
	return kind
}

// addHierarchy fills in the agent, fork, parent and root. A conversation is
// never its own parent: clients repeat their identifier in those fields.
func (in signals) addHierarchy(info *SessionInfo) {
	thread := info.Metadata[MetadataThreadID]
	ownThread := thread != "" && thread != info.ClientSessionID
	info.AgentID = in.agentID()
	isSelf := func(id string) bool {
		return id == thread || id == info.ClientSessionID && !ownThread && info.AgentID == ""
	}

	parent := in.declaredParent(info)
	if isSelf(parent) {
		parent = ""
	}
	info.ForkID = in.turnID("forked_from_thread_id", "forked_from_id").value
	if info.ForkID == "" {
		info.ForkID, _ = in.body.id(forkPaths...)
	}
	if info.ForkID == "" && in.body.flag(withContainers("is_fork", "isFork")...) {
		info.ForkID = parent
	}
	if isSelf(info.ForkID) {
		info.ForkID = ""
	}

	// A thread of its own that did not branch off is an unnamed agent.
	if info.AgentID == "" && info.ForkID == "" && ownThread {
		info.AgentID = thread
	}
	sharesSession := info.IsExplicit && info.ForkID == "" && info.AgentID != ""
	switch {
	case info.ForkID != "":
		info.ParentSessionID = info.ForkID
	case parent != "":
		info.ParentSessionID = parent
	case sharesSession:
		info.ParentSessionID = info.ClientSessionID
	}
	info.RootSessionID, _ = in.body.id(rootPaths...)
	if info.RootSessionID == "" && sharesSession && (ownThread || info.ParentSessionID == info.ClientSessionID) {
		info.RootSessionID = info.ClientSessionID
	}
}

// declaredParent prefers a parent session over the task or subagent that spawned
// the request.
func (in signals) declaredParent(info *SessionInfo) string {
	if id, _ := in.header(parentSessionHeaders...); id != "" {
		return id
	}
	if id := in.turnID("parent_thread_id").value; id != "" {
		return id
	}
	if id, _ := in.body.id(parentPaths...); id != "" {
		return id
	}
	if in.claude.parentSessionID != "" {
		return in.claude.parentSessionID
	}
	if id := in.first([]string{headerParentTask}, parentTaskPaths); id != "" {
		return id
	}
	return info.Metadata[MetadataParentSubagentID]
}

// agentID returns the declared agent, or empty for the main agent.
func (in signals) agentID() string {
	header, _ := in.header(headerClaudeAgent, headerAgent)
	field, _ := in.body.id(withContainers("agent_id", "agentId", "subagent_id", "agent_name", "agentName")...)
	// Codex names agents by path, such as /root/reviewer.
	name := strings.TrimPrefix(strings.TrimPrefix(in.turnID("agent_name").value, "/root/"), "/")
	for _, agent := range []string{header, in.claude.agentID, in.turnID("agent_id").value, name, field} {
		if agent != "" && agent != "main" && agent != "root" {
			return agent
		}
	}
	return ""
}

// addCompaction marks a request that summarizes its conversation. Codex names it
// by turn; other clients only send a marker.
func (in signals) addCompaction(info *SessionInfo, body []byte, path string) {
	marked := info.Metadata[MetadataSubagentKind] == "compact" ||
		info.Metadata[MetadataRequestKind] == requestKindCompaction ||
		strings.HasSuffix(strings.TrimRight(path, "/"), "/responses/compact") ||
		in.body.flag(withContainers("is_compaction", "isCompaction")...) ||
		in.body.compacts(body)
	if !marked {
		return
	}
	info.setMetadata(MetadataRequestKind, requestKindCompaction)
	info.CompactionID = in.turnID("turn_id").value
}

// clientType prefers what the client calls itself, then a signal only one client
// sends. A bare Session-Id is not such a signal: many clients send it.
func (in signals) clientType() string {
	userAgent := strings.ToLower(strings.TrimSpace(in.headers.Get("User-Agent")))
	for _, known := range clientUserAgents {
		if strings.HasPrefix(userAgent, known.prefix) {
			return known.client
		}
	}
	if clientmeta.IsCodexOfficialClientRequestStrict(userAgent) ||
		clientmeta.IsCodexOfficialClientOriginator(in.headers.Get("Originator")) {
		return ClientTypeCodex
	}
	if client := clientTitles[strings.ToLower(strings.TrimSpace(in.headers.Get("X-Title")))]; client != "" {
		return client
	}

	sent := func(names ...string) bool {
		value, _ := in.header(names...)
		return value != ""
	}
	cascade, _ := in.body.id("labels.cascade_id")
	switch {
	case sent(headerClaudeCodeSession, headerClaudeAgent):
		return ClientTypeClaudeCode
	case in.headerTurn.Exists(), in.bodyTurn.Exists(), sent(headerCodexWindow, clientmeta.CodexParentThreadIDHeader):
		return ClientTypeCodex
	case sent(headerOpenCodeSession):
		return ClientTypeOpenCode
	case sent(headerAntigravitySession), cascade != "":
		return ClientTypeAntigravity
	case sent(headerRooTask, headerRooAction):
		return ClientTypeRoo
	case sent(headerClineTask):
		return ClientTypeCline
	case in.first([]string{headerHermesParent}, subagentPaths) != "":
		return ClientTypeHermes
	case in.claude.sessionID != "":
		return ClientTypeClaudeCode
	default:
		return ClientTypeGeneric
	}
}
