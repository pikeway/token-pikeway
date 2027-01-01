package session

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/anthropic"
	"github.com/TokenFlux/TokenRouter/internal/protocol/openai"
	"github.com/TokenFlux/TokenRouter/internal/protocol/wirejson"
)

// history_reference.go decides which stored upstream history a request may name.
// Users share upstream accounts, and an upstream resolves an identifier for
// every caller of the account. Each identifier that would load stored content is
// therefore checked here before the request leaves the gateway, against the
// ownership records written when that content was delivered.
//
// Every entry point uses the same check: Responses over HTTP and WebSocket,
// compaction, Chat Completions, Messages and both token counters. A reference
// that cannot be verified is rejected with one answer for unknown, expired and
// foreign identifiers, so the answer never reveals which one it was.
//
// Some clients send conversation identifiers only as a session hint. The session
// resolver has read those from the original body already, and they are removed
// from the forwarded one instead of being rejected.
// @project-doc docs/architecture/gateway_request_lifecycle.md#history_reference_ownership

const (
	// historyItemPrefix separates item and message records from response IDs in
	// the shared owner store. The user ID follows it, so two users who receive
	// the same identifier from different upstreams never replace each other.
	historyItemPrefix = "item:"
	// historyStateCode is the OpenAI error code of a rejected stored reference.
	historyStateCode = "unsupported_response_state"
)

// HistoryOwners checks and records which user received stored upstream content.
// A nil value or store owns nothing, so every reference is rejected.
type HistoryOwners struct {
	Store *OpenAIWSStateStore  // shared response and item ownership records
	TTL   func() time.Duration // lifetime of response ownership records
}

// HistoryCaller identifies who sends a request.
type HistoryCaller struct {
	GroupID int64 // effective group that owns the records
	UserID  int64 // authenticated user
	KeyID   int64 // authenticated API Key
	// Shared lists the upstream resources that the group's administrator allows
	// all its users to name.
	Shared []string
	// Connection reports identifiers delivered earlier on the caller's own
	// WebSocket connection. It is nil for HTTP requests.
	Connection func(id string) bool
}

// HistoryDenial explains why a request may not be forwarded.
type HistoryDenial struct {
	Reason  string // stable label for logs
	Code    string // OpenAI error code; empty when the client contract has none
	Message string // client message, short enough for a WebSocket close reason
	Thread  bool   // answered with the Messages thread_not_found error
	Cause   error  // ownership lookup failure, if any
}

// itemReference locates one input entry that names a stored item.
type itemReference struct {
	index int    // position in the input array
	id    string // named item or tool call
}

// Authorize checks every stored-history reference and every upstream resource in
// a client request. It returns the body to forward, without session hints and
// without references that the request itself resolves, or the denial to present.
func (o *HistoryOwners) Authorize(ctx context.Context, caller HistoryCaller, client protocol.ProtocolID, body []byte) ([]byte, *HistoryDenial) {
	root := wirejson.ParseView(body)
	responses := client == protocol.ProtocolOpenAIResponses || filledReference(root.Get("input"))
	if denial := o.checkResponse(ctx, caller, client, root.Get("previous_response_id")); denial != nil {
		return nil, denial
	}
	if filledReference(root.Get("conversation")) {
		// The gateway has no route that creates conversations, so none can belong
		// to the caller. Chat Completions and Messages do not define the field.
		if responses {
			return nil, &HistoryDenial{
				Reason: "conversation_unsupported", Code: historyStateCode,
				Message: "conversation is not supported; send the full input or previous_response_id",
			}
		}
		body = removeField(body, "conversation")
	}
	if root.Get("conversation_id").Exists() {
		body = removeField(body, "conversation_id")
	}
	if client == protocol.ProtocolAnthropicMessages {
		for _, reference := range anthropic.ThreadReferences(root) {
			if denial := o.checkThread(ctx, caller, reference); denial != nil {
				return nil, denial
			}
		}
	}
	body, denial := o.checkItems(ctx, caller, root, body)
	if denial != nil {
		return nil, denial
	}
	return o.AuthorizeResources(ctx, caller, body)
}

// Record remembers that caller received the items, messages or resources in ids. The write
// outlives the request, because clients disconnect as soon as they have an answer.
func (o *HistoryOwners) Record(ctx context.Context, caller HistoryCaller, ids []string) error {
	if o == nil || o.Store == nil || caller.UserID <= 0 || caller.KeyID <= 0 {
		return nil
	}
	ctx = context.WithoutCancel(ctx)
	var failures []error
	for _, id := range ids {
		key := historyItemKey(caller.UserID, id)
		failures = append(failures, o.Store.BindHTTPResponseOwner(ctx, caller.GroupID, key, caller.UserID, caller.KeyID, o.ttl()))
	}
	return errors.Join(failures...)
}

