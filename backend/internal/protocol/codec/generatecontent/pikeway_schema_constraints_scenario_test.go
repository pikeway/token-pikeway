package generatecontent

import (
	"encoding/json/jsontext"
	"strings"
	"testing"
)

// pikeway_schema_constraints_scenario_test.go covers schema.go and protocol/gemini constraint cleaning for both dialects.

func TestPikewaySchemaLiteralIntersections(t *testing.T) {
	for _, cleaner := range []struct {
		name  string
		clean func(jsontext.Value) (jsontext.Value, bool, error)
	}{{"gemini", CleanGeminiSchema}, {"antigravity", CleanAntigravitySchema}} {
		t.Run(cleaner.name, func(t *testing.T) {
			for _, source := range []string{
				`{"type":"string","const":"blue","enum":["blue","green"]}`,
				`{"const":"blue"}`,
			} {
				got, _, err := cleaner.clean(jsontext.Value(source))
				if err != nil || !strings.Contains(string(got), `"enum":["blue"]`) {
					t.Fatalf("intersection: %s, %v", got, err)
				}
			}
			for _, source := range []string{
				`{"const":"blue","enum":["green"]}`,
				`{"const":"blue","enum":[]}`,
				`{"type":"number","const":"blue"}`,
				`{"const":""}`,
				`{"type":"object","properties":{"color":{"const":"blue","enum":["green"]}}}`,
				`{"type":"array","prefixItems":[{"const":"blue","enum":["green"]}]}`,
			} {
				if got, _, err := cleaner.clean(jsontext.Value(source)); err == nil {
					t.Fatalf("constraint silently widened: %s => %s", source, got)
				}
			}
		})
	}
}
