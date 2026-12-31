package anthropic

import (
	"maps"
	"sync/atomic"
)

// pikeway_runtime_version.go reads immutable version snapshots without mutating startup defaults.
// A request builder performs final header/body synchronization after overrides;
// runtime publication only changes subsequent snapshot reads.

var pikewayCLIVersionResolver atomic.Pointer[pikewayVersionResolver]

type pikewayVersionResolver struct{ read func() string }

func SetPikewayCLIVersionResolver(read func() string) {
	if read == nil {
		pikewayCLIVersionResolver.Store(nil)
		return
	}
	pikewayCLIVersionResolver.Store(&pikewayVersionResolver{read: read})
}

func pikewayEffectiveCLIVersion() string {
	if resolver := pikewayCLIVersionResolver.Load(); resolver != nil {
		if version := resolver.read(); IsSupportedCLIVersion(version) {
			return version
		}
	}
	return resolvedCLIVersion
}

func pikewayDefaultHeaders() map[string]string {
	out := maps.Clone(DefaultHeaders)
	out["User-Agent"] = "claude-cli/" + CLIVersion() + " (external, cli)"
	return out
}

func pikewayDefaultFingerprint() Fingerprint {
	out := DefaultFingerprint
	out.UserAgent = "claude-cli/" + CLIVersion() + " (external, cli)"
	return out
}
