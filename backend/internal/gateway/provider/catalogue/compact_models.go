package catalogue

import (
	"github.com/TokenFlux/TokenRouter/internal/gateway/compact"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	protocolopenai "github.com/TokenFlux/TokenRouter/internal/protocol/openai"
	"github.com/TokenFlux/TokenRouter/internal/provider"
	provideradapter "github.com/TokenFlux/TokenRouter/internal/provider/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/routing/modelmap"
	"github.com/TokenFlux/TokenRouter/internal/upstream/openai"
)

// compact_models.go binds provider and global model rules to compact recovery.
// Legacy compact failures can select a provider-specific replacement or a
// configured global model. The attempt adapter reads the selected provider's
// compact rules first and maps a global fallback through its ordinary upstream
// model policy before recovery rewrites the body.

// CompactModels supplies configured fallback rules to compact recovery for each attempt.
type CompactModels struct {
	// Default supplies the configured global compact model. An empty value
	// disables this fallback when the selected provider has no usable compact mapping.
	Default string
}

// compactAttemptModels binds fallback settings to one selected execution provider.
type compactAttemptModels struct {
	defaults CompactModels // configured global fallback settings
	// target supplies this attempt's provider mappings. A nil target has no
	// compact override and delegates global model resolution to the empty model policy.
	target *gatewayprovider.ExecutionProvider
}

// ProviderModel reads the selected provider's compact mapping for model.
// Missing providers permit global fallback. An ambiguous override does not.
func (p compactAttemptModels) ProviderModel(model string) modelmap.Result {
	if p.target == nil {
		return modelmap.Result{}
	}
	return p.target.View().LookupCompactModel(model, "")
}

// GlobalModel returns the configured global fallback for this compact attempt.
func (p compactAttemptModels) GlobalModel() string { return p.defaults.Default }

// ResolveGlobalModel maps the configured fallback through this attempt's ordinary
// OpenAI model policy. The compact flag is false because compact-specific mapping
// has already been considered separately by ProviderModel.
//
// The setting names an OpenAI model, so providers of other platforms get it only
// when they declare it themselves.
func (p compactAttemptModels) ResolveGlobalModel(model string) string {
	if p.target != nil && p.target.Record.Platform != capability.PlatformOpenAI && !declaresModel(&p.target.Record, model) {
		return ""
	}
	return gatewayprovider.ExecutionModelPolicy(p.target).OpenAIUpstream(model, false)
}

// declaresModel reports whether the provider's own mapping or whitelist names
// the model. A provider without either accepts any name, which does not say
// that its upstream serves the model.
func declaresModel(record *provider.Record, model string) bool {
	defaults, rules := provideradapter.ModelDefaults(), provideradapter.ModelRules(record)
	if !record.IsModelSupported(model, defaults, rules) {
		return false
	}
	mapping := provider.ResolveModelMapping(record, defaults)
	if _, mapped, _ := provider.ResolveMappedModelForEffort(mapping, nil, model, ""); mapped {
		return true
	}
	whitelist, explicit := provider.ResolveFinalModelWhitelist(record.Platform, record.Credentials, mapping)
	_, unrestricted := whitelist["*"]
	return explicit && len(whitelist) > 0 && !unrestricted
}

// Recovery binds fallback model reads, OpenAI failure classification, and the
// body rewriter for one provider attempt. The returned value delegates retry
// decisions to compact.Recovery and leaves response observations and closure
// to the HTTP adapter.
func (p CompactModels) Recovery(target *gatewayprovider.ExecutionProvider) compact.Recovery {
	return compact.Recovery{Models: compactAttemptModels{defaults: p, target: target}, ContextWindow: openai.IsOpenAIContextWindowError, RewriteModel: protocolopenai.ReplaceModelInBody}
}
