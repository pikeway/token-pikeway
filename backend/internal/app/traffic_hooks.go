package app

import (
	"context"
	"errors"

	"github.com/TokenFlux/TokenRouter/internal/gateway/traffichook"
	"github.com/TokenFlux/TokenRouter/internal/plugin"
	"github.com/TokenFlux/TokenRouter/plugin-sdk/go/manifest"
)

// traffic_hooks.go connects the gateway's extension port to installed plugins.
// Neither side knows the other: the gateway owns placement and content rules,
// and the plugin manager owns processes, policies, and limits.

// pluginHooks finds the plugins of a serving group.
type pluginHooks struct{ plugins *plugin.Manager }

// pluginHookChain adapts one plugin chain to the gateway port.
type pluginHookChain struct{ chain *plugin.HookChain }

// provideTrafficHooks returns the plugin-backed registry, or nil without a plugin manager.
func provideTrafficHooks(plugins *plugin.Manager) traffichook.Registry {
	if plugins == nil {
		return nil
	}
	return pluginHooks{plugins: plugins}
}

// Active reports whether any group has a hook.
func (h pluginHooks) Active() bool { return h.plugins.HooksActive() }

// Open starts the plugin chain of one client request.
func (h pluginHooks) Open(call traffichook.Call) traffichook.Chain {
	chain := h.plugins.OpenHooks(plugin.HookCall{
		Protocol: string(call.Protocol), Operation: call.Operation, Model: call.Model,
		Stream: call.Stream, GroupID: call.GroupID,
	}, call.UserID)
	if chain == nil {
		return nil
	}
	return pluginHookChain{chain: chain}
}

// HandlesRequests, HandlesResponses, and HandlesEvents follow the manifest hooks.
func (c pluginHookChain) HandlesRequests() bool  { return c.chain.Handles(manifest.HookRequest) }
func (c pluginHookChain) HandlesResponses() bool { return c.chain.Handles(manifest.HookResponse) }
func (c pluginHookChain) HandlesEvents() bool    { return c.chain.Handles(manifest.HookStream) }

// Request, Response, and Event run the plugins and translate their refusal.
func (c pluginHookChain) Request(ctx context.Context, body []byte, check traffichook.Check) ([]byte, error) {
	result, err := c.chain.Request(ctx, body, plugin.HookCheck(check))
	return result, hookError(err)
}

func (c pluginHookChain) Response(ctx context.Context, body []byte, check traffichook.Check) ([]byte, error) {
	result, err := c.chain.Response(ctx, body, plugin.HookCheck(check))
	return result, hookError(err)
}

func (c pluginHookChain) Event(ctx context.Context, name string, body []byte, check traffichook.Check) ([]byte, error) {
	result, err := c.chain.Event(ctx, name, body, plugin.HookCheck(check))
	return result, hookError(err)
}

// Close ends the stream state of every participating plugin.
func (c pluginHookChain) Close() { c.chain.Close() }

// hookError translates a refusal and keeps every other failure.
func hookError(err error) error {
	if refusal, ok := errors.AsType[*plugin.HookRefusal](err); ok {
		return &traffichook.Rejection{Status: refusal.Status, Message: refusal.Message}
	}
	return err
}
