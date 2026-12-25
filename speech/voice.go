// Package speech holds a call over audio: the caller's audio goes to a recognizer and its words to the session, and what the
// agent says comes back as sound.
package speech

import (
	"bytes"
	"context"
	"errors"
	"io"

	"github.com/fonoster/answr/internal/audio"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/spec"
)

// Clips are the recordings of a bundle. The audio is PCM, 16-bit little-endian mono.
type Clips interface {
	// Clip gives a recording by its spec.ClipID, in samples per second. It says no when there is none at that rate.
	Clip(id string, rate int) (pcm []byte, ok bool)
}

// Recordings are the Clips of a spec.Bundle.
type Recordings map[string][]byte

// Clip decodes a recording, at any rate.
func (r Recordings) Clip(id string, rate int) ([]byte, bool) {
	clip, ok := r[id]
	if !ok {
		return nil, false
	}
	return audio.DecodeClip(clip, rate), true
}

// Voice says what the agent says: with a recording when there is one, else live.
type Voice struct {
	Name     string // of the recordings, as provider/model
	Clips    Clips  // nil for none
	TTS      providers.TTS
	Speaker  string // the voice that TTS is asked for
	Language string
	Rate     int // samples per second
}

const chunkMs = 100

// piece is a part of what the agent says.
type piece struct {
	sentence int
	pcm      []byte
	recorded bool
	done     bool // the sentence has no more
	err      error
}

// say sends the sound of each text, as fast as it comes, and then closes out. It stops at the first error, or when ctx ends.
func (v Voice) say(ctx context.Context, texts []string, out chan<- piece) {
	defer close(out)
	send := func(p piece) bool {
		select {
		case out <- p:
			return true
		case <-ctx.Done():
			return false
		}
	}
	for i, text := range texts {
		pcm, recorded, err := v.open(ctx, text)
		if err != nil {
			send(piece{sentence: i, err: err})
			return
		}
		for done := false; !done; {
			chunk := make([]byte, 2*max(1, v.Rate*chunkMs/1000))
			n, err := io.ReadFull(pcm, chunk)
			done = err == io.EOF || err == io.ErrUnexpectedEOF
			if err != nil && !done {
				pcm.Close()
				send(piece{sentence: i, err: err})
				return
			}
			if !send(piece{sentence: i, pcm: chunk[:n/2*2], recorded: recorded, done: done}) {
				pcm.Close()
				return
			}
		}
		pcm.Close()
	}
}

func (v Voice) open(ctx context.Context, text string) (pcm io.ReadCloser, recorded bool, err error) {
	if v.Clips != nil {
		if clip, ok := v.Clips.Clip(spec.ClipID(v.Name, text), v.Rate); ok {
			return io.NopCloser(bytes.NewReader(clip)), true, nil
		}
	}
	if v.TTS == nil {
		return nil, false, errors.New("a sentence has no recording, and there is no voice to say it")
	}
	pcm, err = v.TTS.Speak(ctx, providers.Speech{Text: text, Voice: v.Speaker, Language: v.Language, Rate: v.Rate})
	return pcm, false, err
}
