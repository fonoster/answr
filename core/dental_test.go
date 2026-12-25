package core

import (
	"reflect"
	"slices"
	"testing"

	"github.com/fonoster/answr/spec"
)

const dentalGraph = "../examples/dental/graph.json"

// TestDentalBook walks the `book` scenario of examples/dental/agent.yaml, with readings written by hand.
func TestDentalBook(t *testing.T) {
	g := loadGraph(t, dentalGraph)
	value := func(entity, v string) spec.ValueReading { return spec.ValueReading{Entity: entity, Value: v} }
	var s spec.State
	for _, turn := range []struct {
		event spec.Event
		want  []string // lines and tools
	}{
		{spec.Start{Date: "2026-12-21", Seed: 1}, []string{"greeting"}},
		{sentence([]string{"greet", "book_visit"}, value("service", "cleaning")), []string{"book_visit.day"}},
		{sentence([]string{"inform"}, value("weekday", "tuesday"), value("time", "10:00")), []string{"check_availability"}},
		{spec.ToolResult{Call: "c1", Outcome: "open"}, []string{"book_visit.name"}},
		{sentence([]string{"inform"}, value("person_name", "Ana Perez")), []string{"book_visit.confirm"}},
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

// TestDentalOffMap runs the `off-map` scenario, with a live model that fails.
func TestDentalOffMap(t *testing.T) {
	runDental(t, []dentalTurn{
		{spec.Start{Date: "2026-12-21"}, []string{"greeting"}},
		{sentence([]string{"off_map"}), []string{"ask_live"}},
		{liveFailed(), []string{"common.not_understood", "common.how_help"}},
		{sentence([]string{"book_visit"}, spec.ValueReading{Entity: "service", Value: "cleaning"}), []string{"book_visit.day"}},
	})
}

// TestDentalComplaint runs the `a-complaint-is-not-goodbye` scenario, with a live model that fails.
func TestDentalComplaint(t *testing.T) {
	runDental(t, []dentalTurn{
		{spec.Start{Date: "2026-12-21"}, []string{"greeting"}},
		{sentence([]string{"price_checkup"}, spec.ValueReading{Entity: "service", Value: "checkup"}), []string{"answer.price_checkup", "common.anything_else"}},
		{sentence([]string{"off_map"}), []string{"ask_live"}},
		{liveFailed(), []string{"common.not_understood", "common.anything_else"}},
	})
}

type dentalTurn struct {
	event spec.Event
	want  []string // as in names
}

func runDental(t *testing.T, turns []dentalTurn) {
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
		s = saveAndLoad(t, next)
	}
}

func liveFailed() spec.LiveDone {
	failed := true
	return spec.LiveDone{Failed: &failed}
}

func sentence(intents []string, values ...spec.ValueReading) spec.Heard {
	r := spec.Reading{Intents: []spec.IntentReading{}, Values: values, Complete: true}
	for _, id := range intents {
		r.Intents = append(r.Intents, spec.IntentReading{ID: id, Confidence: 1})
	}
	return spec.Heard{Reading: r}
}

// names are the lines and tools of a list of effects, "words" for those of the live model, and "ask_live".
func names(effects []spec.Effect) []string {
	var out []string
	for _, effect := range effects {
		switch e := effect.(type) {
		case spec.Say:
			if e.Line == "" {
				e.Line = "words"
			}
			out = append(out, e.Line)
		case spec.AskLive:
			out = append(out, "ask_live")
		case spec.Call:
			out = append(out, e.Tool)
		}
	}
	return out
}
