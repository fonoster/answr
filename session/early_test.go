package session_test

import (
	"context"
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
