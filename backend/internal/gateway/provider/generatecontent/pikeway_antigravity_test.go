package generatecontent

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/upstream/antigravity"
)

type userAgentOutput struct {
	Output
	ua string
}

func (o userAgentOutput) GetHeader(string) string { return o.ua }

func TestPikewayPatch(t *testing.T) {
	const search = `{"contents":[{"parts":[{"text":"golang"}]}],"labels":{"client":"antigravity-cli"}}`
	patched := func(ua string) string {
		a := &geminiExecutionAdapter{c: &attempt{Output: userAgentOutput{ua: ua}}}
		out, err := a.pikewayPatch([]byte(search), antigravity.InjectIdentityPatchToGeminiRequest)
		require.NoError(t, err)
		return string(out)
	}
	require.Equal(t, search, patched("antigravity/cli/1.6.4 (aidev_client; auth_method=gateway)"))
	require.Contains(t, patched("curl/8"), "You are Antigravity")
}

func TestPikewayWrapRequestID(t *testing.T) {
	wrapped, err := pikewayWrap("p", "m", []byte(`{"labels":{"request_id":"abc-0"}}`))
	require.NoError(t, err)
	require.Equal(t, "abc-0", gjson.GetBytes(wrapped, "requestId").String())
	wrapped, err = pikewayWrap("p", "m", []byte(`{}`))
	require.NoError(t, err)
	require.Regexp(t, `^agent-`, gjson.GetBytes(wrapped, "requestId").String())
}
