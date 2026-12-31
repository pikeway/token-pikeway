package wirejson

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// json_span_scenario_test.go verifies span splicing, string encoding and escape probes
// against byte-for-byte and decoded-JSON reference oracles.

func TestApplySpanEditsAndEncodeJSONStringRaw(t *testing.T) {
	body := []byte(`{"a":1,"b":"x","c":[10,20,30],"big":18446744073709551615}`)
	root := ParseView(body)
	require.Equal(t, "18446744073709551615", root.Get("big").Raw)
	e1, ok := NewSpanEdit(root.Get("c.2"), `99`)
	require.True(t, ok)
	e2, ok := NewSpanEdit(root.Get("b"), EncodeJSONStringRaw("héllo<>&\"\\\n"))
	require.True(t, ok)
	e3, ok := NewSpanEdit(root.Get("a"), `42`)
	require.True(t, ok)
	out, applied := ApplySpanEdits(body, []SpanEdit{e1, e2, e3})
	require.True(t, applied)
	want := `{"a":42,"b":` + EncodeJSONStringRaw("héllo<>&\"\\\n") + `,"c":[10,20,99],"big":18446744073709551615}`
	require.Equal(t, want, string(out))

	for _, s := range []string{"", "plain", "a\"b\\c", "<>&'", "\u007f", "é中😀", "\n\t\r\x01", "\u2028"} {
		viaSJSON, err := sjson.Set(`{"k":null}`, "k", s)
		require.NoError(t, err)
		require.Equal(t, gjson.Get(viaSJSON, "k").Raw, EncodeJSONStringRaw(s))
	}

	_, applied = ApplySpanEdits(body, []SpanEdit{
		{start: 1, end: 6, originalRaw: string(body[1:6]), replacement: "x"},
		{start: 4, end: 10, originalRaw: string(body[4:10]), replacement: "y"},
	})
	require.False(t, applied)
	_, applied = ApplySpanEdits(body, []SpanEdit{{start: 1, end: 5, originalRaw: "mismatch"}})
	require.False(t, applied)
	same, applied := ApplySpanEdits(body, nil)
	require.True(t, applied)
	require.NotEmpty(t, same)
}

func TestMayEscapePlainASCIIKeywordOracle(t *testing.T) {
	require.True(t, MayEscapePlainASCII([]byte(`{"\u0063ache_control":"x"}`)))
	require.False(t, MayEscapePlainASCII([]byte(`{"text":"\\u0041"}`)))
	require.False(t, MayEscapePlainASCII([]byte(`{"text":"中文 😀 \n \u0001 < > & ' \" \\ \\u0041"}`)))
	require.True(t, MayEscapePlainASCII([]byte(`{"text":"\ud83d\u`)))

	pieces := []string{
		"c", "cache_control", "thinking", `\u0063`, `\u0061`, `\u0041`, `\u0031`, `1h`, `\u0031h`, `think`, `ng`,
		`\ud83d\ude00`, `😀`, `中`, `\u4e2d`, `\n`, `\u0009`, `\"`, `\\`, `\\u0063`, `<`, `>`, `&`, `'`, `\u003c`, `\u0026`, `\u0027`, `u`,
	}
	var sb strings.Builder
	for iter := range 3000 {
		sb.Reset()
		_, _ = sb.WriteString(`{"s":"`)
		for j := range 20 {
			_, _ = sb.WriteString(pieces[(iter*37+j*13+j*j)%len(pieces)])
		}
		_, _ = sb.WriteString(`","k":"cache_control"}`)
		body := []byte(sb.String())
		var decoded map[string]any
		dec := json.NewDecoder(bytes.NewReader(body))
		dec.UseNumber()
		if err := dec.Decode(&decoded); err != nil {
			continue
		}
		hidden := decodedMayContainKeyword(decoded, "cache_control") || decodedMayContainKeyword(decoded, "thinking")
		literalMiss := !bytes.Contains(body, []byte("cache_control")) && !bytes.Contains(body, []byte("thinking"))
		if hidden && literalMiss {
			require.True(t, MayEscapePlainASCII(body), string(body))
		}
	}
}

func decodedMayContainKeyword(v any, kw string) bool {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if strings.Contains(k, kw) || decodedMayContainKeyword(val, kw) {
				return true
			}
		}
	case []any:
		for _, item := range x {
			if decodedMayContainKeyword(item, kw) {
				return true
			}
		}
	case string:
		return strings.Contains(x, kw)
	}
	return false
}