// checkResponse requires a previous response that the caller created.
func (o *HistoryOwners) checkResponse(ctx context.Context, caller HistoryCaller, client protocol.ProtocolID, field gjson.Result) *HistoryDenial {
	id := strings.TrimSpace(field.String())
	if id == "" {
		return nil
	}
	denial := &HistoryDenial{Reason: "previous_response_owner_mismatch", Message: "previous_response_id is not available for this user"}
	if client != protocol.ProtocolOpenAIResponses {
		denial.Code = historyStateCode
	}
	if openai.ClassifyOpenAIPreviousResponseIDKind(id) == "message_id" {
		denial.Reason = "previous_response_id_looks_like_message_id"
		denial.Message = "previous_response_id must be a response.id (resp_*), not a message id"
		return denial
	}
	if caller.delivered(id) {
		return nil
	}
	owned, err := o.owns(ctx, caller, id)
	if owned {
		return nil
	}
	denial.Cause = err
	return denial
}

// checkThread requires a thread message that the caller received. Clients
// answer the denial by sending the full conversation.
func (o *HistoryOwners) checkThread(ctx context.Context, caller HistoryCaller, reference gjson.Result) *HistoryDenial {
	owned, err := o.ownsItem(ctx, caller, strings.TrimSpace(reference.String()))
	if owned {
		return nil
	}
	return &HistoryDenial{Reason: "thread_owner_mismatch", Message: "previous_message_id is not available for this user", Thread: true, Cause: err}
}

// checkItems requires every stored item named by the input to have been
// delivered to the caller. References to an item that the same input contains
// are removed: the upstream needs only the contained item, and forwarding both
// would let an invented item vouch for a stored one. Reasoning is never a reason
// to reject, because clients replay it beside the text it produced; without a
// verified owner it only loses its ID.
func (o *HistoryOwners) checkItems(ctx context.Context, caller HistoryCaller, root gjson.Result, body []byte) ([]byte, *HistoryDenial) {
	// A single object counts as a list of one, as some adapters wrap it.
	items := root.Get("input").Array()
	references := itemReferences(items)
	if len(references) == 0 {
		return body, nil
	}
	contained := containedItems(items)
	stateless := root.Get("store").Type == gjson.False
	verified := make(map[string]bool, len(references))
	edits := make(map[int]string) // replacement entries by position; empty removes
	for _, reference := range references {
		reasoning := isReasoning(items[reference.index])
		if contained[reference.id] {
			edits[reference.index] = unnamedReasoning(items[reference.index])
			continue
		}
		if verified[reference.id] {
			continue
		}
		owned, err := o.ownsItem(ctx, caller, reference.id)
		switch {
		case owned:
			verified[reference.id] = true
		case reasoning:
			if err != nil {
				o.Store.log("history_reasoning_lookup_failed group_id=%d cause=%v", caller.GroupID, err)
			}
			edits[reference.index] = unnamedReasoning(items[reference.index])
		case stateless && strings.HasPrefix(reference.id, "rs_"):
			// Without storage no upstream can resolve reasoning by ID. The request
			// is complete without it, so clients that still send it keep working.
			edits[reference.index] = ""
		default:
			return nil, &HistoryDenial{
				Reason: "item_reference_owner_mismatch", Code: historyStateCode, Cause: err,
				Message: "item_reference is not available for this user; send the full item",
			}
		}
	}
	if len(edits) == 0 {
		return body, nil
	}
	return replaceInput(body, items, edits), nil
}

// ownsItem reports whether an item or message was delivered to the caller, and
// keeps a stored record that is still in use.
func (o *HistoryOwners) ownsItem(ctx context.Context, caller HistoryCaller, id string) (bool, error) {
	if caller.delivered(id) {
		return true, nil
	}
	key := historyItemKey(caller.UserID, id)
	owned, err := o.owns(ctx, caller, key)
	if owned {
		// A client names the items of its whole conversation on every turn, so a
		// record must last as long as the conversation stays active.
		if renewErr := o.Store.RenewHTTPResponseOwner(ctx, caller.GroupID, key, caller.UserID, caller.KeyID, o.ttl()); renewErr != nil {
			o.Store.log("history_item_renew_failed group_id=%d cause=%v", caller.GroupID, renewErr)
		}
	}
	return owned, err
}

