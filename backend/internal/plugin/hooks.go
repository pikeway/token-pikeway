package plugin

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"golang.org/x/sync/semaphore"

	"github.com/TokenFlux/TokenRouter/plugin-sdk/go/manifest"
)

// hooks.go runs the model-traffic hooks of installed plugins. An administrator
// grants the permission, selects the groups, and decides what happens when the
// plugin fails. Desired state alone selects the plugins of a group, so a
// crashed, updating, or incompatible plugin still counts and its failure policy
// applies; only disabling it, removing it, or deselecting the group ends its
// part. The table is published as one immutable value. A host without hooks
// pays a single pointer load per request.
//
// Hook calls are short and every stream event is a separate call, so an update
// drains between two events of a long stream. They do not compete with plugin
// pages for the bounded request leases. Their own bound is memory: the bodies
// in flight for one plugin stay below a fixed total, and callers wait for room
// only within the plugin's timeout.
//
// Nothing here is stored. Logs name the plugin and the failure, never content.

const (
	// Hook content must fit the transport with room for its envelope, and the memory bound admits two bodies of the maximum size.
	maxHookBody      = 12 << 20
	hookMemory       = 32 << 20
	minHookMemory    = 256 << 10
	hookWarnInterval = 10 * time.Second
	hookEndTimeout   = time.Second
	maxHookMessage   = 500
)

// HookCall identifies one client request to a plugin.
type HookCall struct {
	ID        string // random identity of the client request
	Protocol  string // client wire protocol name
	Operation string // generate or count_tokens
	Model     string // model named by the client
	Stream    bool   // client-requested streaming
	GroupID   int64  // serving group identifier
	Caller    string // opaque plugin-scoped caller handle
}

// HookVerdict is a plugin's answer about one content.
type HookVerdict struct {
	Body   []byte       // replacement, empty to keep the original
	Drop   bool         // omitted stream event
	Reject *HookRefusal // refused client request
}

// HookRefusal is a plugin's refusal of a client request. It is returned as an
// error so that callers cannot mistake refused content for accepted content.
type HookRefusal struct {
	Status  int    // HTTP client error status
	Message string // bounded client-visible explanation
}

// HookCheck accepts or repairs a replacement; a nil replacement drops a stream event.
type HookCheck func(original, replacement []byte) ([]byte, error)

// HookTransport calls the hooks of one plugin process.
type HookTransport interface {
	// Request, Response, and Event return the plugin's verdict or a transport
	// failure. The caller bounds the context and retains the process lease.
	Request(ctx context.Context, call HookCall, body []byte) (HookVerdict, error)
	Response(ctx context.Context, call HookCall, body []byte) (HookVerdict, error)
	Event(ctx context.Context, call HookCall, name string, body []byte, index int64) (HookVerdict, error)
	// End releases the plugin's state of one stream.
	End(ctx context.Context, callID string) error
}

// HookChain runs the plugins of one client request in plugin ID order. Calls
// must not overlap. The chain keeps the plugins found when it was opened, while
// each call reads the current policy of its plugin.
type HookChain struct {
	hooks  *gatewayHooks // policy table owner
	call   HookCall      // request identity without the plugin-scoped caller
	userID int64         // caller, never sent to a plugin
	steps  []*hookStep   // ordered participating plugins
}

// hookStep is one plugin's part in one client request.
type hookStep struct {
	entry   *hookEntry // policy at the opening of the chain
	caller  string     // plugin-scoped caller handle
	events  int64      // events delivered to this plugin
	skipped bool       // stream continues without this plugin after a failure
}

// hookEntry is the immutable policy of one plugin.
type hookEntry struct {
	pluginID                  string        // installed plugin identity
	request, response, stream bool          // granted and declared hooks
	groups                    []int64       // administrator-selected groups
	required                  bool          // whether a failure refuses the client request
	timeout                   time.Duration // budget of one call including admission
	// memory survives policy changes, so bodies admitted under the previous policy still count.
	memory *semaphore.Weighted
}

// gatewayHooks owns the published hook policies of every installation.
type gatewayHooks struct {
	acquire func(context.Context, string) (*Lease, error) // process admission
	caller  func(pluginID string, userID int64) string    // opaque handle source
	logger  *slog.Logger                                  // host diagnostics
	// mu serializes changes of entries and warnings; readers use only the table.
	mu       sync.Mutex
	entries  map[string]*hookEntry // policy by plugin ID
	warnings map[string]time.Time  // last failure log by plugin ID
	table    atomic.Pointer[map[int64][]*hookEntry]
}

// Error formats the refusal for diagnostics.
func (r *HookRefusal) Error() string {
	return fmt.Sprintf("plugin refused the request (%d)", r.Status)
}

// HooksActive reports whether any enabled plugin has a hook for any group.
func (m *Manager) HooksActive() bool { return m.hooks.table.Load() != nil }

