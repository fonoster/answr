// Package elevenlabs speaks with the voices of ElevenLabs, and hears with its realtime models.
package elevenlabs

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/url"
	"regexp"
	"strings"

	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/internal/speech"
	"github.com/fonoster/answr/providers/secret"
)

const (
	name    = "elevenlabs"
	address = "https://api.elevenlabs.io"
)

var voiceID = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// Config is where ElevenLabs is, the key, and the model that speaks. Any voice can speak with any model.
type Config struct {
	Model   string // of TTS, such as eleven_v4_turbo or eleven_flash_v2_5
	BaseURL string // "" is ElevenLabs' own address
	Key     secret.Value
}

// TTS is a providers.TTS. Many requests can run at once.
type TTS struct {
	model string
	api   *speech.Provider
}

var _ providers.TTS = (*TTS)(nil)

// NewTTS makes no request.
func NewTTS(c Config) (*TTS, error) {
	if c.Model == "" {
		return nil, errors.New(`provider "elevenlabs": the model is missing`)
	}
	api, err := speech.New(name, cmp.Or(c.BaseURL, address), c.Key)
	if err != nil {
		return nil, err
	}
	return &TTS{c.Model, api}, nil
}

// Speak says a text. The voice is its ID at ElevenLabs. How long a text may be depends on the model.
func (t *TTS) Speak(ctx context.Context, s providers.Speech) (io.ReadCloser, error) {
	if err := t.api.Check(s, 8000, 16000, 22050, 24000, 32000, 44100, 48000); err != nil {
		return nil, err
	}
	if !voiceID.MatchString(s.Voice) { // it goes in the path
		return nil, t.api.BadRequest("the voice isn't an ID of ElevenLabs")
	}
	language := ""
	if !strings.Contains(t.model, "multilingual_v2") { // which takes no language
		language, _, _ = strings.Cut(s.Language, "-") // "es-MX" is "es" here
	}
	return t.api.Speak(ctx, s.Rate, speech.Request{
		Path:  "v1/text-to-speech/" + s.Voice + "/stream",
		Query: url.Values{"output_format": {fmt.Sprintf("pcm_%d", s.Rate)}},
		Body: struct {
			Text     string `json:"text"`
			Model    string `json:"model_id"`
			Language string `json:"language_code,omitzero"`
		}{s.Text, t.model, language},
		KeyHeader:       "xi-api-key",
		RequestIDHeader: "request-id",
		WrongAudio: func(contentType string) string {
			// The docs don't say which type PCM has, so this only finds what is surely something else.
			kind, _, _ := mime.ParseMediaType(contentType)
			if strings.HasPrefix(kind, "text/") || kind == "application/json" {
				return "the answer isn't audio"
			}
			return ""
		},
		ReadFailure: readFailure,
	})
}

// readFailure reads an error, whose detail is an object, or a list when the request doesn't fit the API's schema.
func readFailure(data []byte) (message, requestID string) {
	var body struct {
		Detail jsontext.Value `json:"detail"`
	}
	if json.Unmarshal(data, &body) != nil {
		return "", ""
	}
	var detail struct {
		Message   string `json:"message"`
		RequestID string `json:"request_id"`
	}
	if json.Unmarshal(body.Detail, &detail) == nil {
		return detail.Message, detail.RequestID
	}
	var list []struct {
		Message string `json:"msg"`
	}
	if json.Unmarshal(body.Detail, &list) == nil && len(list) > 0 {
		return list[0].Message, ""
	}
	return "", ""
}
