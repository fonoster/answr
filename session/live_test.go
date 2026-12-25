package session_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/fonoster/answr/notes"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/session"
	"github.com/fonoster/answr/spec"
)

// recorder is an LLM that keeps the talk that it got.
type recorder struct{ talk []string }

func (l *recorder) Complete(_ context.Context, r providers.Request) (providers.Completion, error) {
	_, talk, _ := strings.Cut(r.Messages[0].Text, "\n\n")
	l.talk = strings.Split(talk, "\n")
	return providers.Completion{Text: "Reply to " + l.talk[len(l.talk)-1]}, nil
}

// offMap reads every sentence as off the map, but the first time it can't read "again".
type offMap struct{ failed bool }

func (o *offMap) Read(_ context.Context, c notes.Call, _ spec.Turn) (spec.Reading, error) {
	if c.Words().Text == "again" && !o.failed {
		o.failed = true
		return spec.Reading{}, errors.New("not now")
	}
	return spec.Reading{Intents: []spec.IntentReading{{ID: spec.OffMap, Confidence: 1}}, Complete: true}, nil
}

func TestLiveTalk(t *testing.T) {
	begin := func(t *testing.T) (*session.Session, *recorder) {
		llm := &recorder{}
		agent := session.New(graph(t, "../examples/dental/graph.json"), &offMap{}, toolsFunc(nil)).
			WithLive(llm, spec.Live{LLM: "fake/fake", SystemPrompt: "You are a clinic."})
		s, _ := start(t, agent, session.Options{ID: "s1", Date: "2026-12-21"})
		return s, llm
	}
	count := func(talk []string, text string) (n int) {
		for _, line := range talk {
			if strings.Contains(line, text) {
				n++
			}
		}
		return n
	}

	t.Run("a sentence that failed", func(t *testing.T) {
		s, llm := begin(t)
		if _, err := s.Hear(t.Context(), notes.Words{Text: "again", Final: true}); err == nil {
			t.Fatal("it didn't fail")
		}
		hear(t, s, "again")
		hear(t, s, "two")
		if count(llm.talk, "Caller: again") != 2 { // the sentence, and the reply that repeats it
			t.Errorf("got %q", llm.talk)
		}
	})

	t.Run("a reply that wasn't heard", func(t *testing.T) {
		s, llm := begin(t)
		hear(t, s, "one")
		if _, err := s.Hear(t.Context(), notes.Words{Text: "two", Final: true, Unheard: true}); err != nil {
			t.Fatal(err)
		}
		if n := len(llm.talk); n != 3 || !slices.Equal(llm.talk[1:], []string{"Caller: one", "Caller: two"}) {
			t.Errorf("got %q", llm.talk)
		}
	})

	t.Run("the last 40", func(t *testing.T) {
		s, llm := begin(t)
		for i := range 25 { // with the greeting, more than 50 entries
			hear(t, s, fmt.Sprintf("sentence %d.", i))
		}
		hear(t, s, "the last")
		if len(llm.talk) != 41 || llm.talk[40] != "Caller: the last" || llm.talk[0] != "Caller: sentence 5." {
			t.Errorf("got %d: %q", len(llm.talk), llm.talk)
		}
	})
}
