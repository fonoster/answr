package notes_test

import (
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/fonoster/answr/notes"
	"github.com/fonoster/answr/spec"
)

func words(text string) notes.Note {
	return notes.Note{By: notes.Typed, Words: &notes.Words{Text: text}}
}

func reading(r spec.Reading) notes.Note { return notes.Note{By: notes.Intent, Reading: &r} }

func call(all ...notes.Note) notes.Call {
	var c notes.Call
	for _, n := range all {
		c = c.With(n)
	}
	return c
}

func TestNext(t *testing.T) {
	friday := spec.Reading{Values: []spec.ValueReading{{Entity: "weekday", Value: "friday"}}, Complete: true}
	partial := spec.Reading{Values: friday.Values}
	aside := spec.Reading{Complete: true, Aside: true}
	unheard := notes.Note{By: notes.Typed, Words: &notes.Words{Text: "Friday", Final: true, Unheard: true}}

	afterTurn, first, _ := notes.Next(call(words("a checkup"), reading(aside)), 0)
	if first == nil {
		t.Fatal("the first turn never came")
	}
	for name, c := range map[string]struct {
		call notes.Call
		want *spec.Heard // nil to wait
	}{
		"no notes":                      {call(), nil},
		"words with no reading":         {call(words("Friday")), nil},
		"a reading that isn't complete": {call(words("on Fri"), reading(partial)), nil},
		"a complete reading":            {call(words("Friday"), reading(friday)), &spec.Heard{Text: "Friday", Reading: friday}},
		"an aside":                      {call(words("hold on"), reading(aside)), &spec.Heard{Text: "hold on", Reading: aside}},
		"unheard":                       {call(unheard, reading(friday)), &spec.Heard{Text: "Friday", Unheard: true, Reading: friday}},
		"words that replace others": {
			call(words("on Fri"), reading(partial), words("on Friday"), reading(friday)),
			&spec.Heard{Text: "on Friday", Reading: friday},
		},
		"words after the reading":                      {call(words("on Friday"), reading(friday), words("on Friday at")), nil},
		"nothing after a turn":                         {afterTurn, nil},
		"a second sentence after a turn, not read yet": {afterTurn.With(words("Friday")), nil},
		"a second sentence after a turn": {
			afterTurn.With(words("Friday")).With(reading(friday)), &spec.Heard{Text: "Friday", Reading: friday},
		},
	} {
		after, got, _ := notes.Next(c.call, 0)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", name, got, c.want)
		}
		if !reflect.DeepEqual(after.Notes(), c.call.Notes()) {
			t.Errorf("%s: the notes changed", name)
		}
		if open := after.Words(); got != nil && open != (notes.Words{}) {
			t.Errorf("%s: the next turn starts with %+v", name, open)
		}
	}
}

func TestCall(t *testing.T) {
	inform := func() spec.Reading {
		slot := "day"
		return spec.Reading{
			Intents: []spec.IntentReading{{ID: "inform", Confidence: 1}},
			Values:  []spec.ValueReading{{Entity: "weekday", Slot: &slot, Value: "friday"}},
		}
	}
	first := call(words("one"), words("two"), reading(inform()))
	left, right := first.With(words("left")), first.With(words("right"))
	if first.Words().Text != "two" || len(first.Notes()) != 3 {
		t.Errorf("With changed the first call: %+v", first.Notes())
	}
	if left.Words().Text != "left" || right.Words().Text != "right" {
		t.Errorf("got %q and %q", left.Words().Text, right.Words().Text)
	}

	got := first.Notes()
	got[0].Words.Text = "changed"
	got[2].Reading.Intents[0].ID = "changed"
	got[2].Reading.Values[0].Value = "changed"
	*got[2].Reading.Values[0].Slot = "changed"
	got[1] = words("changed")
	if want := []notes.Note{words("one"), words("two"), reading(inform())}; !reflect.DeepEqual(first.Notes(), want) {
		t.Errorf("changing what Notes gave changed the call: %+v", first.Notes())
	}

	secret := call(words("Bob Smith"), reading(spec.Reading{Values: []spec.ValueReading{{Entity: "person_name", Value: "Bob Smith"}}}))
	for want, handler := range map[string]func(*strings.Builder) slog.Handler{
		`call.notes=2`:       func(b *strings.Builder) slog.Handler { return slog.NewTextHandler(b, nil) },
		`"call":{"notes":2}`: func(b *strings.Builder) slog.Handler { return slog.NewJSONHandler(b, nil) },
	} {
		var log strings.Builder
		slog.New(handler(&log)).Info("a call", "call", secret)
		if out := log.String(); slices.ContainsFunc([]string{"Bob", "Smith", "person_name"}, func(s string) bool { return strings.Contains(out, s) }) || !strings.Contains(out, want) {
			t.Errorf("got %s, want %s", out, want)
		}
	}
}
