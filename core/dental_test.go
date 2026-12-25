package core

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/fonoster/answr/spec"
)

const dentalGraph = "../examples/dental/graph.json"

// TestDentalBook walks the `book` scenario of examples/dental/agent.yaml, with readings written by hand.
func TestDentalBook(t *testing.T) {
	g := loadGraph(t, dentalGraph)
	var s spec.State
	for _, turn := range []struct {
		event spec.Event
		want  []string // lines and tools
	}{
		{spec.Start{Date: "2026-12-21", Seed: 1}, []string{"greeting"}},
		{sentence([]string{"greet", "book_visit"}, hears("service", "cleaning")), []string{"book_visit.day"}},
		{sentence([]string{"inform"}, hears("weekday", "tuesday"), hears("time", "10:00")), []string{"check_availability"}},
		{spec.ToolResult{Call: "c1", Outcome: "open"}, []string{"book_visit.check_availability.open", "book_visit.name"}},
		{sentence([]string{"inform"}, hears("person_name", "Ana Perez")), []string{"book_visit.confirm"}},
		{sentence([]string{"affirm"}), []string{"book_visit"}},
	} {
		next, effects, err := pureStep(t, g, s, turn.event)
		if err != nil {
			t.Fatal(err)
		}
		if got := names(effects); !slices.Equal(got, turn.want) {
			t.Fatalf("got %v, want %v", got, turn.want)
		}
		s = saveAndLoad(t, next)
		if s.Pending == nil || s.Pending.ID != "c2" {
			continue
		}
		want := spec.Call{Call: "c2", Tool: "book_visit", Arguments: spec.Values{
			"service": "cleaning", "day": "tuesday", "time": "10:00", "name": "Ana Perez",
		}}
		if !reflect.DeepEqual(effects[0], spec.Effect(want)) {
			t.Fatalf("got %v, want %v", effects[0], want)
		}
		return
	}
	t.Fatal("the visit was never booked")
}

// dentalTurn is an event, with the lines, the tools and the text that must come of it.
type dentalTurn struct {
	event spec.Event
	want  []string
	text  string // all that is said, when it matters
}

func playDental(t *testing.T, turns []dentalTurn) {
	t.Helper()
	g := loadGraph(t, dentalGraph)
	var s spec.State
	for i, turn := range turns {
		next, effects, err := pureStep(t, g, s, turn.event)
		if err != nil {
			t.Fatal(err)
		}
		if got := names(effects); !slices.Equal(got, turn.want) {
			t.Fatalf("turn %d: got %v, want %v", i, got, turn.want)
		}
		if got := said(effects); turn.text != "" && got != turn.text {
			t.Fatalf("turn %d: got %q, want %q", i, got, turn.text)
		}
		s = saveAndLoad(t, next)
	}
}

func TestCOR145_OpenTimeIsSaidOnce(t *testing.T) {
	book := []dentalTurn{
		{event: spec.Start{Date: "2026-12-21", Seed: 1}, want: []string{"greeting"}},
		{event: sentence([]string{"book_visit"}, hears("service", "cleaning"), hears("weekday", "friday"), hears("time", "09:00")),
			want: []string{"check_availability"}},
	}
	t.Run("after a check that finds it open", func(t *testing.T) {
		playDental(t, append(slices.Clone(book),
			dentalTurn{event: spec.ToolResult{Call: "c1", Outcome: "open"},
				want: []string{"book_visit.check_availability.open", "book_visit.name"},
				text: "Good news, nine is open. What's your first and last name?"}))
	})
	t.Run("not after an accepted offer", func(t *testing.T) {
		playDental(t, append(slices.Clone(book),
			dentalTurn{event: spec.ToolResult{Call: "c1", Outcome: "taken", Fields: spec.Values{"offer_day": "friday", "offer_time": "10:30"}},
				want: []string{"book_visit.check_availability.taken"}},
			dentalTurn{event: sentence([]string{"affirm"}), want: []string{"book_visit.name"}, text: "What's your first and last name?"}))
	})
}

func TestCOR146_NoAtACancel(t *testing.T) {
	playDental(t, []dentalTurn{
		{event: spec.Start{Date: "2026-12-21", Seed: 1}, want: []string{"greeting"}},
		{event: sentence([]string{"cancel_visit"}, hears("person_name", "John Carter")), want: []string{"find_visit"}},
		{event: spec.ToolResult{Call: "c1", Outcome: "found",
			Fields: spec.Values{"current_service": "cleaning", "current_day": "friday", "current_time": "09:00"}},
			want: []string{"cancel_visit.find_visit.found", "cancel_visit.confirm"}},
		{event: sentence([]string{"deny"}), want: []string{"cancel_visit.confirm.no", "common.anything_else"},
			text: "Okay, I'll leave it as it is. Is there anything else I can help you with?"},
	})
}

func sentence(intents []string, values ...spec.ValueReading) spec.Heard {
	r := spec.Reading{Intents: []spec.IntentReading{}, Values: values, Complete: true}
	for _, id := range intents {
		r.Intents = append(r.Intents, spec.IntentReading{ID: id, Confidence: 1})
	}
	return spec.Heard{Reading: r}
}

func hears(entity, v string) spec.ValueReading { return spec.ValueReading{Entity: entity, Value: v} }

func said(effects []spec.Effect) string {
	var out []string
	for _, effect := range effects {
		if say, ok := effect.(spec.Say); ok {
			out = append(out, say.Text)
		}
	}
	return strings.Join(out, " ")
}

func names(effects []spec.Effect) []string {
	var out []string
	for _, effect := range effects {
		switch e := effect.(type) {
		case spec.Say:
			out = append(out, e.Line)
		case spec.Call:
			out = append(out, e.Tool)
		}
	}
	return out
}
