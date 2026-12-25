package core

import (
	"slices"
	"strings"
	"testing"

	"github.com/fonoster/answr/internal/jsonpatch"
	"github.com/fonoster/answr/spec"
)

// TestShortCalls has every call of up to three of these sentences. They follow "book Friday at nine for Ana Diaz", and the
// answer to its check comes between any two of them. Then the caller answers what they are asked, and agrees to everything.
func TestShortCalls(t *testing.T) {
	friday, monday := spec.ValueReading{Entity: "weekday", Value: "friday"}, spec.ValueReading{Entity: "weekday", Value: "monday"}
	leo := called("Leo Marsh")
	sentences := map[string]spec.Heard{
		"first opening on Friday?": sentence([]string{"opening"}, friday),
		"make it Monday":           sentence([]string{"inform"}, monday),
		"book it":                  sentence([]string{"book"}),
		"cancel Leo's visit":       sentence([]string{"cancel"}, leo),
		"what are your hours?":     sentence([]string{"hours"}),
		"no":                       sentence([]string{deny}),
		"forget it":                sentence([]string{stopTask}),
		"something else":           sentence([]string{offMap}),
	}
	text, cancel, stop := "It can wait outside.", "cancel", stopTask
	live := map[string]spec.LiveDone{
		"something else":     {Text: &text},
		"cancel Leo's visit": {Intent: &cancel, Values: []spec.ValueReading{leo}},
		"forget it":          {Intent: &stop},
	}

	graphs := map[string]*spec.Graph{
		"with confirms": loadGraph(t, cases+"/graphs/visits.json"),
		"without them": loadGraph(t, cases+"/graphs/visits.json",
			jsonpatch.Patch{Op: "remove", Path: "/flows/book/steps/4"}, jsonpatch.Patch{Op: "remove", Path: "/flows/cancel/steps/1"}),
	}
	for name, g := range graphs {
		t.Run(name, func(t *testing.T) {
			var play func(said []string)
			play = func(said []string) {
				for meaning, answer := range live {
					if meaning != "something else" && !slices.Contains(said, "something else") {
						continue
					}
					for at := range len(said) + 1 {
						calls, wrong := shortCall(g, said, sentences, answer, at)
						meant := slices.Clone(said)
						for i, s := range meant {
							if s == "something else" {
								meant[i] = meaning
							}
						}
						if wrong == "" {
							wrong = brokenPromise(meant, calls, at)
						}
						if wrong != "" {
							t.Errorf("%q, the check answers after %d, the live model reads %q: %s. Sent %q", said, at, meaning, wrong, calls)
						}
					}
				}
				if len(said) < 3 {
					for s := range sentences {
						play(append(slices.Clone(said), s))
					}
				}
			}
			play(nil)
		})
	}
}

// shortCall plays a call and returns what it sent, and what went wrong in it.
func shortCall(g *spec.Graph, said []string, sentences map[string]spec.Heard, live spec.LiveDone, at int) (calls []string, wrong string) {
	var s spec.State
	do := func(e spec.Event) {
		next, effects, err := Step(g, s, e)
		switch {
		case err != nil:
			wrong = err.Error()
		case len(effects) == 0 && next.Pending == nil && next.Live == nil && !next.Ended:
			wrong = "nobody says anything"
		}
		s, calls = next, append(calls, callsIn(effects)...)
	}
	outcomes := map[string]string{"check": "open", "first_opening": "found", "book": "booked", "cancel": "canceled"}
	answer := func() {
		do(spec.ToolResult{Call: s.Pending.ID, Outcome: outcomes[s.Pending.Tool], Fields: map[string]any{"time": "09:00"}})
	}

	do(spec.Start{Date: "2026-12-21"})
	do(sentence([]string{"book"}, spec.ValueReading{Entity: "weekday", Value: "friday"}, spec.ValueReading{Entity: "time", Value: "09:00"}, called("Ana Diaz")))
	for i, text := range said {
		if i == at && s.Pending != nil {
			answer()
		}
		if s.Ended {
			return calls, wrong
		}
		do(sentences[text])
	}
	for range 40 {
		switch waiting := s.Task.Waiting; {
		case s.Ended || wrong != "":
			return calls, wrong
		case s.Live != nil:
			do(live)
		case s.Pending != nil:
			answer()
		case s.Task.Flow == "" || waiting.For == spec.WaitingCompleted:
			return calls, wrong
		case waiting.For == spec.WaitingSlot:
			entity := g.Slots[waiting.Slot].Entity
			value := map[string]string{"weekday": "tuesday", "time": "10:30", "person_name": "Mia Wood"}[entity]
			do(sentence([]string{"inform"}, spec.ValueReading{Entity: entity, Value: value}))
		case waiting.For == spec.WaitingChange:
			do(sentence([]string{s.Task.Flow}))
		default:
			do(sentence([]string{affirm}))
		}
	}
	return calls, "it doesn't end"
}

// brokenPromise finds something that the caller asked for and never took back, and that wasn't done, or was done too often. The
// check was answered after `at` sentences.
func brokenPromise(said, calls []string, at int) string {
	sent := func(call string) int { return count(calls, func(c string) bool { return strings.HasPrefix(c, call) }) }
	times := func(what string) int { return count(said, func(s string) bool { return s == what }) }
	// asked says that they said it, and neither gave it up nor went back to the booking after it.
	asked := func(what string, but ...string) bool {
		last := -1
		for i, s := range said {
			if s == what {
				last = i
			}
		}
		return last >= 0 && !slices.Contains(said, "forget it") &&
			!slices.ContainsFunc(said[last+1:], func(s string) bool { return slices.Contains(but, s) })
	}

	switch {
	case sent("cancel") > times("cancel Leo's visit"):
		return "the visit is canceled too often"
	case sent("book") > 1+times("book it"):
		return "it is booked too often"
	case asked("first opening on Friday?") && sent("first_opening friday") == 0:
		return "the opening is never looked up"
	case asked("cancel Leo's visit", "no", "book it") && sent("cancel Leo Marsh") == 0:
		return "the visit isn't canceled"
	case asked("make it Monday", "no") && slices.Index(said, "make it Monday") < at && times("cancel Leo's visit") == 0 &&
		(sent("book monday") != 1 || sent("book friday") > 0):
		return "it isn't booked for Monday"
	}
	return ""
}

func count(texts []string, is func(string) bool) (n int) {
	for _, text := range texts {
		if is(text) {
			n++
		}
	}
	return n
}