// OpenHooks returns the hooks for one client request, or nil when its group has none.
// @project-doc docs/architecture/plugin_system.md#gateway_hooks
func (m *Manager) OpenHooks(call HookCall, userID int64) *HookChain {
	table := m.hooks.table.Load()
	if table == nil || len((*table)[call.GroupID]) == 0 {
		return nil
	}
	chain := &HookChain{hooks: &m.hooks, call: call, userID: userID}
	chain.call.ID = rand.Text()
	for _, entry := range (*table)[call.GroupID] {
		step := &hookStep{entry: entry}
		if m.hooks.caller != nil {
			step.caller = m.hooks.caller(entry.pluginID, userID)
		}
		chain.steps = append(chain.steps, step)
	}
	return chain
}

// Handles reports whether any plugin of the chain declares the named manifest hook.
func (c *HookChain) Handles(hook string) bool {
	return slices.ContainsFunc(c.steps, func(step *hookStep) bool { return step.entry.handles(hook) })
}

// Request passes a client request through the chain and returns the body to process.
func (c *HookChain) Request(ctx context.Context, body []byte, check HookCheck) ([]byte, error) {
	return c.run(ctx, manifest.HookRequest, body, check, func(ctx context.Context, hooks HookTransport, call HookCall, body []byte, _ int64) (HookVerdict, error) {
		return hooks.Request(ctx, call, body)
	})
}

// Response passes a complete reply through the chain and returns the body to deliver.
func (c *HookChain) Response(ctx context.Context, body []byte, check HookCheck) ([]byte, error) {
	return c.run(ctx, manifest.HookResponse, body, check, func(ctx context.Context, hooks HookTransport, call HookCall, body []byte, _ int64) (HookVerdict, error) {
		return hooks.Response(ctx, call, body)
	})
}

// Event passes one stream event through the chain. A nil result drops the event
// and hides it from the remaining plugins.
func (c *HookChain) Event(ctx context.Context, name string, body []byte, check HookCheck) ([]byte, error) {
	return c.run(ctx, manifest.HookStream, body, check, func(ctx context.Context, hooks HookTransport, call HookCall, body []byte, index int64) (HookVerdict, error) {
		return hooks.Event(ctx, call, name, body, index)
	})
}

// Close tells every plugin that saw an event that its stream ended. Delivery
// runs in the background and may fail; the SDK also expires idle streams.
func (c *HookChain) Close() {
	for _, step := range c.steps {
		if step.events == 0 {
			continue
		}
		step.events = 0
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), hookEndTimeout)
			defer cancel()
			if lease, err := c.hooks.acquire(ctx, step.entry.pluginID); err == nil {
				defer lease.Release()
				if lease.Conn.Hooks != nil {
					_ = lease.Conn.Hooks.End(ctx, c.call.ID)
				}
			}
		}()
	}
}

// run applies one hook of every plugin in order. A refusal ends the chain. A
// failure ends it only when the administrator requires the plugin; otherwise
// the content continues unchanged, and a stream continues without that plugin
// because its state no longer matches the events.
func (c *HookChain) run(ctx context.Context, hook string, body []byte, check HookCheck, invoke func(context.Context, HookTransport, HookCall, []byte, int64) (HookVerdict, error)) ([]byte, error) {
	for _, step := range c.steps {
		entry := c.hooks.current(c.call.GroupID, step.entry.pluginID)
		if entry == nil || step.skipped || !entry.handles(hook) {
			continue
		}
		call := c.call
		call.Caller = step.caller
		index := step.events
		if hook == manifest.HookStream {
			step.events++
		}
		result, err := c.hooks.ask(ctx, entry, body, hook == manifest.HookStream, check, func(ctx context.Context, hooks HookTransport) (HookVerdict, error) {
			return invoke(ctx, hooks, call, body, index)
		})
		var refusal *HookRefusal
		switch {
		case err == nil:
			if body = result; body == nil {
				return nil, nil
			}
		case errors.As(err, &refusal):
			return nil, refusal
		case ctx.Err() != nil:
			return nil, ctx.Err()
		default:
			c.hooks.warn(entry, hook, err)
			if entry.required {
				return nil, fmt.Errorf("plugin %s: %w", entry.pluginID, err)
			}
			step.skipped = hook == manifest.HookStream
		}
	}
	return body, nil
}

// ask performs one bounded call and validates its answer. Waiting for memory
// and a process lease uses the same timeout as the plugin's work.
func (h *gatewayHooks) ask(ctx context.Context, entry *hookEntry, body []byte, droppable bool, check HookCheck, invoke func(context.Context, HookTransport) (HookVerdict, error)) ([]byte, error) {
	if len(body) > maxHookBody {
		return nil, fmt.Errorf("content of %d bytes exceeds the hook limit", len(body))
	}
	ctx, cancel := context.WithTimeout(ctx, entry.timeout)
	defer cancel()
	size := int64(max(len(body), minHookMemory))
	if err := entry.memory.Acquire(ctx, size); err != nil {
		return nil, ErrPluginBusy
	}
	defer entry.memory.Release(size)
	lease, err := h.acquire(ctx, entry.pluginID)
	if err != nil {
		return nil, err
	}
	defer lease.Release()
	if lease.Conn.Hooks == nil {
		return nil, ErrPluginUnavailable
	}
	verdict, err := invoke(ctx, lease.Conn.Hooks)
	switch {
	case err != nil:
		return nil, err
	case verdict.Reject != nil:
		return nil, boundedRefusal(*verdict.Reject)
	case verdict.Drop:
		if !droppable {
			return nil, errors.New("only stream events can be dropped")
		}
		return check(body, nil)
	case len(verdict.Body) == 0:
		return body, nil
	case len(verdict.Body) > maxHookBody:
		return nil, fmt.Errorf("replacement of %d bytes exceeds the hook limit", len(verdict.Body))
	}
	return check(body, verdict.Body)
}

