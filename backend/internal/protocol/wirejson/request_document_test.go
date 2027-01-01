package wirejson

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestMarshalRequestMatchesMarshal compares documents below, at, and above the
// chunk sizes with the one-buffer encoder.
func TestMarshalRequestMatchesMarshal(t *testing.T) {
	for _, size := range []int{0, 1, minDocumentChunk - 1, minDocumentChunk, 3 * maxDocumentChunk} {
		value := map[string]any{"b": strings.Repeat("a\"\xff", size), "a": []int{1, 2}, "<": nil}
		want, err := jsonv2.Marshal(value, jsonv2.Deterministic(true), jsontext.AllowInvalidUTF8(true))
		require.NoError(t, err)
		got, err := MarshalRequest(value)
		require.NoError(t, err)
		require.True(t, string(want) == string(got), "size %d", size)
	}
	_, err := MarshalRequest(func() {})
	require.Error(t, err)
}

// TestMarshalMatchesLegacyEncoder keeps forwarded bytes equal to encoding/json
// with HTML escaping off, for the values a decoded request can hold.
func TestMarshalMatchesLegacyEncoder(t *testing.T) {
	for _, value := range []any{
		nil, "", "<a&b>\u2028\xff\x01", json.Number("9007199254740993"), json.Number("1.50"), json.RawMessage(`{"b": 1, "a":[ ]}`),
		map[string]any{"z": []any{}, "a": map[string]any(nil), "n": []string(nil), "f": 1e21, "g": 1.0, "s": strings.Repeat("\"é", 1<<20)},
		struct {
			A string `json:"a,omitempty"`
			B []byte
		}{B: []byte("x")},
	} {
		var want bytes.Buffer
		enc := json.NewEncoder(&want)
		enc.SetEscapeHTML(false)
		require.NoError(t, enc.Encode(value))
		got, err := Marshal(value)
		require.NoError(t, err)
		require.True(t, strings.TrimSuffix(want.String(), "\n") == string(got), "%.80s", got)
	}
	for _, value := range []any{func() {}, json.Number("x"), json.RawMessage(`{`)} {
		_, err := Marshal(value)
		require.Error(t, err)
	}
}

// TestNewDecoderReadsInPlace checks that the decoder shares the source bytes,
// never writes to them, and never appends into their spare capacity.
func TestNewDecoderReadsInPlace(t *testing.T) {
	backing := []byte(`{"a":"x","b":[1, 2]}TAIL`)
	raw := backing[:len(backing)-len("TAIL")]
	dec := NewDecoder(raw)
	_, err := dec.ReadToken()
	require.NoError(t, err)
	_, err = dec.ReadToken()
	require.NoError(t, err)
	value, err := dec.ReadValue()
	require.NoError(t, err)
	require.Same(t, &raw[5], &value[0])
	for err == nil {
		_, err = dec.ReadToken()
	}
	require.Equal(t, `"x"`, string(value))
	require.Equal(t, `{"a":"x","b":[1, 2]}TAIL`, string(backing))
}

// TestOrderedObjectEncodeAllocatesOnce keeps a large rebuild at one buffer.
func TestOrderedObjectEncodeAllocatesOnce(t *testing.T) {
	object := OrderedObject{{Name: "input", Value: MarshalString(strings.Repeat("x", 1<<20))}}
	result := testing.Benchmark(func(b *testing.B) {
		for range b.N {
			_, _ = object.Encode()
		}
	})
	require.Less(t, result.AllocedBytesPerOp(), int64(3<<19))
}
