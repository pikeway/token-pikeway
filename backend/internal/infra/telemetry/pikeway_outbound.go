package telemetry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"reflect"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
)

// pikeway_outbound.go retains bounded, allowlisted HTTP dispatch diagnostics.
// Headers are sampled before the underlying transport, never as wire bytes.

const (
	pikewayOutboundLimit = 32
	pikewayHeaderLimit   = 512
)

var (
	pikewayBuildOverride   atomic.Pointer[PikewayBuildIdentity]
	pikewayCredentialValue = regexp.MustCompile(`(?i)(bearer\s+\S+|sk-(?:ant-|proj-|svcacct-)?[a-z0-9_-]{12,}|AIza[a-z0-9_-]{30,}|(?:access_token|refresh_token|api[_-]?key|authorization|cookie|password|secret)\s*[:=]\s*[^\s,;]+)`)

	pikewayDiagnosticHeaders = map[string]bool{
		"user-agent": true, "x-stainless-lang": true, "x-stainless-package-version": true,
		"x-stainless-os": true, "x-stainless-arch": true, "x-stainless-runtime": true,
		"x-stainless-runtime-version": true, "x-stainless-retry-count": true,
		"x-stainless-timeout": true, "x-stainless-helper-method": true,
		"content-type": true, "content-encoding": true, "accept": true,
		"accept-encoding": true, "anthropic-version": true,
	}
)

type (
	PikewayBuildIdentity struct {
		Revision string `json:"revision"`
		Modified bool   `json:"modified"`
		Version  string `json:"version,omitempty"`
	}

	PikewayOutboundAttempt struct {
		Number         int                       `json:"number"`
		StartedAt      time.Time                 `json:"started_at"`
		ProviderID     int64                     `json:"provider_id"`
		Method         string                    `json:"method"`
		Scheme         string                    `json:"scheme"`
		Operation      string                    `json:"operation"`
		Stage          string                    `json:"stage"`
		Build          PikewayBuildIdentity      `json:"build"`
		ConfigRevision string                    `json:"config_revision"`
		Transport      PikewayTransportSelection `json:"transport"`
		Headers        map[string][]string       `json:"headers"`
		Sources        map[string]string         `json:"sources"`
		Truncated      bool                      `json:"truncated,omitempty"`
		Status         int                       `json:"status,omitempty"`
		Protocol       string                    `json:"protocol,omitempty"`
		TLSVersion     uint16                    `json:"tls_version,omitempty"`
		ALPN           string                    `json:"alpn,omitempty"`
		Millis         int64                     `json:"ms"`
		Error          string                    `json:"error,omitempty"`
		Complete       bool                      `json:"complete"`
	}

	// PikewayTransportSelection describes effective options, not a measured fingerprint.
	PikewayTransportSelection struct {
		Mode           string `json:"mode"`
		TLSBackend     string `json:"tls_backend"`
		ProfileDigest  string `json:"profile_digest,omitempty"`
		ProxyScheme    string `json:"proxy_scheme,omitempty"`
		HTTP2          bool   `json:"http2"`
		DisableHTTP2   bool   `json:"disable_http2"`
		SettingsDigest string `json:"settings_digest"`
	}

	PikewayOutboundSnapshot struct {
		Schema     int                      `json:"schema"`
		Attempts   []PikewayOutboundAttempt `json:"attempts"`
		Dropped    int                      `json:"dropped"`
		Incomplete int                      `json:"incomplete"`
	}

	PikewayOutboundLog struct {
		mu       sync.Mutex
		attempts []PikewayOutboundAttempt
		count    int
		dropped  int
		sealed   bool
	}

	pikewayOutboundKey  struct{}
	pikewaySourcesKey   struct{}
	pikewayHeaderSource struct {
		values []string
		source string
	}
)

// NewPikewayOutboundLog allocates diagnostics only for an enabled request log.
func NewPikewayOutboundLog() *PikewayOutboundLog { return &PikewayOutboundLog{} }