// current returns the published policy of one plugin for a group, or nil after
// an administrator ended its part.
func (h *gatewayHooks) current(groupID int64, pluginID string) *hookEntry {
	table := h.table.Load()
	if table == nil {
		return nil
	}
	for _, entry := range (*table)[groupID] {
		if entry.pluginID == pluginID {
			return entry
		}
	}
	return nil
}

// warn logs a failure at most once per interval and plugin.
func (h *gatewayHooks) warn(entry *hookEntry, hook string, err error) {
	now := time.Now()
	h.mu.Lock()
	recent := now.Sub(h.warnings[entry.pluginID]) < hookWarnInterval
	if !recent {
		h.warnings[entry.pluginID] = now
	}
	h.mu.Unlock()
	if !recent {
		h.logger.Warn("Plugin gateway hook failed", "plugin_id", entry.pluginID, "hook", hook, "request_refused", entry.required, "error", err)
	}
}

// set publishes the policy of one installation, or removes it for a nil item.
func (h *gatewayHooks) set(id string, item *Installation) {
	entry := newHookEntry(item)
	h.mu.Lock()
	defer h.mu.Unlock()
	previous := h.entries[id]
	if entry == nil && previous == nil {
		return
	}
	if entry == nil {
		delete(h.entries, id)
		delete(h.warnings, id)
	} else {
		if previous != nil {
			entry.memory = previous.memory
		}
		h.entries[id] = entry
	}
	table := make(map[int64][]*hookEntry)
	for _, entry := range h.entries {
		for _, group := range entry.groups {
			table[group] = append(table[group], entry)
		}
	}
	if len(table) == 0 {
		h.table.Store(nil)
		return
	}
	for _, entries := range table {
		slices.SortFunc(entries, func(a, b *hookEntry) int { return cmp.Compare(a.pluginID, b.pluginID) })
	}
	h.table.Store(&table)
}

// newHookEntry derives the hook policy from desired state. It returns nil
// unless an enabled plugin declares a hook, holds the matching permission, and
// has at least one selected group.
func newHookEntry(item *Installation) *hookEntry {
	if item == nil || !item.Enabled || item.Manifest == nil || item.Manifest.Backend == nil || len(item.Manifest.Backend.Hooks) == 0 {
		return nil
	}
	limits, err := ParseLimits(item.Limits)
	if err != nil || len(limits.Gateway.GroupIDs) == 0 {
		return nil
	}
	allowed := func(hook, permission string) bool {
		return slices.Contains(item.Manifest.Backend.Hooks, hook) && slices.Contains(item.GrantedPermissions, permission)
	}
	entry := &hookEntry{
		pluginID: item.PluginID,
		request:  allowed(manifest.HookRequest, manifest.PermissionGatewayRequest),
		response: allowed(manifest.HookResponse, manifest.PermissionGatewayResponse),
		stream:   allowed(manifest.HookStream, manifest.PermissionGatewayResponse),
		groups:   limits.Gateway.GroupIDs,
		required: limits.Gateway.OnFailure == HookFailureReject,
		timeout:  time.Duration(limits.Gateway.TimeoutMS) * time.Millisecond,
		memory:   semaphore.NewWeighted(hookMemory),
	}
	if !entry.request && !entry.response && !entry.stream {
		return nil
	}
	return entry
}

// handles reports whether the policy includes the named manifest hook.
func (e *hookEntry) handles(hook string) bool {
	switch hook {
	case manifest.HookRequest:
		return e.request
	case manifest.HookResponse:
		return e.response
	case manifest.HookStream:
		return e.stream
	}
	return false
}

// boundedRefusal limits a plugin's refusal to a client error status and a
// short valid text.
func boundedRefusal(refusal HookRefusal) *HookRefusal {
	if refusal.Status < 400 || refusal.Status > 499 {
		refusal.Status = 403
	}
	refusal.Message = strings.TrimSpace(strings.ToValidUTF8(refusal.Message, ""))
	if utf8.RuneCountInString(refusal.Message) > maxHookMessage {
		refusal.Message = string([]rune(refusal.Message)[:maxHookMessage])
	}
	if refusal.Message == "" {
		refusal.Message = "The request was refused by a gateway extension."
	}
	return &refusal
}
