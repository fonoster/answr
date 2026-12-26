package compiler

import (
	"bytes"
	"context"
	"errors"
	"io"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/spec"
)

// sound says each text in as many samples as it has bytes.
type sound struct {
	texts []string
	pcm   []byte // instead, when it isn't nil
	err   error
}

func (s *sound) Speak(_ context.Context, sp providers.Speech) (io.ReadCloser, error) {
	s.texts = append(s.texts, sp.Text)
	if s.err != nil {
		return nil, s.err
	}
	pcm := make([]byte, 2*len(sp.Text))
	if s.pcm != nil {
		pcm = s.pcm
	}
	return io.NopCloser(bytes.NewReader(pcm)), nil
}

func TestCMP013_RecordsOnlyWhatChanged(t *testing.T) {
	graph, err := os.ReadFile(filepath.Join(dental, "graph.json"))
	if err != nil {
		t.Fatal(err)
	}
	const thalia, greeting = "deepgram/aura-2-thalia-en", "Dental. How can I help you?"
	dir := t.TempDir()
	record := func(voice string, graph []byte, tts providers.TTS) (*Voice, *Source, error) {
		s := &Source{Files: map[string][]byte{GraphPath: graph}}
		v := &Voice{Name: voice, TTS: tts, Dir: dir, Price: 30, MaxCost: 5}
		return v, s, v.Record(t.Context(), s)
	}
	live := func(what string, graph []byte, want int) {
		t.Helper()
		if v, s, err := record(thalia, graph, nil); err != nil || v.Recorded != want || v.Asked != 0 || want == 0 && len(s.Files) != 1 {
			t.Errorf("%s, without --paid: %d recordings, %v", what, v.Recorded, err)
		}
	}

	live("nothing is recorded", graph, 0)
	voice := new(sound)
	v, first, err := record(thalia, graph, voice)
	all := v.Texts
	if price := float64(v.Characters) * 30 / 1e6; err != nil || all < 1000 || v.Recorded != all || v.Asked != all || v.Live != 0 || math.Abs(v.Spent-price) > 0.001 {
		t.Fatalf("got %+v, %v", v, err)
	}
	for _, text := range voice.texts {
		if strings.ContainsAny(text, "{}") {
			t.Errorf("a value is missing: %q", text)
		}
	}
	for _, want := range []string{"Thanks for calling Bright Smile Dental. How can I help you?", "Sorry, that time is taken. The closest I have is Friday at ten thirty. Would that work?",
		"Can I help you with anything else?"} {
		if !slices.Contains(voice.texts, want) {
			t.Errorf("%q isn't recorded", want)
		}
	}
	if _, again, err := record(thalia, graph, nil); err != nil || !maps.EqualFunc(first.Files, again.Files, bytes.Equal) {
		t.Errorf("the second time isn't the same: %v", err)
	}

	voice = new(sound)
	changed := bytes.ReplaceAll(graph, []byte(greeting), []byte("Dental. What can I do for you?"))
	live("a new greeting", changed, all-1)
	if v, _, err := record(thalia, changed, voice); err != nil || v.Recorded != all || len(voice.texts) != 1 || !strings.Contains(voice.texts[0], "What can I do") {
		t.Errorf("a new greeting: recorded %q, %v", voice.texts, err)
	}

	// A recording that is cut, as after a crash, is made again.
	clip := filepath.Join(dir, spec.ClipID(thalia, "Thanks for calling. Have a great day!")+".wav")
	data, err := os.ReadFile(clip)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(clip, data[:len(data)/2], 0o644); err != nil {
		t.Fatal(err)
	}
	live("a broken file", graph, all-1)
	voice = new(sound)
	if _, s, err := record(thalia, graph, voice); err != nil || len(voice.texts) != 1 || !maps.EqualFunc(first.Files, s.Files, bytes.Equal) {
		t.Errorf("a broken file: recorded %q, %v", voice.texts, err)
	}

	for name, c := range map[string]struct {
		voice sound
		free  bool
	}{
		"no sound":       {sound{pcm: []byte{}}, false},
		"half a sample":  {sound{pcm: make([]byte, 3)}, false},
		"too much sound": {sound{pcm: make([]byte, 9<<20)}, false},
		"a refusal":      {sound{err: &providers.Error{Provider: "deepgram", Kind: providers.KindAuth, Status: 401}}, true},
		"an outage":      {sound{err: &providers.Error{Provider: "deepgram", Kind: providers.KindUnavailable, Status: 503}}, false},
	} {
		v, s, err := record("deepgram/aura-2-luna-en", graph, &c.voice)
		if err == nil || v.Asked != 1 || len(s.Files) != 1 || (v.Spent == 0) != c.free {
			t.Errorf("%s: got %+v, %v", name, v, err)
		}
	}
	voice = new(sound)
	if v, _, err := record("deepgram/aura-2-luna-en", graph, voice); err != nil || v.Asked != all {
		t.Errorf("another voice, after those errors: got %+v, %v", v, err)
	}
}

func TestCMP014_VoicePrices(t *testing.T) {
	for voice, want := range map[string]float64{
		"deepgram/aura-2-thalia-en": 30, "elevenlabs/eleven_flash_v2_5/abc": 40, "elevenlabs/eleven_multilingual_v2/abc": 80,
		"deepgram/another": 0, "elevenlabs/eleven_flash_v2_5x/abc": 0, "groq/voice": 0,
	} {
		if got, err := VoicePriceOf(voice); got != want || errors.Is(err, ErrNoPrice) != (want == 0) {
			t.Errorf("%s: got %v, %v", voice, got, err)
		}
	}
}
