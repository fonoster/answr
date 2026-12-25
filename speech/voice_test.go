package speech

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fonoster/answr/providers"
)

// slowVoice takes a second to begin a sentence, and hangs at one. It counts the sounds that nobody closed.
type slowVoice struct {
	mu    *sync.Mutex
	asked []string
	open  int
	mute  string // never begins
	stuck string // begins, and never goes on
}

func (v *slowVoice) Speak(ctx context.Context, s providers.Speech) (io.ReadCloser, error) {
	v.mu.Lock()
	v.asked = append(v.asked, s.Text)
	v.mu.Unlock()
	begins := time.After(time.Second)
	if s.Text == v.mute {
		begins = nil
	}
	select {
	case <-begins:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.open++
	return &slowSound{Reader: strings.NewReader(strings.Repeat("x", 3200)), ctx: ctx, voice: v, hangs: s.Text == v.stuck}, nil
}

type slowSound struct {
	io.Reader
	ctx   context.Context
	voice *slowVoice
	hangs bool
}

func (s *slowSound) Read(p []byte) (int, error) {
	if s.hangs {
		<-s.ctx.Done()
		return 0, s.ctx.Err()
	}
	return s.Reader.Read(p)
}

func (s *slowSound) Close() error {
	s.voice.mu.Lock()
	defer s.voice.mu.Unlock()
	s.voice.open--
	return nil
}

// TestVoice plays three sentences to a client that takes 3 s for each part. synctest fails when a goroutine is left behind.
func TestVoice(t *testing.T) {
	one, two, three := sentence{text: "one"}, sentence{text: "two"}, sentence{text: "three"}
	for name, c := range map[string]struct {
		voice slowVoice
		stop  time.Duration // the caller interrupts
		asked []string
		done  int // sentences that played to the end
		err   error
		gaps  []time.Duration // the wait for each sentence, from the end of the one before
	}{
		"to the end":                   {asked: []string{"one", "two", "three"}, done: 3, gaps: []time.Duration{time.Second, 0, 0}},
		"interrupted in a sentence":    {stop: 2 * time.Second, asked: []string{"one", "two"}, gaps: []time.Duration{time.Second}},
		"interrupted before any sound": {stop: time.Second / 2, asked: []string{"one", "two"}},
		"interrupted, the next hangs":  {voice: slowVoice{mute: "two"}, stop: 2 * time.Second, asked: []string{"one", "two"}, gaps: []time.Duration{time.Second}},
		"the second never begins":      {voice: slowVoice{mute: "two"}, asked: []string{"one", "two", "three"}, done: 1, err: errSlow, gaps: []time.Duration{time.Second}},
		"the second never goes on":     {voice: slowVoice{stuck: "two"}, asked: []string{"one", "two", "three"}, done: 1, err: errSlow, gaps: []time.Duration{time.Second}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				voice := c.voice
				voice.mu = new(sync.Mutex)
				ctx, cancel := context.WithCancel(t.Context())
				if c.stop > 0 {
					time.AfterFunc(c.stop, cancel)
				}
				out := make(chan piece)
				go Voice{TTS: &voice, Rate: 8000}.say(ctx, []sentence{one, two, three}, 0, out)
				var err error
				var gaps []time.Duration
				done, from, begins := 0, time.Now(), true
				for p := range out {
					if err = p.err; err != nil {
						break
					}
					if begins {
						gaps, begins = append(gaps, time.Since(from)), false
					}
					time.Sleep(3 * time.Second)
					if p.done {
						done++
						from, begins = time.Now(), true
					}
				}
				synctest.Wait()
				cancel()
				slices.Sort(voice.asked) // two of them are asked at the same time
				want := slices.Sorted(slices.Values(c.asked))
				if !slices.Equal(voice.asked, want) || done != c.done || !errors.Is(err, c.err) || !slices.Equal(gaps, c.gaps) {
					t.Errorf("asked for %q, played %d, waited %v, %v", voice.asked, done, gaps, err)
				}
				if voice.open != 0 {
					t.Errorf("%d sounds are still open", voice.open)
				}
			})
		})
	}
}
