package generatecontent

import (
	"fmt"
	"strings"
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

func TestPikewayIdentify(t *testing.T) {
	const a, b = "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"
	none := func(string) string { return "" }
	identify := func(request string, provider, key int64, header func(string) string) []byte {
		return pikewayIdentify([]byte(`{"requestId":"agent-1","request":`+request+`}`), provider, key, header, "f")
	}
	session := func(request string, provider, key int64, header func(string) string) string {
		return gjson.GetBytes(identify(request, provider, key, header), "request.sessionId").String()
	}
	told := func(id string) string {
		return `{"systemInstruction":{"parts":[{"text":"x"},{"text":"Conversation ID: ` + id + `"}]},"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`
	}
	first := session(told(a), 1, 1, none)
	require.Regexp(t, `^-?\d+$`, first)
	var sawPositive, sawNegative bool
	for i := range 256 {
		got := session(fmt.Sprintf(`{"labels":{"cascade_id":"conv-%d"}}`, i), 1, 1, none)
		require.Regexp(t, `^-?\d+$`, got)
		if strings.HasPrefix(got, "-") {
			sawNegative = true
		} else {
			sawPositive = true
		}
	}
	require.True(t, sawPositive && sawNegative, "session IDs span both signs of int64")
	require.Equal(t, first, session(`{"labels":{"cascade_id":"`+a+`"}}`, 1, 1, none), "both client modes agree")
	require.NotEqual(t, first, session(told(b), 1, 1, none), "same words, another conversation")
	require.NotEqual(t, first, session(told(a), 2, 1, none), "another account")
	require.NotEqual(t, first, session(told(a), 1, 2, none), "another key")

	const plain = `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`
	header := func(name string) string {
		if name == "session_id" {
			return "s1"
		}
		return ""
	}
	require.Equal(t, session(plain, 1, 1, none), session(plain, 1, 1, none))
	require.NotEqual(t, session(plain, 1, 1, none), session(plain, 1, 1, header))

	require.Equal(t, "abc-0", gjson.GetBytes(identify(`{"labels":{"request_id":"abc-0"}}`, 1, 1, none), "requestId").String())
	require.Equal(t, "agent-1", gjson.GetBytes(identify(plain, 1, 1, none), "requestId").String())
	raw := []byte(`{"contents":[]}`)
	require.Equal(t, raw, pikewayIdentify(raw, 1, 1, none, "f"), "not a v1internal body")
}