// owns checks the stored record under key.
func (o *HistoryOwners) owns(ctx context.Context, caller HistoryCaller, key string) (bool, error) {
	if o == nil || o.Store == nil {
		return false, nil
	}
	return ValidateHTTPResponseOwner(ctx, func() HTTPResponseOwnerReader { return o.Store }, caller.GroupID, key, caller.UserID, caller.KeyID)
}

// delivered reports an identifier that the caller's connection received.
func (c HistoryCaller) delivered(id string) bool {
	return c.Connection != nil && c.Connection(id)
}

func (o *HistoryOwners) ttl() time.Duration {
	if o.TTL == nil {
		return 0
	}
	return o.TTL()
}

// itemReferences returns the entries of a Responses input that name a stored
// item instead of containing it.
func itemReferences(items []gjson.Result) []itemReference {
	var found []itemReference
	for index, item := range items {
		if id := referencedItem(item); id != "" {
			found = append(found, itemReference{index: index, id: id})
		}
	}
	return found
}

// referencedItem returns the stored item that an input entry names, or empty
// when the entry carries its own content.
func referencedItem(item gjson.Result) string {
	if !item.IsObject() {
		return ""
	}
	switch strings.TrimSpace(item.Get("type").String()) {
	case "item_reference":
	case "":
		// The type of a reference is optional. A message without one has a role.
		if filledReference(item.Get("role")) || filledReference(item.Get("content")) {
			return ""
		}
	case "image_generation_call":
		// A generated image is either contained in result or loaded by its ID.
		if item.Get("result").String() != "" {
			return ""
		}
	case "reasoning":
		// Ciphertext carries the reasoning. Without it the upstream loads the item
		// by its ID, even when a summary is present.
		if item.Get("encrypted_content").String() != "" {
			return ""
		}
	default:
		return ""
	}
	return strings.TrimSpace(item.Get("id").String())
}

func isReasoning(item gjson.Result) bool {
	return strings.TrimSpace(item.Get("type").String()) == "reasoning"
}

// unnamedReasoning returns a reasoning entry without its ID, so that only its
// readable text is used. It returns empty for other entries and when no text
// would remain.
func unnamedReasoning(item gjson.Result) string {
	if !isReasoning(item) || len(item.Get("summary").Array())+len(item.Get("content").Array()) == 0 {
		return ""
	}
	unnamed, err := sjson.Delete(item.Raw, "id")
	if err != nil {
		return ""
	}
	return unnamed
}

// containedItems collects the IDs of the items an input contains. A tool output
// repeats the ID of its call without containing that call.
func containedItems(items []gjson.Result) map[string]bool {
	found := make(map[string]bool, len(items))
	for _, item := range items {
		if !item.IsObject() || referencedItem(item) != "" {
			continue
		}
		fields := []string{"id", "call_id"}
		if strings.HasSuffix(item.Get("type").String(), "_output") {
			fields = fields[:1]
		}
		for _, field := range fields {
			if id := strings.TrimSpace(item.Get(field).String()); id != "" {
				found[id] = true
			}
		}
	}
	return found
}

// replaceInput writes items back to body. An entry of edits replaces the item at
// its position, or removes it when empty.
func replaceInput(body []byte, items []gjson.Result, edits map[int]string) []byte {
	kept := []byte{'['}
	for i, item := range items {
		raw := item.Raw
		if edit, edited := edits[i]; edited {
			raw = edit
		}
		if raw == "" {
			continue
		}
		if len(kept) > 1 {
			kept = append(kept, ',')
		}
		kept = append(kept, raw...)
	}
	updated, err := sjson.SetRawBytes(body, "input", append(kept, ']'))
	if err != nil {
		return body
	}
	return updated
}

// filledReference reports a field that carries a usable value. Shapes the
// upstream would reject count as filled, so they never pass unchecked.
func filledReference(value gjson.Result) bool {
	switch {
	case !value.Exists() || value.Type == gjson.Null:
		return false
	case value.Type == gjson.String:
		return strings.TrimSpace(value.Str) != ""
	}
	return true
}

func removeField(body []byte, name string) []byte {
	updated, err := sjson.DeleteBytes(body, name)
	if err != nil {
		return body
	}
	return updated
}

func historyItemKey(userID int64, id string) string {
	if id = strings.TrimSpace(id); id == "" {
		return ""
	}
	return historyItemPrefix + strconv.FormatInt(userID, 10) + ":" + id
}
