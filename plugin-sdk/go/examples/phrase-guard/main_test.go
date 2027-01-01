package main

import (
	"log/slog"
	"os"
	"testing"

	"github.com/TokenFlux/TokenRouter/plugin-sdk/go/manifest"
	"github.com/TokenFlux/TokenRouter/plugin-sdk/go/sdk"
)

// newGuard returns an initialized guard with the supplied phrase lists.
func newGuard(t *testing.T, config string) *guard {
	t.Helper()
	values, err := sdk.NewConfig([]byte(config))
	if err != nil {
		t.Fatal(err)
	}
	g := &guard{}
	if err := g.Init(t.Context(), &sdk.Env{Config: values, Logger: slog.New(slog.DiscardHandler)}); err != nil {
		t.Fatal(err)
	}
	return g
}

// TestManifestDeclaresImplementedHooks keeps the published declaration valid.
func TestManifestDeclaresImplementedHooks(t *testing.T) {
	data, err := os.ReadFile("plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	declared, err := manifest.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(declared.Backend.Hooks) != 3 {
		t.Fatalf("hooks: %v", declared.Backend.Hooks)
	}
	var _ sdk.RequestHook = (*guard)(nil)
	var _ sdk.ResponseHook = (*guard)(nil)
	var _ sdk.StreamHook = (*guard)(nil)
}

// TestGuardMasksOnlyConversationText keeps identifiers and numbers unchanged.
func TestGuardMasksOnlyConversationText(t *testing.T) {
	g := newGuard(t, `{"blocked":"launch code","masked":"alpha\n秘密"}`)
	document, err := decode([]byte(`{"id":"alpha","seed":12345678901234567890,"output":[{"content":[{"type":"alpha","text":"an alpha and 秘密"}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	rewrite(document, false, func(text string) string {
		texts = append(texts, text)
		return text
	})
	if len(texts) != 1 || texts[0] != "an alpha and 秘密" {
		t.Fatalf("conversation text: %q", texts)
	}
	if got := g.phrases("masked"); len(got) != 2 {
		t.Fatalf("phrases: %q", got)
	}
}
