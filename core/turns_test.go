package core

import (
	"slices"
	"testing"

	"github.com/fonoster/answr/internal/jsonpatch"
	"github.com/fonoster/answr/spec"
)

// TestTurns has turns the numbered cases don't show. Each one wants the lines and tools of its last event.
func TestTurns(t *testing.T) {
	day := func(v string) spec.ValueReading { return spec.ValueReading{Entity: "weekday", Value: v} }
	at := func(v string) spec.ValueReading { return spec.ValueReading{Entity: "time", Value: v} }
	result := func(call, outcome string, fields map[string]any) spec.ToolResult {
		return spec.ToolResult{Call: call, Outcome: outcome, Fields: fields}
	}
	start := spec.Start{Date: "2026-12-21"}
	bookFriday := sentence([]string{"book"}, day("friday"), at("09:00"))
	offerMonday := result("c1", "taken", map[string]any{"day": "monday", "time": "10:30"})

	for _, c := range []struct {
		title  string
		change []jsonpatch.Patch
		events []spec.Event
		want   []string
	}{
		{"naming what was offered accepts the whole offer", nil,
			[]spec.Event{start, bookFriday, offerMonday, sentence([]string{"inform"}, at("10:30"))},
			[]string{"book.name"}},
		{"a yes with the refused time isn't a yes", nil,
			[]spec.Event{start, bookFriday, offerMonday, sentence([]string{"affirm"}, at("09:00"))},
			[]string{"book.taken.again"}},
		{"the time we already had answers an offer that would replace it",
			[]jsonpatch.Patch{{Op: "add", Path: "/flows/opening/steps/0", Value: map[string]any{"id": "time", "collect": "time", "ask": "book.time", "invalid": "book.time.invalid"}}},
			[]spec.Event{start, sentence([]string{"opening"}, day("friday"), at("11:00")),
				result("c1", "last_one", map[string]any{"time": "09:00"}), sentence([]string{"inform"}, at("11:00"))},
			[]string{"common.anything_else"}},
		{"after a lookup, a question of a branch comes back in its own words", nil,
			[]spec.Event{start, bookFriday, result("c1", "full", nil), sentence([]string{"opening"}),
				sentence([]string{"book"})},
			[]string{"book.full"}},
		{"after a lookup, an open offer is asked again without a new call", nil,
			[]spec.Event{start, bookFriday, offerMonday, sentence([]string{"opening"}, day("tuesday")),
				result("c2", "found", map[string]any{"time": "09:00"})},
			[]string{"opening.found", "book.taken.again"}},
		{"a lookup asked for while stopping a task doesn't come back to it", nil,
			[]spec.Event{start, bookFriday, sentence([]string{"stop_task", "opening"}, day("friday")),
				result("c2", "found", map[string]any{"time": "09:00"})},
			[]string{"opening.found", "common.anything_else"}},
		{"a repeat with nothing to repeat asks the open question",
			[]jsonpatch.Patch{{Op: "remove", Path: "/completed/on/affirm/say"}},
			[]spec.Event{start, sentence([]string{"hours"}), sentence([]string{"affirm"}), sentence([]string{"repeat"})},
			[]string{"common.anything_else"}},
	} {
		t.Run(c.title, func(t *testing.T) {
			g := loadGraph(t, cases+"/graphs/visits.json", c.change...)
			var s spec.State
			var last []spec.Effect
			for i, e := range c.events {
				next, effects, err := pureStep(t, g, s, e)
				if err != nil {
					t.Fatalf("event %d: %v", i, err)
				}
				s, last = saveAndLoad(t, next), effects
			}
			if got := names(last); !slices.Equal(got, c.want) {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

// TestStepsRunAgain goes from nine to eleven and back. A step that ran again since has to run once more.
func TestStepsRunAgain(t *testing.T) {
	g := loadGraph(t, cases+"/graphs/trips.json")
	from, to := "from", "to"
	at := func(v string) spec.ValueReading { return spec.ValueReading{Entity: "time", Value: v} }
	runs := func(call string) spec.ToolResult { return spec.ToolResult{Call: call, Outcome: "runs"} }
	var s spec.State
	for _, turn := range []struct {
		event spec.Event
		want  string
	}{
		{spec.Start{Date: "2026-12-21", Context: spec.Values{"account": "4417"}}, "greeting"},
		{sentence([]string{"trip"}, spec.ValueReading{Entity: "city", Slot: &from, Value: "boston"},
			spec.ValueReading{Entity: "city", Slot: &to, Value: "austin"}, at("09:00")), "check_route"},
		{runs("c1"), "trip.confirm"},
		{sentence([]string{"affirm"}), "reserve"},
		{spec.ToolResult{Call: "c2", Outcome: "sold_out", Fields: map[string]any{"next": "10:30"}}, "trip.sold_out"},
		{sentence([]string{"inform"}, at("11:00")), "check_route"},
		{runs("c3"), "trip.confirm"},
		{sentence([]string{"deny"}, at("09:00")), "check_route"},
		{runs("c4"), "trip.confirm"},
	} {
		next, effects, err := pureStep(t, g, s, turn.event)
		if err != nil {
			t.Fatal(err)
		}
		if got := names(effects); !slices.Equal(got, []string{turn.want}) {
			t.Fatalf("got %v, want %s", got, turn.want)
		}
		s = saveAndLoad(t, next)
	}
}
