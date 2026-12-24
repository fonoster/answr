package fake

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"math"
	"unicode/utf8"

	"github.com/fonoster/answr/providers"
)

const (
	msPerCharacter = 60
	toneHz         = 440
	toneAmplitude  = 8000
)

// TTS is a voice that says everything as a tone of 60 ms for each character. It has no script.
type TTS struct {
	scripted[struct{}]
	running context.Context
}

// Speak returns the tone.
func (t *TTS) Speak(ctx context.Context, s providers.Speech) (io.ReadCloser, error) {
	ctx, cancel := whileRunning(ctx, t.running)
	defer cancel(nil)
	b, err := t.arriveLocal(ctx, "tts", struct {
		Text     string `json:"text"`
		Voice    string `json:"voice"`
		Language string `json:"language"`
		Rate     int    `json:"rate"`
	}(s))
	if err != nil {
		return nil, err
	}
	if b.wait(ctx) != nil {
		return nil, ended(ctx, "tts")
	}
	switch {
	case s.Text == "":
		return nil, badRequest("tts", "the text is empty")
	case s.Rate <= 0:
		return nil, badRequest("tts", "the rate is missing")
	}
	return io.NopCloser(bytes.NewReader(tone(utf8.RuneCountInString(s.Text)*msPerCharacter, s.Rate))), nil
}

func tone(ms, rate int) []byte {
	samples := ms * rate / 1000
	pcm := make([]byte, 0, samples*2)
	for i := range samples {
		sample := toneAmplitude * math.Sin(2*math.Pi*toneHz*float64(i)/float64(rate))
		pcm = binary.LittleEndian.AppendUint16(pcm, uint16(int16(sample)))
	}
	return pcm
}

func badRequest(provider, message string) error {
	return &providers.Error{Provider: provider, Kind: providers.KindBadRequest, Message: message}
}
