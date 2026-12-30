package moderation

import (
	"context"
	"errors"
	"strings"
	"time"

	infraerrors "github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
)

// pikeway_engines.go keeps OpenAI's legacy fields as its persisted profile.
// TypeSafe credentials, thresholds and connection settings have separate storage.
const (
	PikewayModerationOpenAI   = "openai"
	PikewayModerationTypeSafe = "typesafe"
)

var errPikewayImagesNotAudited = errors.New("TypeSafe is text-only; images were not audited")

type PikewayEngineProfile struct {
	BaseURL        string                            `json:"base_url"`
	Model          string                            `json:"model"`
	ProxyID        *int64                            `json:"proxy_id,omitempty"`
	APIKeys        []string                          `json:"api_keys,omitempty"`
	APIKeyMetadata []ContentModerationAPIKeyMetadata `json:"api_key_metadata,omitempty"`
	TimeoutMS      int                               `json:"timeout_ms"`
	RetryCount     int                               `json:"retry_count"`
	Thresholds     map[string]float64                `json:"thresholds"`
}

type PikewayEngineConfig struct {
	Engine           string                `json:"engine,omitempty"`
	TypeSafe         *PikewayEngineProfile `json:"typesafe,omitempty"`
	pikewayEffective bool
}

type PikewayEngineView struct {
	Engine        string                                  `json:"engine"`
	EngineConfigs map[string]*ContentModerationConfigView `json:"engine_configs,omitempty"`
}

type PikewayEngineInput struct {
	Engine        *string                                       `json:"engine"`
	EngineConfigs map[string]UpdateContentModerationConfigInput `json:"engine_configs,omitempty"`
}
type PikewayEngineTestInput struct {
	Engine string `json:"engine"`
}

type PikewayEngineMeta struct {
	Engine        string `json:"engine"`
	Model         string `json:"model,omitempty"`
	RulesVersion  string `json:"rules_version,omitempty"`
	SkippedImages int    `json:"skipped_images"`
}

func pikewayEngine(engine string) string {
	if engine == "" {
		return PikewayModerationOpenAI
	}
	return engine
}

func pikewayValidEngine(engine string) bool {
	return pikewayEngine(engine) == PikewayModerationOpenAI || engine == PikewayModerationTypeSafe
}

func pikewayEngineDefaults(engine string) *PikewayEngineProfile {
	p := &PikewayEngineProfile{BaseURL: defaultContentModerationBaseURL, Model: defaultContentModerationModel, TimeoutMS: defaultContentModerationTimeoutMS, RetryCount: defaultContentModerationRetryCount, Thresholds: ContentModerationDefaultThresholds()}
	if engine == PikewayModerationTypeSafe {
		p.BaseURL, p.Model = "https://api.typesafe.ai", "jev-latest"
	}
	return p
}

func pikewayCloneProfile(p *PikewayEngineProfile) *PikewayEngineProfile {
	if p == nil {
		return nil
	}
	out := *p
	out.ProxyID = cloneInt64Ptr(p.ProxyID)
	out.APIKeys = append([]string(nil), p.APIKeys...)
	out.APIKeyMetadata = append([]ContentModerationAPIKeyMetadata(nil), p.APIKeyMetadata...)
	out.Thresholds = cloneFloatMap(p.Thresholds)
	return &out
}

func (cfg *ContentModerationConfig) pikewayProfile() *PikewayEngineProfile {
	return &PikewayEngineProfile{BaseURL: cfg.BaseURL, Model: cfg.Model, ProxyID: cloneInt64Ptr(cfg.ProxyID), APIKeys: append([]string(nil), cfg.APIKeys...), APIKeyMetadata: append([]ContentModerationAPIKeyMetadata(nil), cfg.APIKeyMetadata...), TimeoutMS: cfg.TimeoutMS, RetryCount: cfg.RetryCount, Thresholds: cloneFloatMap(cfg.Thresholds)}
}

func (cfg *ContentModerationConfig) pikewayApplyProfile(p *PikewayEngineProfile) {
	p = pikewayCloneProfile(p)
	cfg.BaseURL, cfg.Model, cfg.ProxyID = p.BaseURL, p.Model, p.ProxyID
	cfg.APIKey, cfg.APIKeys, cfg.APIKeyMetadata = "", p.APIKeys, p.APIKeyMetadata
	cfg.TimeoutMS, cfg.RetryCount, cfg.Thresholds = p.TimeoutMS, p.RetryCount, p.Thresholds
}

func (cfg *ContentModerationConfig) pikewayEffectiveConfig(engine string) *ContentModerationConfig {
	out := cloneContentModerationConfig(cfg)
	out.Engine = pikewayEngine(engine)
	if out.Engine == PikewayModerationTypeSafe && !cfg.pikewayEffective {
		p := cfg.TypeSafe
		if p == nil {
			p = pikewayEngineDefaults(out.Engine)
		}
		out.pikewayApplyProfile(p)
	}
	out.pikewayEffective = true
	return out
}

