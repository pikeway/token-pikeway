package audio

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// openai_speech_test.go checks OpenAI speech conversion and refusals.

// TestConvertOpenAISpeech converts supported bodies to the exact Grok wire
// shape and refuses requests whose result Grok TTS cannot provide.
func TestConvertOpenAISpeech(t *testing.T) {
	for _, tc := range []struct {
		name, body, want, message string // case label, client body, Grok body, refusal text
	}{
		{name: "sdk defaults", body: `{"model":"gpt-4o-mini-tts","input":" 你好 ","voice":"alloy","instructions":"calm"}`, want: `{"text":"你好","voice_id":"ara","language":"auto"}`},
		{name: "wav and speed", body: `{"model":"TTS-1","input":"hi","voice":"Onyx","response_format":"wav","speed":1.25}`, want: `{"text":"hi","voice_id":"leo","language":"auto","speed":1.25,"output_format":{"codec":"wav","sample_rate":24000}}`},
		{name: "custom voice keeps case", body: `{"input":"hi","voice":"Voice_Ab1","response_format":"mp3","stream_format":"audio"}`, want: `{"text":"hi","voice_id":"Voice_Ab1","language":"auto"}`},
		{name: "default voice", body: `{"input":"hi","response_format":"pcm"}`, want: `{"text":"hi","voice_id":"eve","language":"auto","output_format":{"codec":"pcm","sample_rate":24000}}`},
		{name: "missing input", body: `{"model":"tts-1","input":"  "}`, message: "input is required"},
		{name: "input type", body: `{"input":3}`, message: "input has an invalid type"},
		{name: "other model", body: `{"model":"gpt-5","input":"hi"}`, message: `model "gpt-5" is not supported for speech; use grok-tts`},
		{name: "other format", body: `{"input":"hi","response_format":"opus"}`, message: "response_format must be mp3, wav, or pcm"},
		{name: "sse", body: `{"input":"hi","stream_format":"sse"}`, message: "stream_format must be audio"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ConvertOpenAISpeech([]byte(tc.body))
			if tc.message != "" {
				require.EqualError(t, err, tc.message)
				return
			}
			require.NoError(t, err)
			require.JSONEq(t, tc.want, string(got))
		})
	}
}
