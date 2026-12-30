package config

import "fmt"

// pikeway_gateway.go defines startup compatibility choices reimplemented from Sub2API.

// GatewayPikewayConfig keeps optional relay compatibility separate from upstream defaults.
// @project-doc docs/interfaces/configuration.md#pikeway_gateway_compatibility
type GatewayPikewayConfig struct {
	UpstreamGzipRequestHosts            []string `yaml:"upstream_gzip_request_hosts"` // Exact opt-in destination hostnames.
	DisableOpenAITransportErrorCooldown bool     `yaml:"disable_openai_transport_error_cooldown"`
	AlphaSearchMaxConcurrentPerUser     int      `yaml:"alpha_search_max_concurrent_per_user"`
	AlphaSearchWaitTimeoutSeconds       int      `yaml:"alpha_search_wait_timeout_seconds"`
	// MinOutputTokens floors positive cross-protocol Responses limits; zero preserves the client limit.
	MinOutputTokens int `yaml:"min_output_tokens"`
	// AntigravityGeminiOmitIncludeThoughts omits automatically added Gemini summaries.
	AntigravityGeminiOmitIncludeThoughts bool `yaml:"antigravity_gemini_omit_include_thoughts"`
}

func (c *Config) setPikewayGatewayDefaults() {
	c.Gateway.Pikeway.UpstreamGzipRequestHosts = []string{}
	c.Gateway.Pikeway.MinOutputTokens = 128
	c.Gateway.Pikeway.AlphaSearchMaxConcurrentPerUser = 3
	c.Gateway.Pikeway.AlphaSearchWaitTimeoutSeconds = 15
}

func (c *Config) validatePikewayGatewayCompatibility() error {
	interval := c.Gateway.Streaming.WaitPingIntervalSeconds
	if interval != 0 && (interval < 5 || interval > 30) {
		return fmt.Errorf("gateway.streaming.wait_ping_interval_seconds must be 0 (disabled) or between 5-30 seconds")
	}
	if c.Gateway.Pikeway.AlphaSearchMaxConcurrentPerUser < 0 || c.Gateway.Pikeway.AlphaSearchMaxConcurrentPerUser > 1000 {
		return fmt.Errorf("gateway.pikeway.alpha_search_max_concurrent_per_user must be between 0 and 1000")
	}
	if c.Gateway.Pikeway.AlphaSearchMaxConcurrentPerUser > 0 && (c.Gateway.Pikeway.AlphaSearchWaitTimeoutSeconds < 1 || c.Gateway.Pikeway.AlphaSearchWaitTimeoutSeconds > 300) {
		return fmt.Errorf("gateway.pikeway.alpha_search_wait_timeout_seconds must be between 1 and 300 when enabled")
	}
	if c.Gateway.Pikeway.MinOutputTokens < 0 {
		return fmt.Errorf("gateway.pikeway.min_output_tokens must be nonnegative")
	}
	return nil
}
