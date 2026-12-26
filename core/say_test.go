package core

import (
	"strings"
	"testing"

	"github.com/fonoster/answr/spec"
)

func TestRenderText(t *testing.T) {
	for _, c := range []struct {
		text  string
		value any
		want  string
	}{
		{"for {x} people", 12000000000.0, "For 12000000000 people"},
		{"{x} people", 2.0, "2 people"},
		{"¿{x}?", "élena", "¿Élena?"},
		{"insured: {x}", true, "Insured: yes"},
	} {
		tr := &turn{graph: &spec.Graph{
			Entities: map[string]spec.Entity{"e": {Values: map[string]spec.EntityValue{"true": {Say: "yes"}}}},
			Slots:    map[string]spec.Slot{"x": {Entity: "e"}},
			Lines:    map[string]spec.Line{"line": {Text: c.text}},
		}}
		tr.fill("x", c.value)
		if got := tr.render("line").Text; got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

// TestWordings has the lines whose values matter: a yes can't agree to something that wasn't said.
func TestWordings(t *testing.T) {
	tr := &turn{graph: &spec.Graph{
		Policy: spec.Policy{Variety: 0.7},
		Slots:  map[string]spec.Slot{"day": {}, "name": {}},
		Lines: map[string]spec.Line{"confirm": {Text: "{day} for {name}?", Ways: []spec.Way{
			{Text: "Shall I book it?", Weight: 90}, {Text: "{day}?", Weight: 80}, {Text: "for {name}, {day}?", Weight: 10},
		}}},
	}}
	said := func(day string) string {
		tr.fill("day", day)
		tr.fill("name", "Ana")
		tr.say("confirm")
		return tr.effects[len(tr.effects)-1].(spec.Say).Text
	}
	for i, c := range [][2]string{
		{"Friday", "Friday for Ana?"}, {"Monday", "Monday for Ana?"}, {"Friday", "For Ana, Friday?"}, {"Friday", "Friday for Ana?"},
	} {
		if got := said(c[0]); got != c[1] {
			t.Errorf("%d: got %q, want %q", i, got, c[1])
		}
	}
}

// A voice with only recordings must never be asked for a text that has none: the caller would hear nothing.
func TestOnlyRecorded(t *testing.T) {
	g := loadGraph(t, dentalGraph)
	const line = "book_visit.do_book_visit.booked"
	only := OnlyRecorded(g, func(text string) bool { return !strings.HasPrefix(text, "That's booked, Friday") })
	if n := len(only.Lines[line].Closing); n != len(g.Lines[line].Closing)-1 {
		t.Errorf("%d wordings are left", n)
	}
	if none := OnlyRecorded(g, func(string) bool { return false }); len(none.Lines[line].Closing) != 0 || none.Lines[line].Text == "" {
		t.Errorf("got %+v", none.Lines[line])
	}
	if len(g.Lines[line].Closing) != 3 {
		t.Error("the graph itself changed")
	}
}

// Where a voice has recordings, a wording that would start later is only said when all the recorded ones were.
func TestRecordedWordingsGoFirst(t *testing.T) {
	g := loadGraph(t, dentalGraph)
	const line, only = "book_visit.name", "Can I get your first and last name?"
	g.Recorded = func(text string) bool { return text == only }
	for seed := range int64(20) {
		turn := turn{graph: g, state: spec.State{Seed: seed}}
		turn.say(line)
		turn.say(line)
		if first, second := turn.state.Reply[0].Text, turn.state.Reply[1].Text; first != only || second == only {
			t.Errorf("seed %d: %q, then %q", seed, first, second)
		}
	}
}
