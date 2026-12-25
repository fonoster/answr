// Package deepgram speaks with Deepgram's Aura voices, and hears with its Flux models.
package deepgram

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"io"
	"mime"
	"net/url"
	"strconv"

	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/internal/speech"
	"github.com/fonoster/answr/providers/secret"
)

const (
	name    = "deepgram"
	address = "https://api.deepgram.com"
)

// Config is where Deepgram is, and the key.
type Config struct {
	BaseURL string // "" is Deepgram's own address
	Key     secret.Value
}

// TTS is a providers.TTS. Many requests can run at once.
type TTS struct{ api *speech.Provider }

var _ providers.TTS = (*TTS)(nil)

// NewTTS makes no request.
func NewTTS(c Config) (*TTS, error) {
	api, err := speech.New(name, cmp.Or(c.BaseURL, address), c.Key)
	if err != nil {
		return nil, err
	}
	return &TTS{api}, nil
}

// Speak says a text of up to 2,000 characters, which is Deepgram's limit. The voice is a model, such as aura-2-thalia-en,
// and has its own language, so the one in s isn't sent.
func (t *TTS) Speak(ctx context.Context, s providers.Speech) (io.ReadCloser, error) {
	if err := t.api.Check(s, 8000, 16000, 24000, 32000, 48000); err != nil {
		return nil, err
	}
	rate := strconv.Itoa(s.Rate)
	return t.api.Speak(ctx, s.Rate, speech.Request{
		Path: "v1/speak",
		// Without container=none, a WAV header would be played as noise.
		Query: url.Values{"model": {s.Voice}, "encoding": {"linear16"}, "container": {"none"}, "sample_rate": {rate}},
		Body: struct {
			Text string `json:"text"`
		}{s.Text},
		KeyHeader: "Authorization", Scheme: "Token ",
		RequestIDHeader: "dg-request-id",
		WrongAudio: func(contentType string) string {
			kind, params, _ := mime.ParseMediaType(contentType)
			if kind != "audio/l16" || params["rate"] != "" && params["rate"] != rate {
				return "the answer isn't audio in the format we asked for"
			}
			return ""
		},
		ReadFailure: readFailure,
	})
}

// readFailure reads both of the forms that Deepgram documents.
func readFailure(data []byte) (message, requestID string) {
	var body struct {
		ErrMsg    string `json:"err_msg"`
		Message   string `json:"message"`
		Details   string `json:"details"`
		RequestID string `json:"request_id"`
	}
	if json.Unmarshal(data, &body) != nil {
		return "", ""
	}
	message = cmp.Or(body.ErrMsg, body.Message)
	if body.Details != "" {
		message += " " + body.Details
	}
	return message, body.RequestID
}
