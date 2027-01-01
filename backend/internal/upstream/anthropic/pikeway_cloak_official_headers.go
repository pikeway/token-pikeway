package anthropic

import (
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// pikeway_cloak_official_headers.go aligns official Claude Code request headers.
// Rules come from the refused header/test-header portions of CLIProxyAPI
// 280b96acea, df7e04ea28, b4e7dbd2c9, f7c738dad3, 704d76b3bd, and 1fb379b7f7,
// with wire casing from 53e6d28dfe. Version bumps themselves are excluded: SDK
// package and runtime versions default to local DefaultHeaders unless supplied.

const (
	// ClaudeCloakHelperShapeMinimal is the measured minimal native helper beta
	// and transport shape label.
	ClaudeCloakHelperShapeMinimal = "minimal"
	// ClaudeCloakHelperShapeStructured is the measured structured-output native
	// helper beta and transport shape label.
	ClaudeCloakHelperShapeStructured = "structured"
)

var (
	// ClaudeCloakHeaderWireCasing maps Go canonical header names to the exact
	// spellings official Claude Code puts on HTTP/1.1 wire requests. Apply with
	// ApplyClaudeCloakWireHeaderCasing only at the final transport boundary.
	ClaudeCloakHeaderWireCasing = map[string]string{
		"X-Stainless-Os":                            "X-Stainless-OS",
		"Anthropic-Beta":                            "anthropic-beta",
		"Anthropic-Version":                         "anthropic-version",
		"X-App":                                     "x-app",
		"X-Claude-1P-Request-Class":                 "x-claude-1p-request-class",
		"X-Claude-1p-Request-Class":                 "x-claude-1p-request-class",
		"X-Claude-Code-Prompt-Id":                   "x-claude-code-prompt-id",
		"X-Claude-Code-Request-Class":               "x-claude-code-request-class",
		"X-Claude-Code-Sandy-Plover":                "x-claude-code-sandy-plover",
		"X-Client-Request-Id":                       "x-client-request-id",
		"Anthropic-Dangerous-Direct-Browser-Access": "anthropic-dangerous-direct-browser-access",
	}

	// ClaudeCloakMessagesHeaderOrder is the measured first-party Messages header
	// serialization order after the 53e6d28dfe and 1fb379b7f7 header additions.
	ClaudeCloakMessagesHeaderOrder = []string{
		"Accept",
		"Authorization",
		"Content-Type",
		"User-Agent",
		"X-Claude-Code-Session-Id",
		"X-Stainless-Arch",
		"X-Stainless-Lang",
		"X-Stainless-OS",
		"X-Stainless-Package-Version",
		"X-Stainless-Retry-Count",
		"X-Stainless-Runtime",
		"X-Stainless-Runtime-Version",
		"X-Stainless-Timeout",
		"anthropic-beta",
		"anthropic-dangerous-direct-browser-access",
		"anthropic-version",
		"x-app",
		"x-claude-1p-request-class",
		"x-claude-code-prompt-id",
		"x-claude-code-request-class",
		"x-claude-code-sandy-plover",
		"x-client-request-id",
		"Connection",
		"Host",
		"Accept-Encoding",
		"Content-Length",
	}

	// ClaudeCloakCountTokensHeaderOrder is the measured count_tokens order,
	// which omits X-Stainless-Timeout and the main-request class headers.
	ClaudeCloakCountTokensHeaderOrder = []string{
		"Accept",
		"Authorization",
		"Content-Type",
		"User-Agent",
		"X-Claude-Code-Session-Id",
		"X-Stainless-Arch",
		"X-Stainless-Lang",
		"X-Stainless-OS",
		"X-Stainless-Package-Version",
		"X-Stainless-Retry-Count",
		"X-Stainless-Runtime",
		"X-Stainless-Runtime-Version",
		"anthropic-beta",
		"anthropic-dangerous-direct-browser-access",
		"anthropic-version",
		"x-app",
		"x-client-request-id",
		"Connection",
		"Host",
		"Accept-Encoding",
		"Content-Length",
	}

	claudeCloakSemverPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

	claudeCloakMeasuredHelperBetaShapes = func() map[string]string {
		core := func(redact bool) string {
			parts := []string{"oauth-2025-04-20", "interleaved-thinking-2025-05-14"}
			if redact {
				parts = append(parts, claudeCloakBetaRedactThinking)
			}
			parts = append(parts,
				claudeCloakBetaThinkingTokenCount,
				claudeCloakBetaContextManagement,
				claudeCloakBetaPromptCacheScope,
			)
			return strings.Join(parts, ",")
		}
		redactCore := core(true)
		plainCore := core(false)
		return map[string]string{
			redactCore: ClaudeCloakHelperShapeMinimal,
			plainCore:  ClaudeCloakHelperShapeMinimal,
			redactCore + ",advisor-tool-2026-03-01,structured-outputs-2025-12-15,cache-diagnosis-2026-04-07":                                    ClaudeCloakHelperShapeStructured,
			redactCore + ",structured-outputs-2025-12-15,fallback-credit-2026-06-01":                                                            ClaudeCloakHelperShapeStructured,
			redactCore + ",structured-outputs-2025-12-15":                                                                                       ClaudeCloakHelperShapeStructured,
			plainCore + ",structured-outputs-2025-12-15":                                                                                        ClaudeCloakHelperShapeStructured,
			redactCore + ",structured-outputs-2025-12-15,server-side-fallback-2026-06-01,fallback-credit-2026-06-01,cache-diagnosis-2026-04-07": ClaudeCloakHelperShapeStructured,
		}
	}()
)

// ClaudeCloakHeaderInput controls ApplyClaudeCloakOfficialHeaders. Empty
// BaseURL selects the first-party api.anthropic.com defaults; Input Body and
// IsHelper/IsSubagent flags identify probe, title-helper, and subagent shapes.
// IncomingHeaders carries original caller headers for native passthrough; when
// nil, values already present in the destination header map are inspected.
type ClaudeCloakHeaderInput struct {
	Body                    []byte
	BaseURL                 string
	IncomingHeaders         http.Header
	Entrypoint              string
	UserAgent               string
	BetaHeader              string
	ClientRequestID         string
	PromptID                string
	PackageVersion          string
	RuntimeVersion          string
	StainlessOS             string
	StainlessArch           string
	IsCountTokens           bool
	IsHelper                bool
	IsStream                bool
	IsSubagent              bool
	ConfirmedClaudeCode     bool
	Uncloak                 bool
	ExplicitNever           bool
	PreserveCallerTransport bool
	ApplyWireCasing         bool
}

type claudeCloakUserAgentParts struct {
	version         string
	entrypoint      string
	agentSDKVersion string
	profileUA       string
}

// ApplyClaudeCloakOfficialHeaders fills or normalizes official Claude Code
// request headers on h in place. It never touches authorization or API keys,
// and only writes anthropic-beta when input.BetaHeader is nonempty. Unconfirmed
// callers cannot spoof native gateway hints; confirmed callers keep their
// native hint values subject to the 2.1.345+ x-claude-1p-request-class gate.
func ApplyClaudeCloakOfficialHeaders(h http.Header, input ClaudeCloakHeaderInput) {
	if h == nil {
		return
	}
	incoming := input.IncomingHeaders
	lookup := func(name string) string {
		if incoming != nil {
			if v := claudeCloakHeaderValue(incoming, name); v != "" {
				return v
			}
		}
		return claudeCloakHeaderValue(h, name)
	}
	identityHeader := func(name, fallback string) {
		if input.ConfirmedClaudeCode {
			if v := lookup(name); v != "" {
				claudeCloakSetHeader(h, name, v)
				return
			}
		}
		claudeCloakSetHeader(h, name, fallback)
	}

	isFirstParty := ClaudeCloakIsFirstPartyBaseURL(input.BaseURL)
	isProbeOrHelper := ClaudeCloakIsProbeOrHelper(input.Body)
	isSubagent := input.IsSubagent || claudeCloakIsSubagent(incoming, input.Body)
	helperProfile := input.IsHelper
	countTokens := input.IsCountTokens
	entrypoint := claudeCloakEntrypoint(input.Entrypoint)

	identityHeader("Anthropic-Version", "2023-06-01")
	identityHeader("Anthropic-Dangerous-Direct-Browser-Access", "true")
	identityHeader("X-App", "cli")
	identityHeader("X-Stainless-Retry-Count", "0")
	identityHeader("X-Stainless-Runtime", "node")
	identityHeader("X-Stainless-Lang", "js")

	pkgVersion := input.PackageVersion
	if pkgVersion == "" {
		pkgVersion = DefaultHeaders["X-Stainless-Package-Version"]
	}
	runtimeVersion := input.RuntimeVersion
	if runtimeVersion == "" {
		runtimeVersion = DefaultHeaders["X-Stainless-Runtime-Version"]
	}
	stainlessOS := input.StainlessOS
	if stainlessOS == "" {
		stainlessOS = DefaultHeaders["X-Stainless-OS"]
	}
	stainlessArch := input.StainlessArch
	if stainlessArch == "" {
		stainlessArch = DefaultHeaders["X-Stainless-Arch"]
	}
	if input.ConfirmedClaudeCode {
		identityHeader("X-Stainless-Package-Version", pkgVersion)
		identityHeader("X-Stainless-Runtime-Version", runtimeVersion)
		identityHeader("X-Stainless-OS", stainlessOS)
		identityHeader("X-Stainless-Arch", stainlessArch)
	} else {
		claudeCloakSetHeader(h, "X-Stainless-Package-Version", pkgVersion)
		claudeCloakSetHeader(h, "X-Stainless-Runtime-Version", runtimeVersion)
		claudeCloakSetHeader(h, "X-Stainless-OS", stainlessOS)
		claudeCloakSetHeader(h, "X-Stainless-Arch", stainlessArch)
	}

	if confirmedAsync := claudeCloakHeaderValue(incoming, "X-Stainless-Async"); input.ConfirmedClaudeCode && confirmedAsync == "async" {
		claudeCloakSetHeader(h, "X-Stainless-Async", "async")
	} else {
		claudeCloakDeleteHeader(h, "X-Stainless-Async")
	}

	if !countTokens {
		identityHeader("X-Stainless-Timeout", "600")
	} else if input.ConfirmedClaudeCode {
		if timeout := claudeCloakHeaderValue(incoming, "X-Stainless-Timeout"); timeout != "" {
			claudeCloakSetHeader(h, "X-Stainless-Timeout", timeout)
		} else {
			claudeCloakDeleteHeader(h, "X-Stainless-Timeout")
		}
	} else {
		claudeCloakDeleteHeader(h, "X-Stainless-Timeout")
	}

	if claudeCloakHeaderValue(h, "User-Agent") == "" {
		ua := input.UserAgent
		if ua == "" {
			ua = "claude-cli/" + CLIVersion() + " (external, " + entrypoint + ")"
		}
		claudeCloakSetHeader(h, "User-Agent", ua)
	}

	if input.IncomingHeaders != nil {
		for _, hdr := range []string{
			"X-Claude-Code-Agent-Id",
			"X-Claude-Code-Parent-Agent-Id",
			"X-Claude-Remote-Container-Id",
			"X-Claude-Remote-Session-Id",
			"X-Client-App",
			"X-Anthropic-Additional-Protection",
		} {
			if val := claudeCloakHeaderValue(input.IncomingHeaders, hdr); val != "" {
				claudeCloakSetHeader(h, hdr, val)
			}
		}
	}

	hintHeaders := []string{
		"x-claude-1p-request-class",
		"x-claude-code-request-class",
		"x-claude-code-prompt-id",
		"x-claude-code-sandy-plover",
		"x-claude-code-agent-type",
		"x-claude-code-prev-tool-durations",
		"x-claude-code-compaction",
		"x-claude-code-context-compacted",
	}
	if input.ConfirmedClaudeCode {
		for _, hdr := range hintHeaders {
			if val := lookup(hdr); val != "" {
				claudeCloakSetHeader(h, hdr, val)
			}
		}
	} else {
		for _, hdr := range hintHeaders {
			claudeCloakDeleteHeader(h, hdr)
		}
	}

	if isFirstParty && !countTokens && !helperProfile && !input.Uncloak && !input.ExplicitNever && !isProbeOrHelper {
		if !isSubagent {
			if claudeCloakHeaderValue(h, "X-Claude-Code-Request-Class") == "" {
				claudeCloakSetHeader(h, "x-claude-code-request-class", "main")
			}
			if claudeCloakHeaderValue(h, "x-claude-1p-request-class") == "" {
				claudeCloakSetHeader(h, "x-claude-1p-request-class", "main")
			}
		}
		_, billingPromptID := ClaudeCloakExtractBillingTags(input.Body)
		if billingPromptID != "" {
			claudeCloakSetHeader(h, "x-claude-code-prompt-id", billingPromptID)
		} else if claudeCloakHeaderValue(h, "x-claude-code-prompt-id") == "" {
			promptID := input.PromptID
			if promptID == "" {
				promptID = uuid.NewString()
			}
			claudeCloakSetHeader(h, "x-claude-code-prompt-id", promptID)
		}
		if claudeCloakHeaderValue(h, "x-claude-code-sandy-plover") == "" {
			claudeCloakSetHeader(h, "x-claude-code-sandy-plover", "[]")
		}
	}

	if !input.PreserveCallerTransport {
		applyTransport := func() {
			if helperProfile {
				identityHeader("Accept", "application/json")
				identityHeader("Accept-Encoding", "gzip, deflate, br, zstd")
				return
			}
			if input.IsStream && !isFirstParty {
				claudeCloakSetHeader(h, "Accept", "text/event-stream")
				claudeCloakSetHeader(h, "Accept-Encoding", "identity")
				return
			}
			identityHeader("Accept", "application/json")
			identityHeader("Accept-Encoding", "gzip, deflate, br, zstd")
		}
		applyTransport()
	}

	if isFirstParty || (helperProfile && claudeCloakHeaderValue(incoming, "x-client-request-id") != "") {
		fallbackID := input.ClientRequestID
		if fallbackID == "" {
			fallbackID = uuid.NewString()
		}
		identityHeader("x-client-request-id", fallbackID)
	}

	outboundUA := claudeCloakHeaderValue(h, "User-Agent")
	if outboundUA == "" {
		outboundUA = input.UserAgent
	}
	if patch, ok := ClaudeCloakVersion21Patch(outboundUA); !ok || patch < 345 {
		claudeCloakDeleteHeader(h, "x-claude-1p-request-class")
	}

	if input.BetaHeader != "" {
		claudeCloakSetHeader(h, "anthropic-beta", input.BetaHeader)
	}
	if input.ApplyWireCasing {
		ApplyClaudeCloakWireHeaderCasing(h)
	}
}

// ApplyClaudeCloakWireHeaderCasing rewrites canonical keys in h to official
// wire casing by direct map key assignment. Run immediately before transport
// serialization because Header.Get canonicalizes lookup names.
func ApplyClaudeCloakWireHeaderCasing(h http.Header) {
	if h == nil {
		return
	}
	for canonical, wire := range ClaudeCloakHeaderWireCasing {
		values, ok := h[canonical]
		if !ok {
			continue
		}
		delete(h, canonical)
		h[wire] = values
	}
}

// ClaudeCloakUserAgentWithEntrypoint replaces the entrypoint segment of a
// claude-cli User-Agent. Empty entrypoint or non-CLI User-Agent returns input.
func ClaudeCloakUserAgentWithEntrypoint(userAgent, entrypoint string) string {
	entrypoint = strings.TrimSpace(entrypoint)
	if entrypoint == "" {
		return userAgent
	}
	trimmed := strings.TrimSpace(userAgent)
	prefix, comment, ok := strings.Cut(trimmed, "(")
	if !ok || !strings.HasSuffix(comment, ")") {
		return userAgent
	}
	comment = strings.TrimSuffix(comment, ")")
	fields := strings.Split(comment, ",")
	if len(fields) < 2 || !strings.EqualFold(strings.TrimSpace(fields[0]), "external") {
		return userAgent
	}
	fields[1] = " " + entrypoint
	return prefix + "(" + strings.Join(fields, ",") + ")"
}

// ClaudeCloakPreserveEntrypointUserAgent aligns profileUA onto baselineUA's
// software version while preserving the caller's entrypoint and agent-sdk
// field per 1fb379b7f7 normalizeClaudeDeviceProfile. Invalid User-Agent input
// falls back to baselineUA.
func ClaudeCloakPreserveEntrypointUserAgent(profileUA, baselineUA string) string {
	base, okBase := claudeCloakParseUserAgent(baselineUA)
	prof, okProf := claudeCloakParseUserAgent(profileUA)
	if !okBase || !okProf {
		return baselineUA
	}
	ua := base.profileUA
	if prof.entrypoint != "" && prof.entrypoint != base.entrypoint {
		ua = ClaudeCloakUserAgentWithEntrypoint(ua, prof.entrypoint)
	}
	if prof.agentSDKVersion != "" && base.agentSDKVersion == "" {
		ua = strings.TrimSuffix(ua, ")") + ",agent-sdk/" + prof.agentSDKVersion + ")"
	}
	return ua
}

// ClaudeCloakVersion21Patch parses a claude-cli User-Agent and returns its
// patch number only when the release line is 2.1. ok is false otherwise.
func ClaudeCloakVersion21Patch(userAgent string) (int, bool) {
	parsed, ok := claudeCloakParseUserAgent(userAgent)
	if !ok {
		return 0, false
	}
	parts := strings.Split(parsed.version, ".")
	if len(parts) != 3 || parts[0] != "2" || parts[1] != "1" {
		return 0, false
	}
	patch, err := strconv.Atoi(parts[2])
	if err != nil {
		return 0, false
	}
	return patch, true
}

// ClaudeCloakSDKVersionsForBaseline returns the measured @anthropic-ai/sdk
// package version and Node runtime version paired with a Claude Code baseline
// by df7e04ea28, 779bf317e0, b4e7dbd2c9, and 1fb379b7f7. Unknown versions
// return ok=false so callers keep their runtime-synced defaults.
func ClaudeCloakSDKVersionsForBaseline(cliVersion string) (pkgVersion, runtimeVersion string, ok bool) {
	v := strings.TrimSpace(cliVersion)
	if strings.HasPrefix(v, "claude-cli/") {
		if parsed, valid := claudeCloakParseUserAgent(v); valid {
			v = parsed.version
		}
	}
	switch v {
	case "2.1.258", "2.1.280":
		return "0.112.1", "v26.3.0", true
	case "2.1.321", "2.1.351":
		return "0.128.0", "v26.12.1", true
	default:
		return "", "", false
	}
}

// ClaudeCloakMeasuredHelperBetaShape matches the exact measured Haiku helper
// beta sequences (the six 2.1.220 profiles plus the 2.1.280 title-helper
// profile from f7c738dad3) and returns minimal, structured, or "".
func ClaudeCloakMeasuredHelperBetaShape(betaHeader string) string {
	return claudeCloakMeasuredHelperBetaShapes[strings.Join(claudeCloakCleanTokens(betaHeader), ",")]
}

// ClaudeCloakMatchesMeasuredHelperTransport checks the 2.1.258 native helper
// transport headers from 280b96acea: full compression set, no X-Stainless-Async,
// and an absent or valid UUID x-client-request-id. Version baseline equality
// stays with the caller's device-profile check.
func ClaudeCloakMatchesMeasuredHelperTransport(h http.Header) bool {
	expected := map[string]string{
		"Accept":                  "application/json",
		"Content-Type":            "application/json",
		"X-Stainless-Lang":        "js",
		"X-Stainless-Runtime":     "node",
		"X-Stainless-Retry-Count": "0",
		"X-Stainless-Timeout":     "600",
		"Anthropic-Version":       "2023-06-01",
		"Anthropic-Dangerous-Direct-Browser-Access": "true",
	}
	for name, want := range expected {
		if claudeCloakHeaderValue(h, name) != want {
			return false
		}
	}
	for _, name := range []string{
		"X-Stainless-Package-Version",
		"X-Stainless-Runtime-Version",
		"X-Stainless-OS",
		"X-Stainless-Arch",
	} {
		if claudeCloakHeaderValue(h, name) == "" {
			return false
		}
	}
	if claudeCloakHeaderValue(h, "X-Stainless-Async") != "" {
		return false
	}
	if claudeCloakHeaderValue(h, "Accept-Encoding") != "gzip, deflate, br, zstd" {
		return false
	}
	if requestID := claudeCloakHeaderValue(h, "X-Client-Request-Id"); requestID != "" {
		if _, err := uuid.Parse(requestID); err != nil {
			return false
		}
	}
	return true
}

func claudeCloakParseUserAgent(userAgent string) (claudeCloakUserAgentParts, bool) {
	for _, r := range userAgent {
		if (r < ' ' && r != '\t') || r == '\x7f' {
			return claudeCloakUserAgentParts{}, false
		}
	}
	ua := strings.TrimSpace(userAgent)
	prefix, comment, ok := strings.Cut(ua, "(")
	if !ok || !strings.HasSuffix(comment, ")") || prefix == strings.TrimSpace(prefix) {
		return claudeCloakUserAgentParts{}, false
	}
	product := strings.TrimSpace(prefix)
	version, okVer := strings.CutPrefix(product, "claude-cli/")
	if !okVer || !claudeCloakSemverPattern.MatchString(version) {
		return claudeCloakUserAgentParts{}, false
	}
	comment = strings.TrimSuffix(comment, ")")
	if strings.ContainsAny(comment, "()") {
		return claudeCloakUserAgentParts{}, false
	}
	fields := strings.Split(comment, ",")
	if len(fields) < 2 || !strings.EqualFold(fields[0], "external") {
		return claudeCloakUserAgentParts{}, false
	}
	entrypoint := strings.ToLower(strings.TrimSpace(fields[1]))
	if entrypoint == "" {
		return claudeCloakUserAgentParts{}, false
	}
	parsed := claudeCloakUserAgentParts{version: version, entrypoint: entrypoint}
	stableFields := []string{fields[0], fields[1]}
	seen := make(map[string]struct{}, len(fields))
	for _, field := range fields[2:] {
		name, value, okField := strings.Cut(strings.TrimSpace(field), "/")
		if !okField || !claudeCloakValidUAFieldName(name) || strings.TrimSpace(value) == "" {
			return claudeCloakUserAgentParts{}, false
		}
		name = strings.ToLower(name)
		if _, dup := seen[name]; dup {
			return claudeCloakUserAgentParts{}, false
		}
		seen[name] = struct{}{}
		if name == "agent-sdk" {
			if !claudeCloakSemverPattern.MatchString(value) {
				return claudeCloakUserAgentParts{}, false
			}
			parsed.agentSDKVersion = value
			stableFields = append(stableFields, field)
		}
	}
	if len(stableFields) == len(fields) {
		parsed.profileUA = ua
	} else {
		parsed.profileUA = prefix + "(" + strings.Join(stableFields, ",") + ")"
	}
	return parsed, true
}

func claudeCloakValidUAFieldName(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			strings.ContainsRune("!#$%&'*+-.^_`|~", r) {
			continue
		}
		return false
	}
	return true
}

func claudeCloakHeaderValues(h http.Header, name string) []string {
	if h == nil {
		return nil
	}
	if vals := h[name]; len(vals) > 0 {
		return vals
	}
	keys := make([]string, 0, 2)
	for key := range h {
		if strings.EqualFold(key, name) {
			keys = append(keys, key)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	sort.Strings(keys)
	var values []string
	for _, key := range keys {
		values = append(values, h[key]...)
	}
	return values
}

func claudeCloakHeaderValue(h http.Header, name string) string {
	vals := claudeCloakHeaderValues(h, name)
	if len(vals) == 0 {
		return ""
	}
	return vals[0]
}

func claudeCloakSetHeader(h http.Header, name, value string) {
	claudeCloakDeleteHeader(h, name)
	h[name] = []string{value}
}

func claudeCloakDeleteHeader(h http.Header, name string) {
	if h == nil {
		return
	}
	for key := range h {
		if strings.EqualFold(key, name) {
			delete(h, key)
		}
	}
}
