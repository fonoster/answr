package main

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/fonoster/answr/engine"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/deepgram"
	"github.com/fonoster/answr/providers/elevenlabs"
	"github.com/fonoster/answr/speech"
)

// connectSpeech gives an agent its recognizer and its voice. Without a file, an agent that lacks one is text only.
func (s *serving) connectSpeech(a *served) error {
	want := a.bundle.Speech
	refuse := func(why string) error {
		if s.file == "" {
			a.mute = why
			return nil
		}
		return fmt.Errorf("agent %q: %s", a.name, why)
	}
	hears, model, _ := strings.Cut(want.STT, "/")
	speaks, speaker, _ := strings.Cut(want.Voice, "/")
	switch {
	case hears != "deepgram" || !strings.HasPrefix(model, "flux-"):
		return refuse("Answr can't hear with " + want.STT + ", only with a Flux model of Deepgram, such as deepgram/flux-general-en-v1.5")
	case speaks != "deepgram" && speaks != "elevenlabs":
		return refuse("Answr can't speak with " + want.Voice + ", only with a voice of deepgram or elevenlabs")
	}
	ears, noEars, err := s.find(a, want.STT)
	if err != nil {
		return err
	}
	mouth, noMouth, err := s.find(a, want.Voice)
	if err != nil {
		return err
	}
	if a.mute = cmp.Or(noEars, noMouth); a.mute != "" {
		if noEars != "" && noMouth != "" && hears != speaks {
			a.mute = "set " + keyNames[hears] + " and " + keyNames[speaks] + " to use them"
		}
		return nil
	}

	stt, err := deepgram.NewSTT(deepgram.Config{BaseURL: s.addresses[hears], Key: ears.key})
	if err != nil {
		return s.wrong(hears, err)
	}
	var tts providers.TTS
	if speaks == "deepgram" {
		tts, err = deepgram.NewTTS(deepgram.Config{BaseURL: s.addresses[speaks], Key: mouth.key})
	} else {
		var with string
		with, speaker, _ = strings.Cut(speaker, "/")
		tts, err = elevenlabs.NewTTS(elevenlabs.Config{Model: with, BaseURL: s.addresses[speaks], Key: mouth.key})
	}
	if err != nil {
		return s.wrong(speaks, err)
	}
	a.speech = &engine.Speech{STT: stt, Model: model, Voice: speech.Voice{Name: want.Voice, TTS: tts, Speaker: speaker}}
	return nil
}

// overAudio says which agents take calls over audio.
func (s *serving) overAudio() string {
	var has []string
	var missing strings.Builder
	on := false
	for _, a := range s.agents {
		if a.speech == nil {
			has = append(has, a.name+" is text only")
		} else {
			on = true
			has = append(has, a.name+" hears with "+a.bundle.Speech.STT+" and speaks with "+a.bundle.Speech.Voice)
		}
		if a.mute != "" {
			fmt.Fprintf(&missing, ". %s wants %s and %s: %s", a.name, a.bundle.Speech.STT, a.bundle.Speech.Voice, a.mute)
		}
	}
	if !on {
		return "text only" + missing.String()
	}
	return "on, GET /v1/realtime. " + strings.Join(has, ", ") + missing.String()
}
