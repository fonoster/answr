package core

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/fonoster/answr/internal/jsonpatch"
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
		{spec.ToolResult{Call: "c1", Outcome: "open"}, []string{"book_visit.check_availability.open", "book_visit.name"}},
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
		{sentence([]string{"price_checkup"}, spec.ValueReading{Entity: "service", Value: "checkup"}), []string{"answer.price_checkup"}},
		{sentence([]string{"off_map"}), []string{"ask_live"}},
		{liveFailed(), []string{"common.not_understood"}},
	})
}

func TestCOR145_OpenTimeIsSaidOnce(t *testing.T) {
	asked := []dentalTurn{
		{spec.Start{Date: "2026-12-21"}, []string{"greeting"}},
		{sentence([]string{"book_visit"}, hears("service", "cleaning"), hears("weekday", "friday"), hears("time", "09:00")),
			[]string{"check_availability"}},
	}
	for _, c := range []struct {
		name string
		then []dentalTurn
		want string
	}{
		{"after a check that finds it open", []dentalTurn{
			{spec.ToolResult{Call: "c1", Outcome: "open"}, []string{"book_visit.check_availability.open", "book_visit.name"}},
		}, "Good news, nine is open. What's your first and last name?"},
		{"not after an accepted offer", []dentalTurn{
			{spec.ToolResult{Call: "c1", Outcome: "taken", Fields: spec.Values{"offer_day": "friday", "offer_time": "10:30"}},
				[]string{"book_visit.check_availability.taken"}},
			{sentence([]string{"affirm"}), []string{"book_visit.name"}},
		}, "What's your first and last name?"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := said(runDental(t, slices.Concat(asked, c.then))); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestCOR146_NoAtACancel(t *testing.T) {
	got := said(runDental(t, []dentalTurn{
		{spec.Start{Date: "2026-12-21"}, []string{"greeting"}},
		{sentence([]string{"cancel_visit"}, hears("person_name", "John Carter")), []string{"find_visit"}},
		{spec.ToolResult{Call: "c1", Outcome: "found",
			Fields: spec.Values{"current_service": "cleaning", "current_day": "friday", "current_time": "09:00"}},
			[]string{"cancel_visit.find_visit.found", "cancel_visit.confirm"}},
		{sentence([]string{"deny"}), []string{"cancel_visit.confirm.no", "common.anything_else"}},
	}))
	if want := "Okay, I'll leave it as it is. Is there anything else I can help you with?"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

type dentalTurn struct {
	event spec.Event
	want  []string // as in names
}

// runDental gives the effects of the last turn.
func runDental(t *testing.T, turns []dentalTurn) []spec.Effect {
	t.Helper()
	g := loadGraph(t, dentalGraph, jsonpatch.Patch{Op: "replace", Path: "/policy/variety", Value: 0}) // one wording for each line
	var s spec.State
	var last []spec.Effect
	for i, turn := range turns {
		next, effects, err := pureStep(t, g, s, turn.event)
		if err != nil {
			t.Fatal(err)
		}
		if got := names(effects); !slices.Equal(got, turn.want) {
			t.Fatalf("turn %d: got %v, want %v", i, got, turn.want)
		}
		s, last = saveAndLoad(t, next), effects
	}
	return last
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

// TestDentalSaysWhatItWrites has a yes always follow what will be booked, moved or canceled, also when the question comes back
// after an answer about something else.
func TestDentalSaysWhatItWrites(t *testing.T) {
	g := loadGraph(t, dentalGraph)
	written := map[string][]string{
		"book_visit":   {"service", "day", "time"},
		"move_visit":   {"day", "time"},
		"cancel_visit": {"current_day", "current_time"},
	}
	check := func(line string, slots []string) {
		wordings := append([]spec.Way{{Text: g.Lines[line].Text}}, slices.Concat(g.Lines[line].Ways, g.Lines[line].Closing)...)
		for _, way := range wordings {
			for _, slot := range slots {
				if !strings.Contains(way.Text, "{"+slot+"}") {
					t.Errorf("%s doesn't say the %s: %q", line, slot, way.Text)
				}
			}
		}
	}
	for flow, f := range g.Flows {
		confirmed := false
		for _, step := range f.Steps {
			if step.Confirm != "" {
				confirmed = true
				check(step.Confirm, written[flow])
				check(step.Again, written[flow])
			}
			if step.Call != "" && g.Tools[step.Call].Effect == spec.EffectWrite && (!confirmed || written[flow] == nil) {
				t.Errorf("%s: nothing says what %s writes", flow, step.Call)
			}
			for _, branch := range step.On {
				if branch.Then == spec.ThenOffer {
					offered := slices.Collect(maps.Values(branch.Set))
					check(branch.Say, offered)
					check(branch.Again, offered)
				}
			}
		}
	}
}

// TestDentalIsAllRecorded has no line with a value that can be anything, such as a name. The example has to work without a text
// to speech.
func TestDentalIsAllRecorded(t *testing.T) {
	g := loadGraph(t, dentalGraph)
	for id, line := range g.Lines {
		if Texts(g, id, 1000) == nil {
			t.Errorf("%s can't be recorded: %q", id, line.Text)
		}
	}
}
