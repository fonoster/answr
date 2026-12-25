package session_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/fonoster/answr/internal/nlutest"
	"github.com/fonoster/answr/notes"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/fake"
	"github.com/fonoster/answr/providers/openai"
	"github.com/fonoster/answr/session"
	"github.com/fonoster/answr/spec"
)

// recorder is an LLM that keeps the talk that it got.
type recorder struct{ talk []string }

func (l *recorder) Complete(_ context.Context, r providers.Request) (providers.Completion, error) {
	_, talk, _ := strings.Cut(r.Messages[0].Text, "\n\n")
	talk = talk[:strings.LastIndex(talk, "\n\n")] // without what the LLM is told to do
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

// TestLiveSpoken holds a whole call that leaves the map twice, typed and then spoken. The caller must hear the same in both,
// the LLM must be told the same, and only the caller's yes books, once.
func TestLiveSpoken(t *testing.T) {
	embedder := nlutest.Embedder(t)
	b := bundle(t, embedder)
	b.Live = &spec.Live{LLM: "our-llama/m", SystemPrompt: "You are a clinic."}
	const parrot = "can I bring my parrot?"
	sentences := []string{scenario[0], parrot, scenario[1], scenario[2], parrot, scenario[3]}
	want := []string{
		"Sorry, that time is taken. The closest I have is Friday at ten thirty. Would that work?",
		"Sure, parrots are welcome. The closest I have is Friday at ten thirty. Would that work?",
		"What's your first and last name?",
		"So that's a checkup on Friday at ten thirty. The name is Bob Smith. Shall I book it?",
		"Done, I booked it for you. Shall I book the checkup on Friday at ten thirty?",
		"You're all set for Friday at ten thirty. If you're new here, please come ten minutes early to fill in a form. Is there anything else I can help you with?",
	}

	hold := func(t *testing.T, say func(s *session.Session, i int, text string) session.Reply) (asked []string) {
		fakes, runner := dentalTools(t, b, 0)
		fakes.LLM.Set(fake.Behavior[fake.Reply]{Script: []fake.Reply{
			{Content: "Sure, parrots are welcome."}, {Content: "Done, I booked it for you."},
		}})
		llm, err := openai.New(openai.Config{Provider: "our-llama", Model: "m", BaseURL: fakes.LLM.URL() + "/v1"})
		if err != nil {
			t.Fatal(err)
		}
		agent, err := session.Load(b, embedder, runner, llm)
		if err != nil {
			t.Fatal(err)
		}
		s, _ := start(t, agent, options)
		for i, text := range sentences {
			if n := requests(fakes, "book_visit"); n != 0 {
				t.Fatalf("booked %d times before %q", n, text)
			}
			if got := say(s, i, text).Text(); got != want[i] {
				t.Errorf("%q: the caller heard %q\nwant %q", text, got, want[i])
			}
		}
		if n := requests(fakes, "book_visit"); n != 1 {
			t.Errorf("booked %d times", n)
		}
		for _, r := range fakes.LLM.Requests() {
			asked = append(asked, string(r.Body))
		}
		return asked
	}

	typed := hold(t, func(s *session.Session, _ int, text string) session.Reply { return hear(t, s, text) })
	spoken := hold(t, func(s *session.Session, i int, text string) session.Reply {
		at := int64(i+1) * 10_000
		if err := s.Listen(t.Context(), notes.Words{Text: text, Start: at - 1000}, at); err != nil {
			t.Fatal(err)
		}
		r, again, err := s.Next(t.Context(), at)
		if err == nil && len(r.Steps) == 0 && again > 0 { // a pause ends the turn
			r, _, err = s.Next(t.Context(), again)
		}
		if err != nil {
			t.Fatal(err)
		}
		return r
	})
	if len(typed) != 2 || !slices.Equal(typed, spoken) {
		t.Errorf("the LLM was asked, typed:\n%s\nand spoken:\n%s", strings.Join(typed, "\n"), strings.Join(spoken, "\n"))
	}
}
