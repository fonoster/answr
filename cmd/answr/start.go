package main

import (
	"fmt"
	"strings"
)

// started says what each agent has, and what to do about what is off. No provider is asked at the start, because that can cost
// money. So a key is only said to be there.
func (s *serving) started(address string) string {
	access := "clients need the key"
	if s.key.Reveal() == "" {
		access = "for this machine only"
	}
	var out strings.Builder
	fmt.Fprintf(&out, "Answr is running on http://%s, %s\n", address, access)
	for _, a := range s.agents {
		fmt.Fprintf(&out, "\n%s\n", a.name)
		line := func(what, is string) { fmt.Fprintf(&out, "  %-18s%s\n", what, is) }
		if s.noChat {
			line("Chat", "off: llm.enabled is false in "+s.file)
		} else {
			line("Chat", "on, POST /v1/chat/completions")
		}
		line("Live LLM", s.liveLLM(a))
		if a.speech == nil {
			line("Speech to speech", "off. "+a.noSpeech())
			continue
		}
		line("Speech to speech", "on, GET /v1/realtime")
		line("  STT", s.ready(a.bundle.Speech.STT))
		if a.onlyRecordings() {
			line("  TTS", "recordings only")
		} else {
			line("  TTS", s.ready(a.bundle.Speech.Voice))
		}
	}
	return out.String()
}

func (s *serving) liveLLM(a served) string {
	switch {
	case a.llm != nil:
		return s.ready(a.bundle.Live.LLM)
	case a.missing != "":
		return fmt.Sprintf("off, backup lines only. It wants %s: %s", a.bundle.Live.LLM, a.missing)
	}
	return "off, backup lines only. The agent file has no call.llm"
}

func (a served) noSpeech() string {
	if a.bundle.Speech == nil {
		return "The agent file has no call.stt and call.voice"
	}
	return fmt.Sprintf("It wants %s and %s: %s", a.bundle.Speech.STT, a.bundle.Speech.Voice, a.mute)
}

// ready is a model that is asked when a call needs it.
func (s *serving) ready(model string) string {
	if p, ok := s.providers[providerOf(model)]; ok && p.APIKey == "" {
		return model + ", no key"
	}
	return model + ", key not checked"
}

// onlyRecordings says that the agent has recordings in a voice that Answr can't ask for more, as the ready-made one.
func (a served) onlyRecordings() bool {
	return a.bundle.Speech != nil && !canSpeak(a.bundle.Speech.Voice) && len(a.bundle.Clips) > 0
}
