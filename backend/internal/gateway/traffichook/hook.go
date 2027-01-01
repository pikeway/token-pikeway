package traffichook

import (
	"context"
	"fmt"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
)

// hook.go defines the port between the gateway and an extension host. A
// Registry answers whether a group is served at all, so an unused gateway pays
// one lookup. A Chain belongs to one client request and keeps the same
// extensions from its request hook to the end of its stream.
//
// The host applies the administrator's failure policy itself. A returned error
// therefore always ends the request: either an extension refused it, which is a
// Rejection, or an extension failed that the administrator requires.

const (
	// Operations name what the client asked for.
	OperationGenerate    = "generate"     // model generation
	OperationCountTokens = "count_tokens" // token counting without generation

	// MaxBody is the largest content an extension can receive. Larger content
	// still goes through the chain, which treats it as a failure of each extension.
	MaxBody = 12 << 20
)

// Call identifies one client request for the extension host.
type Call struct {
	Protocol  protocol.ProtocolID // client wire protocol
	Operation string              // generate or count_tokens
	Model     string              // model named by the client
	Stream    bool                // client-requested streaming
	GroupID   int64               // serving group identifier
	UserID    int64               // caller, which the host replaces by an opaque handle
}

// Check accepts or repairs content changed by one extension. A nil replacement
// asks whether the original may be dropped. An error counts as a failure of
// that extension.
type Check func(original, replacement []byte) ([]byte, error)

// Registry finds the extensions of a group.
type Registry interface {
	// Active reports whether any group has an extension.
	Active() bool
	// Open returns the extensions of the call's group, or nil when it has none.
	Open(Call) Chain
}

// Chain runs the extensions of one client request in a fixed order. Each
// extension sees the output of the previous one. Calls must not overlap.
type Chain interface {
	// HandlesRequests, HandlesResponses, and HandlesEvents report whether any
	// extension of this chain takes part in the named step.
	HandlesRequests() bool
	HandlesResponses() bool
	HandlesEvents() bool
	// Request returns the body to process instead of the client's body.
	Request(ctx context.Context, body []byte, check Check) ([]byte, error)
	// Response returns the complete reply to deliver.
	Response(ctx context.Context, body []byte, check Check) ([]byte, error)
	// Event returns the stream event to deliver; nil drops it.
	Event(ctx context.Context, name string, body []byte, check Check) ([]byte, error)
	// Close releases extension state kept for the stream. It is safe to repeat.
	Close()
}

// Rejection is an extension's refusal of a client request.
type Rejection struct {
	Status  int    // HTTP client error status
	Message string // client-visible explanation
}

// Error formats the refusal for diagnostics.
func (r *Rejection) Error() string {
	return fmt.Sprintf("refused by a gateway extension (%d): %s", r.Status, r.Message)
}
