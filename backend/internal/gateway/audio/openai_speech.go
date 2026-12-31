package audio

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// openai_speech.go converts OpenAI speech requests to the Grok TTS shape.
// The converted body then follows the ordinary TTS path, so selection,
// moderation and character billing see the same text on both routes.

const (
	// OpenAISpeechEndpoint names the OpenAI-compatible speech operation before
	// its body is converted.
	OpenAISpeechEndpoint = "audio/speech"

	defaultSpeechVoice = "eve"
	speechSampleRate   = 24000 // Hz; the rate OpenAI documents for PCM speech
)

var (
	// openAISpeechModels lists the model names that select Grok TTS. Grok has one
	// synthesis model, so another name is refused instead of being replaced.
	openAISpeechModels = map[string]struct{}{
		"": {}, "tts-1": {}, "tts-1-hd": {}, "gpt-4o-mini-tts": {},
		"grok-tts": {}, "grok-voice-tts-1.0": {},
	}

	// openAISpeechVoices maps OpenAI voice names to Grok voices. Other names pass
	// through, which keeps Grok and custom voice identifiers usable.
	openAISpeechVoices = map[string]string{
		"alloy":   "ara",
		"ash":     "orion",
		"ballad":  "luna",
		"coral":   "celeste",
		"echo":    "rex",
		"fable":   "sal",
		"onyx":    "leo",
		"nova":    "eve",
		"sage":    "iris",
		"shimmer": "aurora",
		"verse":   "lumen",
	}
)

// openAISpeechRequest holds the OpenAI fields that affect Grok synthesis.
type openAISpeechRequest struct {
	Model          string   `json:"model"`           // requested speech model
	Input          string   `json:"input"`           // text to synthesize
	Voice          string   `json:"voice"`           // OpenAI name or Grok voice identifier
	ResponseFormat string   `json:"response_format"` // requested audio container
	StreamFormat   string   `json:"stream_format"`   // audio bytes or SSE events
	Speed          *float64 `json:"speed"`           // optional playback rate
}

// grokSpeechRequest is the Grok TTS request body.
type grokSpeechRequest struct {
	Text         string            `json:"text"`                    // text to synthesize
	VoiceID      string            `json:"voice_id"`                // Grok voice identifier
	Language     string            `json:"language"`                // language selection
	Speed        *float64          `json:"speed,omitempty"`         // optional playback rate
	OutputFormat *grokSpeechFormat `json:"output_format,omitempty"` // absent for the MP3 default
}

// grokSpeechFormat selects a non-default Grok audio encoding.
type grokSpeechFormat struct {
	Codec      string `json:"codec"`       // audio codec name
	SampleRate int    `json:"sample_rate"` // samples per second
}

// ConvertOpenAISpeech converts an OpenAI speech body to a Grok TTS body. It
// returns a client-facing error for missing input and for models, audio
// formats or SSE output that Grok TTS cannot provide. The instructions field
// has no Grok equivalent and is dropped.
func ConvertOpenAISpeech(body []byte) ([]byte, error) {
	var request openAISpeechRequest
	if err := json.Unmarshal(body, &request); err != nil {
		if typeError, ok := errors.AsType[*json.UnmarshalTypeError](err); ok && typeError.Field != "" {
			return nil, fmt.Errorf("%s has an invalid type", typeError.Field)
		}
		return nil, errors.New("request body must be a JSON object")
	}
	if _, ok := openAISpeechModels[normalizedSpeechField(request.Model)]; !ok {
		return nil, fmt.Errorf("model %q is not supported for speech; use grok-tts", request.Model)
	}
	text := strings.TrimSpace(request.Input)
	if text == "" {
		return nil, errors.New("input is required")
	}
	if format := normalizedSpeechField(request.StreamFormat); format != "" && format != "audio" {
		return nil, errors.New("stream_format must be audio")
	}
	converted := grokSpeechRequest{Text: text, VoiceID: grokSpeechVoice(request.Voice), Language: "auto", Speed: request.Speed}
	switch codec := normalizedSpeechField(request.ResponseFormat); codec {
	case "", "mp3":
	case "wav", "pcm":
		converted.OutputFormat = &grokSpeechFormat{Codec: codec, SampleRate: speechSampleRate}
	default:
		return nil, errors.New("response_format must be mp3, wav, or pcm")
	}
	return json.Marshal(converted)
}

// grokSpeechVoice returns the Grok voice for an OpenAI name, the default for a
// blank name, and any other identifier trimmed but otherwise unchanged.
func grokSpeechVoice(voice string) string {
	voice = strings.TrimSpace(voice)
	if voice == "" {
		return defaultSpeechVoice
	}
	if mapped, ok := openAISpeechVoices[strings.ToLower(voice)]; ok {
		return mapped
	}
	return voice
}

func normalizedSpeechField(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}