func WithPikewayOutboundLog(ctx context.Context, log *PikewayOutboundLog) context.Context {
	return context.WithValue(ctx, pikewayOutboundKey{}, log)
}

func PikewayOutboundEnabled(ctx context.Context) bool {
	l, _ := ctx.Value(pikewayOutboundKey{}).(*PikewayOutboundLog)
	return l != nil
}

// PikewayHeaderSources records only allowed fields actually written by a stage.
// A final value differing from this snapshot is reported as changed_after_source.
func PikewayHeaderSources(req *http.Request, source string, names ...string) {
	if req == nil || !PikewayOutboundEnabled(req.Context()) {
		return
	}
	old, _ := req.Context().Value(pikewaySourcesKey{}).(map[string]pikewayHeaderSource)
	next := make(map[string]pikewayHeaderSource, len(old)+len(names))
	for k, v := range old {
		next[k] = v
	}
	for _, name := range names {
		name = strings.ToLower(name)
		if !pikewayDiagnosticHeaders[name] {
			continue
		}
		values := pikewayHeaderValues(req.Header, name)
		if len(values) > 0 {
			next[name] = pikewayHeaderSource{values: pikewaySourceValues(values), source: source}
		}
	}
	*req = *req.WithContext(context.WithValue(req.Context(), pikewaySourcesKey{}, next))
}

// PikewayChangedHeaderSources marks observable changes; equal-value writes cannot
// be inferred and must be marked explicitly by the writer when known.
func PikewayChangedHeaderSources(req *http.Request, before http.Header, source string) {
	for name := range pikewayDiagnosticHeaders {
		if !slices.Equal(pikewayHeaderValues(before, name), pikewayHeaderValues(req.Header, name)) {
			PikewayHeaderSources(req, source, name)
		}
	}
}

// SetPikewayOutboundBuild supplies linker metadata while retaining VCS dirty state.
func SetPikewayOutboundBuild(version, revision string) {
	identity := PikewayOutboundBuild()
	identity.Version = version
	if revision != "" && revision != "unknown" {
		identity.Revision = revision
	}
	pikewayBuildOverride.Store(&identity)
}

func PikewayOutboundBuild() PikewayBuildIdentity {
	if override := pikewayBuildOverride.Load(); override != nil {
		return *override
	}
	out := PikewayBuildIdentity{Revision: "unknown"}
	if info, ok := debug.ReadBuildInfo(); ok {
		out.Version = info.Main.Version
		for _, setting := range info.Settings {
			switch setting.Key {
			case "vcs.revision":
				out.Revision = setting.Value
			case "vcs.modified":
				out.Modified = setting.Value == "true"
			}
		}
	}
	return out
}

