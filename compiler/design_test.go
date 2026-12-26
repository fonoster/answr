package compiler

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"slices"
	"strings"
	"testing"

	"github.com/fonoster/answr/internal/jsonpatch"
	"github.com/fonoster/answr/spec"
)

// The steps, in the order in which they are asked.
const (
	stepBrief = iota
	stepSituations
	stepWords
	stepReplies
	stepPhrases // the first one
)

// designed has the recorded answers of the designer, one of them maybe changed. It gives the first problem.
func designed(a *spec.Agent, answers []string) (*designer, []byte, error) {
	d := &designer{agent: a}
	if err := read(jsontext.Value(answers[stepBrief]), &d.brief, d.checkBrief); err != nil {
		return nil, nil, err
	}
	if err := read(jsontext.Value(answers[stepSituations]), &d.plan, d.checkPlan); err != nil {
		return nil, nil, err
	}
	if err := read(jsontext.Value(answers[stepWords]), &d.words, d.checkWords); err != nil {
		return nil, nil, err
	}
	if err := read(jsontext.Value(answers[stepReplies]), &d.replies, d.checkReplies); err != nil {
		return nil, nil, err
	}
	draft, err := d.compose()
	if err != nil {
		return nil, nil, err
	}
	graph, err := assemble(a, draft)
	return d, graph, d.placed(err)
}

func TestCMP042_WhatTheDesignerIsTold(t *testing.T) {
	a := readAgent(t, dental)
	_, answers := recorded(t, dental)
	for _, c := range []struct {
		name            string
		step            int
		op, path, value string
		want            string
	}{
		{"a tool that nothing uses", stepBrief, "remove", "/lookups/first_free", "", `nothing uses the tool "first_opening"`},
		{"a tool before its facts", stepBrief, "replace", "/goals/book/steps", `["service", "day", "check_availability", "time", "visit_name"]`,
			`check_availability needs "time", and no fact before it gives that`},
		{"a goal that ends with a lookup", stepBrief, "replace", "/goals/book/ends", `"find_visit"`, `"find_visit" is no tool that changes something`},
		{"one question as two lookups", stepBrief, "add", "/lookups/when_is_it", `{"wants": "When is it?", "facts": ["visit_name"], "tool": "find_visit"}`,
			"has the same tool and the same facts, so they are one"},
		{"words that the prompt doesn't have", stepBrief, "replace", "/answers/parking/quotes", `["Parking is free on Mars."]`, "word for word"},
		{"a goal without a situation", stepSituations, "remove", "/situations/move", "", `the goal or lookup "move" is missing`},
		{"a name that stays", stepSituations, "remove", "/situations/for_someone_else/clears", "", "visit_name can be about somebody else, and nothing clears it"},
		{"a control as a situation", stepSituations, "add", "/situations/repeat", `{"means": "Again?"}`, "it needs another id"},
		{"a value that no tool has", stepWords, "add", "/entities/service/values/braces", `{"say": "braces"}`, "braces"},
		{"a field without a slot", stepWords, "remove", "/slots/offer_day", "", `"offer_day" is missing`},
		{"an outcome without a reply", stepReplies, "remove", "/outcomes/check_availability.full", "", `"check_availability.full" is missing`},
		{"a reply that may not fit", stepReplies, "add", "/situations/parking/0/at", `["book"]`, "the last one, and only that"},
		{"a moment that doesn't exist", stepReplies, "add", "/situations/parking/0/not", `["mars"]`, `outcome or fact "mars"`},
		{"an offer without its question", stepReplies, "add", "/situations/parking/0/offer", `{"day": "monday"}`, "/asks/day: parking offers a value for it"},
		{"a value too early", stepReplies, "replace", "/situations/parking/0/say", `"Free on {day}."`, "It is situations.parking[0].say of the replies"},
		{"a line that is missing", stepReplies, "remove", "/always/give_up", "", `"give_up" is missing`},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := jsonpatch.Patch{Op: c.op, Path: jsontext.Pointer(c.path)}
			if c.value != "" {
				if err := json.Unmarshal([]byte(c.value), &p.Value); err != nil {
					t.Fatal(err)
				}
			}
			wrong, err := jsonpatch.Apply(jsontext.Value(answers[c.step]), p)
			if err != nil {
				t.Fatal(err)
			}
			all := slices.Clone(answers)
			all[c.step] = string(wrong)
			if _, _, err := designed(a, all); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got %v", err)
			}
		})
	}
}

func TestCMP043_NoMoreSituationsThanCanBeToldApart(t *testing.T) {
	a := readAgent(t, dental)
	_, answers := recorded(t, dental)
	d, _, err := designed(a, answers)
	if err != nil {
		t.Fatal(err)
	}
	if d.most() != 50 {
		t.Fatalf("%d for %d goals", d.most(), len(d.brief.Goals))
	}
	for i := range d.most() + 1 - len(d.plan.Situations) {
		d.plan.Situations["more_"+string(rune('a'+i))] = situation{Means: "More."}
	}
	if err := d.checkPlan(); !strings.Contains(err.Error(), "there are 51, and at most 50") {
		t.Errorf("got %v", err)
	}
}

func TestCMP044_AReplyForAMoment(t *testing.T) {
	a := readAgent(t, dental)
	_, answers := recorded(t, dental)
	d, _, err := designed(a, answers)
	if err != nil {
		t.Fatal(err)
	}
	d.replies.Outcomes["check_availability.open"] = []told{
		{Moment: spec.Moment{At: []string{"move"}}, Say: "In move."},
		{Moment: spec.Moment{At: []string{"cancel", "parking"}}, Say: "After parking."},
		{Say: "Usual."},
	}
	draft, err := d.compose()
	if err != nil {
		t.Fatal(err)
	}
	g := graphOf(t, a, draft)
	if l := g.Lines["move.check_availability.open"]; l.Text != "In move." || l.Cases != nil {
		t.Errorf("in the flow itself: got %+v", l)
	}
	l := g.Lines["book.check_availability.open"]
	if l.Text != "Usual." || len(l.Cases) != 1 || !slices.Equal(l.Cases[0].At, []string{"parking"}) || g.Lines[l.Cases[0].Line].Text != "After parking." {
		t.Errorf("in another flow: got %+v", l)
	}
	// What the lookup finds is there for the booking that a yes starts.
	found, _ := g.Tools["first_opening"].Outcomes.Get("found")
	if found.Fields["first_time"].Slot != "time" || g.Flows["first_free"].Steps[1].On["found"].Asks.Yes != "book" {
		t.Errorf("got %+v", found)
	}
	if s := g.Slots["visit_name"]; s.From != "caller_name" || s.Keep != spec.KeepCall || g.Slots["day"].Keep != spec.KeepTask {
		t.Errorf("got %+v", s)
	}

	d.replies.Outcomes["check_availability.open"][1].Clears = []string{"day"}
	if _, err := d.compose(); err == nil || !strings.Contains(err.Error(), "only the words can be for a moment") {
		t.Errorf("a moment that changes the task: got %v", err)
	}
}

func graphOf(t *testing.T, a *spec.Agent, draft []byte) *spec.Graph {
	t.Helper()
	data, err := assemble(a, draft)
	if err != nil {
		t.Fatal(err)
	}
	g, err := spec.ParseGraph(data)
	if err != nil {
		t.Fatal(err)
	}
	return g
}
