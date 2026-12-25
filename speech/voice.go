// Package speech holds a call over audio: the caller's audio goes to a recognizer and its words to the session, and what the
// agent says comes back as sound.
package speech

import (
	"bytes"
	"context"
	"errors"
	"io"
	"time"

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

// recordedOf is the first of some texts that has a recording, or "".
func (v Voice) recordedOf(texts []string) string {
	for _, text := range texts {
		if v.Clips == nil {
			break
		}
		if _, ok := v.Clips.Clip(spec.ClipID(v.Name, text), v.Rate); ok {
			return text
		}
	}
	return ""
}

// say sends the sound of the sentences from one on, as fast as it comes, and then closes out. It stops at the first error, or
// when ctx ends.
func (v Voice) say(ctx context.Context, sentences []sentence, from int, out chan<- piece) {
	defer close(out)
	var texts []string // before the reply grows
	for _, s := range sentences[from:] {
		texts = append(texts, s.text)
	}
	var next *sound
	defer func() {
		if next != nil {
			next.close()
		}
	}()
	for i, text := range texts {
		now := next
		if now == nil {
			now = v.ask(ctx, text)
		}
		if next = nil; i+1 < len(texts) {
			next = v.ask(ctx, texts[i+1]) // so that there is no gap before it
		}
		if !v.play(ctx, now, from+i, out) {
			return
		}
	}
}

// sound is a sentence that was asked for.
type sound struct {
	ctx      context.Context
	cancel   context.CancelCauseFunc
	limit    *time.Timer // for the voice to answer, and then for each part of the sound
	ready    chan struct{}
	pcm      io.ReadCloser // these are for after ready
	recorded bool
	err      error
}

func (v Voice) ask(ctx context.Context, text string) *sound {
	s := &sound{ready: make(chan struct{})}
	s.ctx, s.cancel = context.WithCancelCause(ctx)
	s.limit = time.AfterFunc(patience, func() { s.cancel(errSlow) })
	go func() {
		defer close(s.ready)
		s.pcm, s.recorded, s.err = v.open(s.ctx, text)
		s.limit.Stop() // it may wait for the sentence before it
	}()
	return s
}

func (s *sound) close() {
	s.cancel(nil)
	<-s.ready
	s.limit.Stop()
	if s.pcm != nil {
		s.pcm.Close()
	}
}

func (v Voice) play(ctx context.Context, s *sound, sentence int, out chan<- piece) bool {
	defer s.close()
	send := func(p piece) bool {
		if ctx.Err() != nil {
			return false // an error now is only that
		}
		if p.err != nil && context.Cause(s.ctx) == errSlow {
			p.err = errSlow
		}
		select {
		case out <- p:
			return p.err == nil
		case <-ctx.Done():
			return false
		}
	}
	<-s.ready
	if s.err != nil {
		return send(piece{sentence: sentence, err: s.err})
	}
	for {
		s.limit.Reset(patience)
		chunk := make([]byte, 2*max(1, v.Rate*chunkMs/1000))
		n, err := io.ReadFull(s.pcm, chunk)
		done := err == io.EOF || err == io.ErrUnexpectedEOF
		if err != nil && !done {
			return send(piece{sentence: sentence, err: err})
		}
		s.limit.Stop() // the client may take its time
		if !send(piece{sentence: sentence, pcm: chunk[:n/2*2], recorded: s.recorded, done: done}) {
			return false
		}
		if done {
			return true
		}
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
