package fake

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/fonoster/answr/providers"
)

const confidence = 0.9

// STT is a recognizer that hears its script. Its time is the audio written, not the clock.
type STT struct {
	scripted[Heard]
	running context.Context
}

// Heard is a transcript that comes once AtMs of audio was written. Every stream hears the whole script.
type Heard struct {
	AtMs       int    `json:"atMs,omitzero"`
	Text       string `json:"text,omitzero"`
	Final      *bool  `json:"final,omitzero"`      // nil is true
	Language   string `json:"language,omitzero"`   // "" is the one asked for
	OnFinalize bool   `json:"onFinalize,omitzero"` // only on a Finalize after AtMs
	Words      []Word `json:"words,omitempty"`     // sent as they are, for the times
}

// Word is a word of a transcript, and when it was said.
type Word struct {
	Text       string  `json:"text"`
	Confidence float64 `json:"confidence,omitzero"` // 0 is 0.9
	StartMs    int     `json:"startMs,omitzero"`
	EndMs      int     `json:"endMs,omitzero"`
}

// Listen opens a stream.
func (s *STT) Listen(ctx context.Context, l providers.Listen) (providers.Stream, error) {
	ctx, cancel := whileRunning(ctx, s.running)
	b, err := s.arriveLocal(ctx, "stt", struct {
		Model    string `json:"model"`
		Language string `json:"language"`
		Rate     int    `json:"rate"`
	}(l))
	if err == nil && ctx.Err() != nil {
		err = ended(ctx, "stt")
	}
	if err == nil && l.Rate <= 0 {
		err = badRequest("stt", "the rate is missing")
	}
	if err != nil {
		cancel(nil)
		return nil, err
	}
	st := &stream{
		ctx: ctx, cancel: cancel, listen: l, delay: time.Duration(b.DelayMs) * time.Millisecond,
		wake: make(chan struct{}, 1), transcripts: make(chan providers.Transcript),
	}
	if b.FailNext != providers.KindTimeout {
		st.script = slices.Clone(b.Script)
		slices.SortStableFunc(st.script, func(a, b Heard) int { return cmp.Compare(a.AtMs, b.AtMs) })
	}
	go st.deliver()
	return st, nil
}

type stream struct {
	ctx         context.Context // the life of the stream
	cancel      context.CancelCauseFunc
	listen      providers.Listen
	delay       time.Duration
	wake        chan struct{}
	transcripts chan providers.Transcript

	mu      sync.Mutex
	written int     // bytes
	script  []Heard // what is still to be heard, by AtMs
	lastEnd int     // of the last final transcript
	due     []dueTranscript
}

type dueTranscript struct {
	providers.Transcript
	at time.Time
}

var errStreamClosed = errors.New("stt: the stream is closed")

func (s *stream) Write(pcm []byte) error {
	return s.hear(len(pcm), false)
}

func (s *stream) Finalize() error {
	return s.hear(0, true)
}

// hear counts the audio and queues every transcript that is due.
func (s *stream) hear(bytes int, finalize bool) error {
	if s.ctx.Err() != nil {
		return cmp.Or(s.Err(), errStreamClosed)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.written += bytes
	heardMs := s.written * 1000 / (2 * s.listen.Rate)
	s.script = slices.DeleteFunc(s.script, func(h Heard) bool {
		if h.AtMs > heardMs || h.OnFinalize && !finalize {
			return false
		}
		t := providers.Transcript{
			Text: h.Text, Final: h.Final == nil || *h.Final, Language: cmp.Or(h.Language, s.listen.Language),
			Confidence: confidence, StartMs: s.lastEnd, EndMs: h.AtMs, HeardMs: h.AtMs,
		}
		for _, w := range h.Words {
			w.Confidence = cmp.Or(w.Confidence, confidence)
			t.Words = append(t.Words, providers.Word(w))
		}
		if h.OnFinalize {
			t.EndMs, t.HeardMs = heardMs, heardMs
		}
		if t.Final {
			s.lastEnd = t.EndMs
		}
		s.due = append(s.due, dueTranscript{t, time.Now().Add(s.delay)})
		return true
	})
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return nil
}

// deliver sends the transcripts until the stream ends, so that Write never waits for a reader.
func (s *stream) deliver() {
	defer close(s.transcripts)
	for {
		s.mu.Lock()
		due := s.due
		s.due = nil
		s.mu.Unlock()
		for _, t := range due {
			if sleep(s.ctx, time.Until(t.at)) != nil {
				return
			}
			select {
			case s.transcripts <- t.Transcript:
			case <-s.ctx.Done():
				return
			}
		}
		select {
		case <-s.wake:
		case <-s.ctx.Done():
			return
		}
	}
}

func (s *stream) Transcripts() <-chan providers.Transcript { return s.transcripts }

func (s *stream) Err() error {
	if s.ctx.Err() == nil || context.Cause(s.ctx) == errStreamClosed {
		return nil
	}
	return ended(s.ctx, "stt")
}

func (s *stream) Close() error {
	s.cancel(errStreamClosed)
	return nil
}
