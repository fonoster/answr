package session_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/fonoster/answr/notes"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/session"
	"github.com/fonoster/answr/spec"
)

// asked is an LLM that tells when it gets a question.
type asked chan string

func (l asked) Complete(ctx context.Context, r providers.Request) (providers.Completion, error) {
	_, last, _ := strings.Cut(r.Messages[0].Text, "\nCaller: ")
	last, _, _ = strings.Cut(last, "\n")
	l <- last
	return providers.Completion{Text: "Reply to " + last}, ctx.Err()
}

// TestAskedEarly has a caller who is done, one whose words get their full stop late, and one who goes on after a pause.
func TestAskedEarly(t *testing.T) {
	for name, c := range map[string]struct{ heard, asked []string }{
		"done":               {[]string{"can I bring my parrot"}, []string{"can I bring my parrot"}},
		"a late full stop":   {[]string{"can I bring my parrot", "Can I bring my parrot?"}, []string{"can I bring my parrot"}},
		"the caller goes on": {[]string{"can I bring", "can I bring my parrot"}, []string{"can I bring", "can I bring my parrot"}},
		"three at most":      {[]string{"a", "a b", "a b c", "a b c d"}, []string{"a", "a b", "a b c", "a b c d"}},
	} {
		t.Run(name, func(t *testing.T) {
			llm := make(asked, 10)
			agent := session.New(graph(t, "../examples/dental/graph.json"), &offMap{}, toolsFunc(nil)).
				WithLive(llm, spec.Live{LLM: "fake/fake", SystemPrompt: "You are a clinic."})
			s, _ := start(t, agent, session.Options{ID: "s1", Date: "2026-12-21"})
			got := []string{}
			for i, text := range c.heard {
				at := int64(1000 + 100*i)
				if err := s.Listen(t.Context(), notes.Words{Text: text, Start: 900}, at); err != nil {
					t.Fatal(err)
				}
				if r, _, err := s.Next(t.Context(), at); err != nil || len(r.Steps) > 0 {
					t.Fatalf("the turn is over: %+v, %v", r, err)
				}
				if i < 3 && len(got) < len(c.asked) {
					select {
					case text := <-llm:
						got = append(got, text)
					case <-time.After(5 * time.Second):
						t.Fatalf("%q wasn't asked before the end of the turn", text)
					}
				}
			}
			r, _, err := s.Next(t.Context(), 5000)
			if err != nil || r.Text() != "Reply to "+c.asked[len(c.asked)-1] {
				t.Errorf("got the reply %q, %v", r.Text(), err)
			}
			for close(llm); ; {
				text, ok := <-llm
				if !ok {
					break
				}
				got = append(got, text)
			}
			if strings.Join(got, "|") != strings.Join(c.asked, "|") {
				t.Errorf("asked %q, want %q", got, c.asked)
			}
		})
	}
}

// halfRead reads a sentence as complete when it has more than two words.
type halfRead struct{ offMap }

func (h *halfRead) Read(ctx context.Context, c notes.Call, t spec.Turn) (spec.Reading, error) {
	r, err := h.offMap.Read(ctx, c, t)
	r.Complete = len(strings.Fields(c.Words().Text)) > 2
	return r, err
}

// hangs is an LLM that never answers. It tells when it gets a question and when it is stopped.
type hangs chan string

func (l hangs) Complete(ctx context.Context, _ providers.Request) (providers.Completion, error) {
	l <- "asked"
	<-ctx.Done()
	l <- "stopped"
	return providers.Completion{}, ctx.Err()
}

// TestEarlyStops has a caller who goes on, with words that aren't a sentence yet, and then hangs up while the LLM thinks.
func TestEarlyStops(t *testing.T) {
	llm := make(hangs, 10)
	agent := session.New(graph(t, "../examples/dental/graph.json"), &halfRead{}, toolsFunc(nil)).
		WithLive(llm, spec.Live{LLM: "fake/fake", SystemPrompt: "You are a clinic."})
	s, _ := start(t, agent, session.Options{ID: "s1", Date: "2026-12-21"})
	ctx, hangUp := context.WithCancel(t.Context())
	defer hangUp()
	say := func(text string, start, at int64) {
		t.Helper()
		if err := s.Listen(t.Context(), notes.Words{Text: text, Start: start}, at); err != nil {
			t.Fatal(err)
		}
		if r, _, err := s.Next(ctx, at); err != nil || len(r.Steps) > 0 {
			t.Fatalf("the turn is over: %+v, %v", r, err)
		}
	}
	expect := func(want string) {
		t.Helper()
		select {
		case got := <-llm:
			if got != want {
				t.Fatalf("the LLM was %s, want %s", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("the LLM wasn't %s", want)
		}
	}
	say("can I bring", 900, 1000)
	expect("asked")
	say("can I", 900, 1100)
	expect("stopped")
	say("Can I?", 900, 1700) // a late question mark, 0.9 s before the end of the turn
	say("can I bring my parrot", 900, 1800)
	expect("asked")
	if err := s.Listen(ctx, notes.Words{Start: 900}, 1900); err != nil { // the recognizer takes it all back
		t.Fatal(err)
	}
	expect("stopped")
	say("can I bring my parrot", 900, 2000)
	expect("asked")
	hangUp()
	expect("stopped")
	if len(llm) > 0 {
		t.Errorf("the LLM was also %s", <-llm)
	}
}

// The LLM is asked before the turn is over in one of them, and at its end in the other. Neither answer comes in time.
func TestLiveTooLate(t *testing.T) {
	for name, early := range map[string]bool{"asked early": true, "asked at the end": false} {
		t.Run(name, func(t *testing.T) {
			llm := make(hangs, 10)
			agent := session.New(graph(t, "../examples/dental/graph.json"), &offMap{}, toolsFunc(nil)).
				WithLive(llm, spec.Live{LLM: "fake/fake", SystemPrompt: "You are a clinic."})
			s, _ := start(t, agent, session.Options{ID: "s1", Date: "2026-12-21"})
			s.LimitLive(func(ctx context.Context) (context.Context, context.CancelFunc) {
				return context.WithTimeout(ctx, 10*time.Millisecond)
			})
			if err := s.Listen(t.Context(), notes.Words{Text: "can I bring my parrot?", Start: 100}, 1000); err != nil {
				t.Fatal(err)
			}
			again := int64(1000)
			if early {
				var err error
				if _, again, err = s.Next(t.Context(), again); err != nil || again == 0 {
					t.Fatalf("the turn is over: %v", err)
				}
			}
			r, _, err := s.Next(t.Context(), max(again, 10_000))
			if err != nil || len(r.Steps) != 2 {
				t.Fatalf("got %+v and %v", r, err)
			}
			late, ok := errors.AsType[*providers.Error](r.Steps[1].Err)
			if !strings.HasPrefix(r.Text(), "Sorry") || !ok || late.Kind != providers.KindTimeout || late.Provider != "fake" {
				t.Errorf("the caller heard %q, after %v", r.Text(), r.Steps[1].Err)
			}
			for _, want := range []string{"asked", "stopped"} {
				select {
				case got := <-llm:
					if got != want {
						t.Errorf("the LLM was %s, want %s", got, want)
					}
				case <-time.After(5 * time.Second):
					t.Fatalf("the LLM wasn't %s", want)
				}
			}
		})
	}
}
