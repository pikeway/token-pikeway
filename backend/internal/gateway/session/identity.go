package session

// identity.go decides which session identifier may serve which purpose.
// A wrong match costs little when it only picks a provider, but it mixes two
// conversations when it selects stored state. Callers therefore name what they
// need, and a request without a suitable identifier gets none.

// Purposes a session identifier can serve.
const (
	// UsageLog is persisting the session of a usage record.
	UsageLog IdentityPurpose = iota
	// Routing is choosing a provider. The agents of a session share the result.
	Routing
	// StateAccess is reading or writing stored conversation state, such as turn
	// state or connection affinity.
	StateAccess
	// AffinityHint is a best-effort preference, such as prompt-cache locality.
	AffinityHint
)

// declaredRoutingClients keep one session identifier for a whole conversation
// but send it in fields the ingress keys never covered. Their providers follow
// that identifier, which outlives a compaction that rewrites the first message.
// Other clients keep the ingress key, under which their bindings are stored.
var declaredRoutingClients = map[string]bool{
	ClientTypeRoo:         true,
	ClientTypeCline:       true,
	ClientTypeHermes:      true,
	ClientTypeCursor:      true,
	ClientTypeGeminiCLI:   true,
	ClientTypeAntigravity: true,
}

// IdentityPurpose states what a session identifier is going to be used for.
type IdentityPurpose int

// ForPurpose returns the identifier to use for purpose, and false when the
// request carries none that is safe for it.
//
//   - UsageLog and StateAccess require an identifier the client declared.
//     StateAccess also separates threads and agents that share a session, so a
//     store never mixes a parent with its agents. Stores still add the API key
//     and provider to their own keys.
//   - Routing returns the RoutingKey of the ingress if there is one. Otherwise it
//     accepts an identifier inferred from the opening of a conversation, but not
//     from a system prompt alone, which would send every user of one application
//     to the same provider, nor a previous response, which changes every turn.
//   - AffinityHint accepts any identifier and prefixes the tenant. Without a
//     CallerScope there is no safe result.
func (s SessionInfo) ForPurpose(purpose IdentityPurpose) (id string, ok bool) {
	if purpose == Routing && s.RoutingKey != "" {
		return s.RoutingKey, true
	}
	if s.ClientSessionID == "" {
		return "", false
	}
	switch purpose {
	case UsageLog:
		if s.IsExplicit {
			return s.ClientSessionID, true
		}
	case StateAccess:
		if s.IsExplicit {
			return s.conversationID(), true
		}
	case Routing:
		if s.Metadata[MetadataInferredFrom] != InferredFromSystemPrompt && s.Source != sourcePreviousResponse {
			return s.ClientSessionID, true
		}
	case AffinityHint:
		if s.CallerScope != "" {
			return s.CallerScope + "|" + s.ClientSessionID, true
		}
	}
	return "", false
}

// DeclaredRouting returns the identifier that chooses the provider in place of
// the ingress key, and false when the ingress key decides. The identifier
// carries the API key, so equal identifiers of two callers never share a
// provider binding.
func (s SessionInfo) DeclaredRouting() (id string, ok bool) {
	if !s.IsExplicit || !declaredRoutingClients[s.ClientType] {
		return "", false
	}
	return s.ForPurpose(AffinityHint)
}
