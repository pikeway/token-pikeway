package anthropic

import (
	"net/http"

	"github.com/TokenFlux/TokenRouter/internal/infra/telemetry"
)

// pikeway_header_sources.go labels observed header writers without changing values.

func pikewayTrackHeaderStage(req *http.Request, source string, force bool) func() {
	if req == nil || !telemetry.PikewayOutboundEnabled(req.Context()) {
		return func() {}
	}
	before := req.Header.Clone()
	return func() {
		telemetry.PikewayChangedHeaderSources(req, before, source)
		if force {
			telemetry.PikewayHeaderSources(req, source, "user-agent", "x-stainless-lang", "x-stainless-package-version", "x-stainless-os", "x-stainless-arch", "x-stainless-runtime", "x-stainless-runtime-version", "x-stainless-retry-count", "x-stainless-timeout", "accept")
		}
	}
}

func pikewayApplyFingerprint(req *http.Request, fp *Fingerprint, service *RequestFingerprint) {
	service.ApplyFingerprint(req, fp)
	fields := []struct{ name, value string }{
		{"user-agent", fp.UserAgent},
		{"x-stainless-lang", fp.StainlessLang},
		{"x-stainless-package-version", fp.StainlessPackageVersion},
		{"x-stainless-os", fp.StainlessOS},
		{"x-stainless-arch", fp.StainlessArch},
		{"x-stainless-runtime", fp.StainlessRuntime},
		{"x-stainless-runtime-version", fp.StainlessRuntimeVersion},
	}
	for _, field := range fields {
		if field.value != "" {
			telemetry.PikewayHeaderSources(req, "provider_fingerprint", field.name)
		}
	}
}

func pikewayApplyHeaderOverrides(req *http.Request, apply func(http.Header)) {
	done := pikewayTrackHeaderStage(req, "provider_override", false)
	apply(req.Header)
	done()
}
