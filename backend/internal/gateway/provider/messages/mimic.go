package messages

import (
	"context"
	"encoding/json"

	"github.com/tidwall/gjson"

	gatewayadapter "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/upstream/anthropic"
)

// mimic.go adapts system prompts, datelines, and metadata for Anthropic OAuth
// conversion.
// OAuth conversion can move a client system prompt into message history while
// adding the selected model identity prefix. Dateline normalization has
// separate provider eligibility, and metadata injection can defer to configured
// metadata passthrough when the fingerprint service supplies an identity.

// mimicAttempt retains the caller system input for OAuth conversion rewrites.
type mimicAttempt struct {
	// attempt shares the current conversion state with the mimic wrapper,
	// so tool rewrites remain available to the same response output.
	*attempt // current conversion attempt state
	// systemRaw retains the supplied caller system fallback when body omits a
	// top-level system field before cloak system preparation runs.
	systemRaw any // caller system prompt value
}

// shouldNormalizeDateline reports whether the current setting enables
// normalization for Anthropic OAuth or Setup Token requests. Missing targets
// and settings readers disable this path for the caller.
func (r *Runtime) shouldNormalizeDateline(ctx context.Context, target *gatewayadapter.ExecutionProvider) bool {
	return target != nil && target.View().IsAnthropicOAuthOrSetupToken() && r.dependencies.Settings != nil && r.dependencies.Settings.IsClientDatelineNormalizationEnabled(ctx)
}

// normalizeDateline returns rewritten request bytes when an eligible body
// contains a recognized dateline. Disabled eligibility or unchanged text
// returns nil and false, so callers retain their current body.
func (r *Runtime) normalizeDateline(ctx context.Context, target *gatewayadapter.ExecutionProvider, body []byte) ([]byte, bool) {
	if !r.shouldNormalizeDateline(ctx, target) {
		return nil, false
	}
	// Normalize the recognized dateline before forwarding so eligible
	// client fingerprint text uses the upstream normalizer while ordinary
	// user prose keeps its spelling.
	next, _, changed := anthropic.NormalizeDateline(body)
	if !changed {
		return nil, false
	}
	return next, true
}

// MimicMetadata derives missing OAuth metadata after a successful fingerprint
// lookup for the current request. Missing request/fingerprint data and enabled
// metadata passthrough return empty, letting the caller skip metadata
// injection.
func (a *mimicAttempt) MimicMetadata(ctx context.Context, body []byte) string {
	if a.s.dependencies.Fingerprint == nil || !a.c.RequestPresent() {
		return ""
	}
	fp, err := a.s.dependencies.Fingerprint.GetOrCreateFingerprint(ctx, a.provider.Record.ID, a.c.RequestHeaders())
	// A failed or empty fingerprint lookup leaves metadata injection
	// disabled, allowing the prepared request to proceed with its existing
	// identity fields.
	if err != nil || fp == nil {
		return ""
	}
	mimic := false
	if a.s.dependencies.Settings != nil {
		_, mimic, _ = a.s.dependencies.Settings.GetGatewayForwardingSettings(ctx)
	}
	if mimic {
		return ""
	}
	return metadataUserIDFromBody(ctx, a.provider, fp, body)
}

// mimic applies the shared OAuth preparation flow with the conversion attempt
// state supplied by the caller. Pre-mimic cache_control presence is recorded
// on state before OAuth system or tool blocks are added so subsequent group
// cache policy checks inspect the original request's marker state. Tool
// restoration remains in state, and ineligible targets keep their input.
func (r *Runtime) mimic(ctx context.Context, output HTTPBoundary, state *AttemptState, target *gatewayadapter.ExecutionProvider, body []byte, system any, model string) []byte {
	eligible := target != nil && target.View().IsOAuth()
	if eligible && len(body) > 0 && state != nil {
		had := anthropic.HasAnyCacheControl(body)
		state.ClientHadCacheControl = &had
		state.MimicApplied = true
	}
	a := newAttempt(r, output, target)
	a.state = state
	adapter := &mimicAttempt{attempt: a, systemRaw: system}
	return adapter.prepareMimic(ctx, eligible, body, model)
}

// prepareMimic applies identity, OAuth, and tool policy to an eligible request body.
// Ineligible or empty bodies return the supplied slice with no port calls;
// eligible bodies require usable ports and retain each callback's returned
// bytes for the next step.
//
// System cache markers are kept with or without injection. Nonempty
// metadata enables identity injection before tool rewriting. A reported tool
// rewrite binds its response restoration state; otherwise tools-last policy
// supplies the final body. Slice ownership remains with the individual callback
// implementations rather than being guaranteed by this orchestration.
func (a *mimicAttempt) prepareMimic(ctx context.Context, eligible bool, body []byte, model string) []byte {
	if !eligible || len(body) == 0 {
		return body
	}
	if a.systemRaw != nil && !gjson.GetBytes(body, "system").Exists() {
		if raw, err := json.Marshal(a.systemRaw); err == nil {
			if next, ok := anthropic.SetJSONRawBytes(body, "system", raw); ok {
				body = next
			}
		}
	}
	body = a.PrepareCloakSystem(ctx, body, model)
	options := anthropic.ClaudeOAuthNormalizeOptions{}
	if a.c != nil {
		options.Entrypoint = anthropic.ClaudeCloakRequestEntrypoint(body, a.c.RequestHeaders())
	}
	if metadata := a.MimicMetadata(ctx, body); metadata != "" {
		options.InjectMetadata = true
		options.MetadataUserID = metadata
	}
	body = a.NormalizeOAuth(body, options)
	// A tool rewrite creates a response-restoration map that needs binding to
	// this request. Without such a map, apply the separate tools-last breakpoint
	// rule to the normalized body.
	if next, found := a.RewriteTools(body); found {
		body = next
		a.BindTools()
	} else {
		body = anthropic.ApplyToolsLastCacheBreakpoint(body)
	}
	return body
}
