package google

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
)

// service_account.go defines service-account key fields and token-exchange
// responses used by Vertex authentication.
// Vertex service-account parsing requires project, email, and private-key text
// before token exchange. That parser overwrites the supplied token URI with
// Google's fixed endpoint, while the lower-level exchange reads the resulting
// URI as both assertion audience and token request destination.

const (
	// VertexDefaultLocation selects the default regional Vertex AI endpoint
	// when neither model overrides nor provider credentials supply a location.
	VertexDefaultLocation = "us-central1"

	vertexGlobalLocation = "global"

	// VertexMultiRegionPriceFactor is what Google charges on the us and eu
	// multi-region endpoints relative to the global price.
	VertexMultiRegionPriceFactor = 1.1
)

// vertexMultiRegionModels lists the Gemini models that Vertex AI serves on both
// the us and the eu multi-region endpoint.
var vertexMultiRegionModels = []string{
	"gemini-3.1-flash-image", "gemini-3.1-flash-lite", "gemini-3.5-flash", "gemini-3.5-flash-lite",
	"gemini-3.6-flash", "gemini-3.7-flash", "gemini-3.8-flash", "gemini-4-argon",
}

// VertexAPIHost returns the Vertex AI host for location. The global location and
// the us and eu multi-regions have their own host forms.
func VertexAPIHost(location string) string {
	switch location {
	case vertexGlobalLocation:
		return "aiplatform.googleapis.com"
	case "us", "eu":
		return "aiplatform." + location + ".rep.googleapis.com"
	default:
		return location + "-aiplatform.googleapis.com"
	}
}

// VertexServesMultiRegion reports whether location is a multi-region that serves
// the Gemini model.
func VertexServesMultiRegion(location, model string) bool {
	return (location == "us" || location == "eu") && slices.Contains(vertexMultiRegionModels, strings.TrimSpace(model))
}

// VertexGeminiLocation returns the location that serves model for a provider
// configured with location. A model that the multi-region lacks runs on global.
func VertexGeminiLocation(location, model string) string {
	if (location == "us" || location == "eu") && !VertexServesMultiRegion(location, model) {
		return vertexGlobalLocation
	}
	return location
}

// ServiceAccountKey holds project identity and signing material for Google token exchange.
type ServiceAccountKey struct {
	Type      string `json:"type"`       // credential format label
	ProjectID string `json:"project_id"` // credential project identifier
	// PrivateKeyID supplies an optional JWT kid. ExchangeServiceAccountToken
	// includes its supplied value when trimming establishes that it is nonblank.
	PrivateKeyID string `json:"private_key_id"`
	PrivateKey   string `json:"private_key"`  // PEM signing key
	ClientEmail  string `json:"client_email"` // assertion issuer email
	// TokenURI supplies the assertion audience and exchange URL to googleauth.
	// ParseVertexServiceAccountJSON replaces the credential's value with its fixed
	// Google endpoint before returning a key for the Vertex execution path.
	TokenURI string `json:"token_uri"`
}

// ServiceAccountTokenResponse holds token lifetime or diagnostic fields from Google exchange.
type ServiceAccountTokenResponse struct {
	AccessToken string `json:"access_token"` // exchanged access credential
	TokenType   string `json:"token_type"`   // returned authorization scheme
	// ExpiresIn supplies the returned lifetime in seconds. googleauth converts
	// it to a duration and substitutes one hour when that duration is nonpositive,
	// then subtracts its cache skew when the selected lifetime exceeds the skew.
	ExpiresIn int64 `json:"expires_in"`
	// Error and ErrorDesc carry exchange diagnostics. For non-success HTTP
	// status, googleauth prefers trimmed ErrorDesc, then trimmed Error, then
	// trimmed response text when neither field supplies a description.
	Error     string `json:"error"`             // upstream error label
	ErrorDesc string `json:"error_description"` // upstream error description
}

// ServiceAccountTokenError is a failed response of Google's token endpoint.
type ServiceAccountTokenError struct {
	StatusCode  int    // HTTP status
	Code        string // OAuth error code, such as invalid_grant
	Description string // OAuth error description
	Message     string // best available text for diagnostics
}

// Error returns the status and the diagnostic text.
func (e *ServiceAccountTokenError) Error() string {
	return fmt.Sprintf("service account token request returned %d: %s", e.StatusCode, e.Message)
}

// AccountNotFound reports that Google deleted the service account, so its key can
// never obtain a token again. Other invalid_grant causes, such as clock skew, can
// be temporary and return false.
func (e *ServiceAccountTokenError) AccountNotFound() bool {
	return e.StatusCode == http.StatusBadRequest && e.Code == "invalid_grant" &&
		strings.Contains(strings.ToLower(e.Description), "account not found")
}
