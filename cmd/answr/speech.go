package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/fonoster/answr/core"
	"github.com/fonoster/answr/engine"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/deepgram"
	"github.com/fonoster/answr/providers/elevenlabs"
	"github.com/fonoster/answr/spec"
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
	if !canHear(want.STT) {
		return refuse("Answr can't hear with " + want.STT + ", only with a Flux model of Deepgram, such as deepgram/flux-general-en-v1.5, " +
			"or a realtime model of ElevenLabs, such as elevenlabs/scribe_v3_live")
	}
	recorded := a.onlyRecordings()
	if !canSpeak(want.Voice) && !recorded {
		return refuse(errVoice(want.Voice).Error())
	}
	ears, noEars, err := s.find(a, want.STT)
	if err != nil {
		return err
	}
	voice, noVoice := speech.Voice{Name: want.Voice, TTS: onlyRecorded{}}, ""
	has := func(text string) bool {
		_, ok := a.bundle.Clips[spec.ClipID(want.Voice, text)]
		return ok
	}
	if recorded {
		a.bundle.Graph = core.OnlyRecorded(a.bundle.Graph, has)
	} else {
		if voice, noVoice, err = s.voice(a, want.Voice); err != nil {
			return err
		}
	}
	if a.mute = cmp.Or(noEars, noVoice); a.mute != "" {
		if speaks := providerOf(want.Voice); noEars != "" && noVoice != "" && hears != speaks {
			a.mute = "set " + keyNames[hears] + " and " + keyNames[speaks] + " to use them"
		}
		return nil
	}
	var stt providers.STT
	if hears == "deepgram" {
		stt, err = deepgram.NewSTT(deepgram.Config{BaseURL: s.addresses[hears], Key: ears.key})
	} else {
		stt, err = elevenlabs.NewSTT(elevenlabs.Config{BaseURL: s.addresses[hears], Key: ears.key})
	}
	if err != nil {
		return s.wrong(hears, err)
	}
	voice.Clips = speech.Recordings(a.bundle.Clips)
	graph := *a.bundle.Graph
	graph.Recorded = has
	a.bundle.Graph = &graph
	a.speech = &engine.Speech{STT: stt, Model: model, Voice: voice}
	return nil
}

// onlyRecorded is a voice that Answr has recordings of and can't ask for more, as in the ready-made agents.
type onlyRecorded struct{}

func (onlyRecorded) Speak(context.Context, providers.Speech) (io.ReadCloser, error) {
	return nil, &providers.Error{Provider: "tts", Kind: providers.KindUnavailable, Message: "there are only recordings of this voice"}
}

func canHear(stt string) bool {
	switch provider, model, _ := strings.Cut(stt, "/"); provider {
	case "deepgram":
		return deepgram.CanHear(model)
	case "elevenlabs":
		return elevenlabs.CanHear(model)
	}
	return false
}

func canSpeak(voice string) bool {
	return slices.Contains([]string{"deepgram", "elevenlabs"}, providerOf(voice))
}

func errVoice(voice string) error {
	return errors.New("Answr can't speak with " + voice + ", only with a voice of deepgram or elevenlabs")
}

// voice connects a call.voice, without its recordings. missing is as in find.
func (s *serving) voice(a *served, name string) (_ speech.Voice, missing string, err error) {
	if !canSpeak(name) {
		return speech.Voice{}, "", errVoice(name)
	}
	p, missing, err := s.find(a, name)
	if err != nil || missing != "" {
		return speech.Voice{}, missing, err
	}
	speaks, speaker, _ := strings.Cut(name, "/")
	var tts providers.TTS
	if speaks == "deepgram" {
		tts, err = deepgram.NewTTS(deepgram.Config{BaseURL: s.addresses[speaks], Key: p.key})
	} else {
		var model string
		model, speaker, _ = strings.Cut(speaker, "/")
		tts, err = elevenlabs.NewTTS(elevenlabs.Config{Model: model, BaseURL: s.addresses[speaks], Key: p.key})
	}
	if err != nil {
		return speech.Voice{}, "", s.wrong(speaks, err)
	}
	return speech.Voice{Name: name, TTS: tts, Speaker: speaker}, "", nil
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