// BeginPikewayOutbound counts RoundTrip calls, including redirects. Internal
// transport replays and WebSocket frames are not separately observable here.
// @project-doc docs/operations/upstream_transport_security.md#pikeway_outbound_diagnostics
func BeginPikewayOutbound(req *http.Request, providerID int64, selection PikewayTransportSelection) func(*http.Response, error) {
	l, _ := req.Context().Value(pikewayOutboundKey{}).(*PikewayOutboundLog)
	if l == nil {
		return func(*http.Response, error) {}
	}
	l.mu.Lock()
	if l.sealed {
		l.mu.Unlock()
		return func(*http.Response, error) {}
	}
	l.count++
	if len(l.attempts) >= pikewayOutboundLimit {
		l.dropped++
		l.mu.Unlock()
		return func(*http.Response, error) {}
	}
	a := PikewayOutboundAttempt{
		Number: l.count, StartedAt: time.Now(), ProviderID: providerID, Method: req.Method,
		Stage: "before_round_trip", Build: PikewayOutboundBuild(), Transport: selection,
		Headers: map[string][]string{}, Sources: map[string]string{},
	}
	if req.URL != nil {
		a.Scheme = req.URL.Scheme
		a.Operation = pikewayOutboundOperation(req.URL.Path)
	}
	sources, _ := req.Context().Value(pikewaySourcesKey{}).(map[string]pikewayHeaderSource)
	for name := range pikewayDiagnosticHeaders {
		values := pikewayHeaderValues(req.Header, name)
		if len(values) == 0 {
			continue
		}
		a.Sources[name] = "constructed_untracked"
		if origin, ok := sources[name]; ok {
			a.Sources[name] = "changed_after_source"
			if slices.Equal(origin.values, pikewaySourceValues(values)) {
				a.Sources[name] = origin.source
			}
		}
		if len(values) > 4 {
			values = values[:4]
			a.Truncated = true
		}
		for i, value := range values {
			if len(value) > pikewayHeaderLimit || strings.IndexFunc(value, unicode.IsControl) >= 0 || pikewayCredentialValue.MatchString(value) {
				values[i] = "[omitted: invalid or oversized]"
				a.Truncated = true
			}
		}
		a.Headers[name] = values
	}
	config, _ := json.Marshal(struct {
		Transport PikewayTransportSelection
		Headers   map[string][]string
		Sources   map[string]string
	}{selection, a.Headers, a.Sources})
	digest := sha256.Sum256(config)
	a.ConfigRevision = "effective-v1:" + hex.EncodeToString(digest[:])
	index := len(l.attempts)
	l.attempts = append(l.attempts, a)
	l.mu.Unlock()
	var once sync.Once
	return func(resp *http.Response, err error) {
		once.Do(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			if l.sealed {
				return
			}
			a := &l.attempts[index]
			a.Complete = true
			a.Millis = time.Since(a.StartedAt).Milliseconds()
			if resp != nil {
				a.Status = resp.StatusCode
				a.Protocol = resp.Proto
				if resp.TLS != nil {
					a.TLSVersion = resp.TLS.Version
					a.ALPN = resp.TLS.NegotiatedProtocol
				}
			}
			if err != nil {
				a.Error = pikewayOutboundError(err)
			}
		})
	}
}

// Seal detaches the immutable persistence snapshot. Late completions cannot race
// its writer; unfinished attempts remain explicitly incomplete.
func (l *PikewayOutboundLog) Seal() PikewayOutboundSnapshot {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sealed = true
	out := PikewayOutboundSnapshot{Schema: 1, Attempts: slices.Clone(l.attempts), Dropped: l.dropped}
	for _, a := range out.Attempts {
		if !a.Complete {
			out.Incomplete++
		}
	}
	return out
}

func pikewayOutboundOperation(path string) string {
	for _, suffix := range []string{"/messages/count_tokens", "/messages", "/responses/compact", "/responses", "/chat/completions", "/embeddings", ":streamGenerateContent", ":generateContent"} {
		if strings.HasSuffix(path, suffix) {
			return strings.TrimPrefix(suffix, "/")
		}
	}
	return "other"
}

// Source comparison retains digests rather than borrowed client field contents.
func pikewaySourceValues(values []string) []string {
	out := make([]string, len(values))
	for i, value := range values {
		digest := sha256.Sum256([]byte(value))
		out[i] = hex.EncodeToString(digest[:])
	}
	return out
}

func pikewayHeaderValues(h http.Header, name string) []string {
	var keys []string
	for k := range h {
		if strings.EqualFold(k, name) {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	var out []string
	for _, k := range keys {
		out = append(out, h[k]...)
	}
	return out
}

func pikewayOutboundError(err error) string {
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "deadline_exceeded"
	}
	var timeout net.Error
	if errors.As(err, &timeout) && timeout.Timeout() {
		return "timeout"
	}
	// Never retain err.Error(): it may contain a URL, credential or response body.
	if kind := reflect.TypeOf(err); kind != nil {
		return kind.String()
	}
	return "transport_error"
}
