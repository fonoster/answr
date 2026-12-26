package main

import (
	"fmt"
	"os"
	"strings"
)

// started says what is served. An agent that needs no key says only what somebody new has to know. The rest gets a line for
// each thing that can be off, and why.
func (s *serving) started(address string) string {
	access := "clients need the key"
	if s.key.Reveal() == "" {
		access = "for this machine only"
	}
	var out strings.Builder
	fmt.Fprintf(&out, "Answr is running on http://%s, %s\n", address, access)
	if a := s.agents[0]; s.file == "" && a.onlyRecordings() && !anyKey() {
		fmt.Fprintf(&out, "Agent: %s.", a.name)
		if a.rules != "" {
			out.WriteString(" Its bookings are pretend.")
		}
		out.WriteString("\n")
		if a.missing != "" {
			out.WriteString("No live LLM: it only knows what was planned.\n")
		}
	} else {
		fmt.Fprintf(&out, "agents: %s\nChat Completions: POST /v1/chat/completions\noff the map: %s\nspeech: %s\n",
			strings.Join(s.agentNames(), ", "), s.offTheMap(), s.overAudio())
		if a.rules != "" {
			fmt.Fprintf(&out, "tools: fake, they answer from %s\n", a.rules)
		}
	}
	return out.String()
}

// onlyRecordings says that the agent has recordings in a voice that Answr can't ask for more, as the ready-made one.
func (a served) onlyRecordings() bool {
	return a.bundle.Speech != nil && !canSpeak(a.bundle.Speech.Voice) && len(a.bundle.Clips) > 0
}

// anyKey says that somebody set a key for a call, so a line about a missing one helps.
func anyKey() bool {
	for provider, name := range keyNames {
		if provider != compilesOnly && os.Getenv(name) != "" {
			return true
		}
	}
	return false
}