func (cfg *ContentModerationConfig) pikewayNormalizeProfiles() {
	cfg.Engine = pikewayEngine(cfg.Engine)
	if cfg.pikewayEffective {
		return
	}
	p := pikewayCloneProfile(cfg.TypeSafe)
	if p == nil {
		p = pikewayEngineDefaults(PikewayModerationTypeSafe)
	}
	defaults := pikewayEngineDefaults(PikewayModerationTypeSafe)
	if strings.TrimSpace(p.BaseURL) == "" {
		p.BaseURL = defaults.BaseURL
	}
	if strings.TrimSpace(p.Model) == "" {
		p.Model = defaults.Model
	}
	tmp := defaultContentModerationConfig()
	tmp.pikewayEffective = true
	tmp.pikewayApplyProfile(p)
	tmp.normalize()
	cfg.TypeSafe = tmp.pikewayProfile()
}

// pikewayPrepareEngineUpdate selects the edited profile before legacy field
// updates run. finish restores the persisted OpenAI fields after validation.
func (cfg *ContentModerationConfig) pikewayPrepareEngineUpdate(input UpdateContentModerationConfigInput) (func(), error) {
	engine := cfg.Engine
	if input.Engine != nil {
		engine = strings.TrimSpace(*input.Engine)
	}
	if !pikewayValidEngine(engine) {
		return nil, infraerrors.BadRequest("INVALID_CONTENT_MODERATION_ENGINE", "Invalid moderation engine")
	}
	// Public key hashes are engine-scoped; persistence metadata remains keyed by
	// the legacy credential digest within each already isolated profile.
	if engine == PikewayModerationTypeSafe {
		hashes := map[string]string{}
		for _, key := range cfg.TypeSafe.APIKeys {
			hashes[moderationAPIKeyHash(pikewayHealthKey(key, engine))] = moderationAPIKeyHash(key)
		}
		if input.DeleteAPIKeyHashes != nil {
			out := append([]string(nil), (*input.DeleteAPIKeyHashes)...)
			for i, hash := range out {
				if raw, ok := hashes[hash]; ok {
					out[i] = raw
				}
			}
			*input.DeleteAPIKeyHashes = out
		}
		if input.APIKeyUpdates != nil {
			out := append([]ContentModerationAPIKeyMetadata(nil), (*input.APIKeyUpdates)...)
			for i := range out {
				if raw, ok := hashes[out[i].KeyHash]; ok {
					out[i].KeyHash = raw
				}
			}
			*input.APIKeyUpdates = out
		}
	}
	openai := cfg.pikewayProfile()
	engine = pikewayEngine(engine)
	if engine == PikewayModerationTypeSafe {
		cfg.pikewayApplyProfile(cfg.TypeSafe)
	}
	cfg.Engine, cfg.pikewayEffective = engine, true
	// Blank connection edits reset to this engine's defaults.
	defaults := pikewayEngineDefaults(engine)
	if input.BaseURL != nil && strings.TrimSpace(*input.BaseURL) == "" {
		*input.BaseURL = defaults.BaseURL
	}
	if input.Model != nil && strings.TrimSpace(*input.Model) == "" {
		*input.Model = defaults.Model
	}
	return func() {
		if engine == PikewayModerationTypeSafe {
			cfg.TypeSafe = cfg.pikewayProfile()
			cfg.pikewayApplyProfile(openai)
		}
		cfg.pikewayEffective = false
	}, nil
}

func (s *ContentModerationService) pikewayConfigView(cfg *ContentModerationConfig) *ContentModerationConfigView {
	view := s.configView(cfg.pikewayEffectiveConfig(cfg.Engine))
	view.Engine = pikewayEngine(cfg.Engine)
	view.EngineConfigs = map[string]*ContentModerationConfigView{}
	for _, engine := range []string{PikewayModerationOpenAI, PikewayModerationTypeSafe} {
		profile := s.configView(cfg.pikewayEffectiveConfig(engine))
		profile.Engine = engine
		view.EngineConfigs[engine] = profile
	}
	return view
}

func pikewayHealthKey(key string, engine ...string) string {
	if len(engine) > 0 && engine[0] == PikewayModerationTypeSafe {
		return "typesafe\x00" + strings.TrimSpace(key)
	}
	return key
}

// pikewayTestEngine selects a profile without persisting it. Invalid engine
// requests must never silently select another credential pool.
func pikewayTestEngine(cfg *ContentModerationConfig, engine string) (*ContentModerationConfig, error) {
	if engine == "" {
		engine = cfg.Engine
	}
	if !pikewayValidEngine(engine) {
		return nil, infraerrors.BadRequest("INVALID_CONTENT_MODERATION_ENGINE", "Invalid moderation engine")
	}
	return cfg.pikewayEffectiveConfig(engine), nil
}

// Keep proxy resolution inside the exchange deadline, including cancellation.
func (s *ContentModerationService) pikewayResolveProxy(ctx context.Context, id *int64) (string, error) {
	if id == nil {
		return "", nil
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if s.proxyRepo == nil {
		return "", errors.New("moderation proxy unavailable")
	}
	proxy, err := s.proxyRepo.Lookup(ctx, *id, time.Now())
	if err != nil || !proxy.Active || proxy.Expired || strings.TrimSpace(proxy.URL) == "" {
		return "", errors.New("moderation proxy unavailable")
	}
	return proxy.URL, nil
}
