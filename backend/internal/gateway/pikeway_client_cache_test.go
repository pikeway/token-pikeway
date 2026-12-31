package gateway

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	settingscore "github.com/TokenFlux/TokenRouter/internal/settings"
)

// pikeway_client_cache_test.go interleaves real runtime readers with settings publication.

type pikewayBlockedClientSettings struct {
	allowClaudeCodeSettingRepoStub
	started chan struct{}
	release chan struct{}
	value   string
	err     error
}

func (s *pikewayBlockedClientSettings) GetValue(context.Context, string) (string, error) {
	close(s.started)
	<-s.release
	return s.value, s.err
}

func TestPikewayClientRefreshCannotOverwritePublication(t *testing.T) {
	for _, key := range []string{SettingKeyAntigravityUserAgentVersion, SettingKeyOpenAICodexUserAgent, SettingKeyOpenAIAllowClaudeCodeCodexPlugin} {
		for _, expired := range []bool{false, true} {
			for _, readErr := range []error{nil, settingscore.ErrSettingNotFound, errors.New("storage unavailable")} {
				t.Run(key+"/"+readErrText(readErr)+map[bool]string{false: "/empty", true: "/expired"}[expired], func(t *testing.T) {
					repo := &pikewayBlockedClientSettings{started: make(chan struct{}), release: make(chan struct{}), value: "old-value", err: readErr}
					var release sync.Once
					t.Cleanup(func() { release.Do(func() { close(repo.release) }) })
					runtime := NewRuntimeSettings(repo, settingscore.ErrSettingNotFound, ClientSettingsOptions{
						NormalizeUserAgentVersion: strings.TrimSpace,
						DefaultUserAgentVersion:   func() string { return "default-version" },
					})
					if expired {
						runtime.antigravityUAVersionCache.Store(&cachedAntigravityUserAgentVersion{version: "expired"})
						runtime.openAICodexUACache.Store(&cachedOpenAICodexUserAgent{value: "expired"})
						runtime.openAIAllowCodexPluginCache.Store(&cachedOpenAIAllowCodexPlugin{value: false})
					}
					read := func() any {
						switch key {
						case SettingKeyAntigravityUserAgentVersion:
							return runtime.GetAntigravityUserAgentVersion(context.Background())
						case SettingKeyOpenAICodexUserAgent:
							return runtime.GetOpenAICodexUserAgent(context.Background())
						default:
							return runtime.IsOpenAIAllowClaudeCodeCodexPluginEnabled(context.Background())
						}
					}
					done := make(chan any, 1)
					go func() { done <- read() }()
					<-repo.started
					runtime.PublishClientUserAgents("saved-version", "saved-client/1.2.3")
					runtime.PublishCodexPlugin(true)
					var want any = true
					switch key {
					case SettingKeyAntigravityUserAgentVersion:
						want = "saved-version"
					case SettingKeyOpenAICodexUserAgent:
						want = "saved-client/1.2.3"
					}
					require.Equal(t, want, read())
					release.Do(func() { close(repo.release) })
					require.Equal(t, want, <-done, "the waiting caller must receive the saved snapshot")
					require.Equal(t, want, read(), "late success, missing, or error must not roll back publication")
				})
			}
		}
	}
}

func readErrText(err error) string {
	if err != nil {
		return err.Error()
	}
	return "success"
}
