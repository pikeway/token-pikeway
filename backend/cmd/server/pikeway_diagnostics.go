package main

import "github.com/TokenFlux/TokenRouter/internal/infra/telemetry"

// pikeway_diagnostics.go carries release metadata into outbound diagnostics.

func pikewayConfigureDiagnostics() {
	telemetry.SetPikewayOutboundBuild(Version, Commit)
}
