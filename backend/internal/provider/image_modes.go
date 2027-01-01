package provider

import (
	"github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// image_modes.go reads and validates per-endpoint Images transport capabilities.
// OpenAI API-key providers can declare different modes for generation and
// editing. Missing values follow the client through the both-mode default;
// validation rejects unsupported values before any provider configuration is
// persisted by creation, editing, import, or batch operations.

const (
	// These credential keys store independent capabilities, allowing bulk patches
	// to change one endpoint without replacing the other endpoint's configured mode.
	ImagesGIFEnabledKey      = "images_gif_enabled"
	ImageSizeTiersKey        = "image_size_tiers"         // accepted size tiers; missing accepts every size
	CodexImagesAPIEnabledKey = "codex_images_api_enabled" // false keeps OAuth images on the hosted tool
	ImagesGenerationsModeKey = "images_generations_mode"
	ImagesEditsModeKey       = "images_edits_mode"
)

// ImageStreamMode reads the configured Images capability for the requested
// operation. Missing keys and inapplicable provider types follow the client;
// malformed stored values return an error before a generation can be submitted.
func (r *Record) ImageStreamMode(operation protocol.ProtocolID) (protocol.ImageStreamMode, error) {
	if r == nil || r.Platform != capability.PlatformOpenAI || r.Type != capability.ProviderTypeAPIKey {
		return protocol.ImageModeBoth, nil
	}
	key := ImagesGenerationsModeKey
	if operation == protocol.ProtocolImagesEdits {
		key = ImagesEditsModeKey
	}
	return readImageStreamMode(r.Credentials, key)
}

// validateImageStreamModes checks supplied capabilities before provider persistence.
// Configuration is accepted only for OpenAI API-key records, including when the
// corresponding Images protocol is currently disabled and retains its settings.
func validateImageStreamModes(r *Record) error {
	if value, exists := r.Extra[ImagesGIFEnabledKey]; exists {
		if _, valid := value.(bool); !valid || r.Platform != capability.PlatformOpenAI || (r.Type != capability.ProviderTypeOAuth && r.Type != capability.ProviderTypeAPIKey) {
			return apperror.BadRequest("IMAGE_GIF_SETTING_INVALID", "images_gif_enabled must be a boolean on an OpenAI OAuth or API key provider")
		}
	}
	if value, exists := r.Extra[ImageSizeTiersKey]; exists {
		if _, valid := readImageSizeTiers(value); !valid || r.Platform != capability.PlatformOpenAI || (r.Type != capability.ProviderTypeOAuth && r.Type != capability.ProviderTypeAPIKey) {
			return apperror.BadRequest("IMAGE_SIZE_TIERS_INVALID", "image_size_tiers must be a list of 1K, 2K and 4K on an OpenAI OAuth or API key provider")
		}
	}
	if value, exists := r.Extra[CodexImagesAPIEnabledKey]; exists {
		if _, valid := value.(bool); !valid || r.Platform != capability.PlatformOpenAI || r.Type != capability.ProviderTypeOAuth {
			return apperror.BadRequest("CODEX_IMAGES_API_SETTING_INVALID", "codex_images_api_enabled must be a boolean on an OpenAI OAuth provider")
		}
	}
	for _, key := range []string{ImagesGenerationsModeKey, ImagesEditsModeKey} {
		if _, exists := r.Credentials[key]; !exists {
			continue
		}
		if r.Platform != capability.PlatformOpenAI || r.Type != capability.ProviderTypeAPIKey {
			return apperror.BadRequest("IMAGE_STREAM_MODE_INVALID", "Image stream modes require an OpenAI API key provider")
		}
		if _, err := readImageStreamMode(r.Credentials, key); err != nil {
			return err
		}
	}
	return nil
}

// readImageStreamMode parses one optional credential value using the shared enum.
// An absent key defaults to both; present null, empty, and non-string values are
// invalid so configuration mistakes cannot silently select another transport.
func readImageStreamMode(credentials map[string]any, key string) (protocol.ImageStreamMode, error) {
	raw, exists := credentials[key]
	if !exists {
		return protocol.ImageModeBoth, nil
	}
	value, ok := raw.(string)
	mode := protocol.ImageStreamMode(value)
	if !ok || !mode.Valid() {
		return "", apperror.BadRequest("IMAGE_STREAM_MODE_INVALID", key+" must be non_streaming, streaming, or both")
	}
	return mode, nil
}

// CodexImagesEnabled reports whether OAuth images may use the native Codex
// Images endpoints. They are used unless the provider switches them off.
func (r *Record) CodexImagesEnabled() bool {
	enabled, valid := r.Extra[CodexImagesAPIEnabledKey].(bool)
	return !valid || enabled
}

// ImageSizeTiers returns the size tiers this provider accepts for image requests.
// Nil means every size, which is also the meaning of a missing or empty list.
func (r *Record) ImageSizeTiers() []string {
	if r == nil || r.Platform != capability.PlatformOpenAI {
		return nil
	}
	tiers, _ := readImageSizeTiers(r.Extra[ImageSizeTiersKey])
	return tiers
}

// readImageSizeTiers parses a stored list. It reports false for other types and
// for names outside 1K, 2K and 4K.
func readImageSizeTiers(value any) ([]string, bool) {
	var tiers []string
	switch list := value.(type) {
	case []string:
		tiers = list
	case []any:
		for _, item := range list {
			tier, ok := item.(string)
			if !ok {
				return nil, false
			}
			tiers = append(tiers, tier)
		}
	default:
		return nil, false
	}
	for _, tier := range tiers {
		if tier != "1K" && tier != "2K" && tier != "4K" {
			return nil, false
		}
	}
	return tiers, true
}

// SupportsImageGIF reports configured GIF eligibility for one image operation.
// Missing settings enable supported OpenAI credentials. Native Images endpoints
// configured as streaming-only remain ineligible because GIFs require buffered output.
func (r *Record) SupportsImageGIF(operation protocol.ProtocolID) bool {
	if r == nil || r.Platform != capability.PlatformOpenAI || (r.Type != capability.ProviderTypeOAuth && r.Type != capability.ProviderTypeAPIKey) {
		return false
	}
	if value, present := r.Extra[ImagesGIFEnabledKey]; present {
		enabled, valid := value.(bool)
		if !valid || !enabled {
			return false
		}
	}
	if operation == protocol.ProtocolImagesGenerations || operation == protocol.ProtocolImagesEdits {
		mode, err := r.ImageStreamMode(operation)
		return err == nil && mode != protocol.ImageModeStreaming
	}
	return true
}
