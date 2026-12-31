package app

import (
	"context"
	"errors"

	"github.com/TokenFlux/TokenRouter/internal/app/lifecycle"
	"github.com/TokenFlux/TokenRouter/internal/config"
	"github.com/TokenFlux/TokenRouter/internal/gateway/clientmeta"
	"github.com/TokenFlux/TokenRouter/internal/pikeway"
	"github.com/TokenFlux/TokenRouter/internal/settings"
	"github.com/TokenFlux/TokenRouter/internal/upstream/anthropic"
)

// pikeway_client_version.go binds official release metadata to immutable runtime version snapshots.
// Fetches reuse the configured release client and send only the public repository
// identifier, never provider credentials, prompts or local account information.

func providePikewayClientVersion(store *settings.Store, cfg *config.Config, manager *lifecycle.Manager) *pikeway.ClientVersionService {
	client := provideReleaseClient(cfg)
	startup := anthropic.CLIVersion()
	service := pikeway.NewClientVersionService(store, pikeway.ClientVersionOptions{
		Default: func() string { return startup }, Valid: anthropic.IsSupportedCLIVersion, Compare: clientmeta.CompareVersions,
		Latest: func(ctx context.Context) (pikeway.ClientRelease, error) {
			value, err := client.FetchLatestRelease(ctx, "anthropics/claude-code")
			if err != nil {
				return pikeway.ClientRelease{}, err
			}
			if value == nil {
				return pikeway.ClientRelease{}, errors.New("empty client release response")
			}
			return pikeway.ClientRelease{Tag: value.TagName, Draft: value.Draft, Prerelease: value.Prerelease}, nil
		},
		Recent: func(ctx context.Context) ([]pikeway.ClientRelease, error) {
			values, err := client.FetchRecentReleases(ctx, "anthropics/claude-code", 30)
			if err != nil {
				return nil, err
			}
			out := make([]pikeway.ClientRelease, 0, len(values))
			for _, v := range values {
				if v != nil {
					out = append(out, pikeway.ClientRelease{Tag: v.TagName, Draft: v.Draft, Prerelease: v.Prerelease})
				}
			}
			return out, nil
		},
	})
	manager.Register(lifecycle.Hook{
		Name: "PikewayClientVersion", StartOrder: 982, StopOrder: shutdownStageProducers,
		Start: func(ctx context.Context) error {
			if err := service.Start(ctx); err != nil {
				return err
			}
			anthropic.SetPikewayCLIVersionResolver(service.Version)
			return nil
		},
		Stop: func(ctx context.Context) error {
			err := service.Stop(ctx)
			anthropic.SetPikewayCLIVersionResolver(nil)
			return err
		},
	})
	return service
}
