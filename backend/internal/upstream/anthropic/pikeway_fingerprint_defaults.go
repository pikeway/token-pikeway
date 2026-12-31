package anthropic

// pikeway_fingerprint_defaults.go keeps startup fingerprint defaults aligned with headers.
// This only updates the fallback for absent client data; accepted caller versions
// and source markers remain unchanged. Configuration runs before request handling.

func pikewayConfigureFingerprintDefaults() {
	DefaultFingerprint.UserAgent = DefaultHeaders["User-Agent"]
}
