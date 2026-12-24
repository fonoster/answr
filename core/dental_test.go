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

func sentence(intents []string, values ...spec.ValueReading) spec.Heard {
	r := spec.Reading{Intents: []spec.IntentReading{}, Values: values, Complete: true}
	for _, id := range intents {
		r.Intents = append(r.Intents, spec.IntentReading{ID: id, Confidence: 1})
	}
	return spec.Heard{Reading: r}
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
