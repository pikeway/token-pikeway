package telemetry

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNormalizeSessionResolution(t *testing.T) {
	long := strings.Repeat("x", maxSessionResolutionBytes+1)
	for name, test := range map[string]struct{ in, want *SessionResolution }{
		"nil":            {nil, nil},
		"empty":          {&SessionResolution{Declared: true}, nil},
		"declared":       {&SessionResolution{Source: " X-Session-Id ", Declared: true, Selection: "sticky"}, &SessionResolution{Source: "X-Session-Id", Declared: true, Selection: "sticky"}},
		"only selection": {&SessionResolution{Selection: "no_session"}, &SessionResolution{Selection: "no_session"}},
		"unknown label":  {&SessionResolution{Source: long, Declared: true, Selection: "new"}, &SessionResolution{Selection: "new"}},
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, test.want, NormalizeSessionResolution(test.in))
		})
	}
}
