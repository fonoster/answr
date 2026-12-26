package compiler

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/fonoster/answr/spec"
)

// The designer changes words, and adds answers and repair. Its answer is made up.
func TestCMP040_TheDesignerWritesTheWords(t *testing.T) {
	a := readAgent(t, dental)
	_, answers := recorded(t, dental)
	const robot = `{"who": "Dana at the desk.", "calls": ["Caller: hi"],
		"lines": {"book_visit.day": {"text": "Which day suits you?"}, "aside.robot": {"text": "I'm the clinic's automated assistant.",
			"closing": [{"text": "I'm an automated assistant. What do you need?", "weight": 1}]},
			"repair.first": {"text": "I'm not sure I followed."}, "repair.day": {"text": "Any weekday is fine."},
			"visit.ask": {"text": "Do you want to move it, or cancel it?"}, "visit.again": {"text": "So, move it or cancel it?"}},
		"intents": {"are_you_a_robot": {"kind": "answer", "description": "Are you a robot?", "line": "aside.robot"}},
		"handlers": {"off_map": [{"then": "live", "say": "repair.first"}, {"then": "end", "say": "common.give_up"}]},
		"questions": {"about_a_visit": {"description": "Has a visit, and doesn't say what for.", "ask": "visit.ask", "again": "visit.again",
			"off_map": [{"then": "live", "say": "repair.first"}]}},
		"steps": {"book_visit": {"day": {"off_map": [{"then": "live", "say": "repair.day"}]},
			"check_availability": {"off_map": [{"then": "live", "say": "repair.first"}]}}}}`
	l := &LLM{Model: "test/one", Dir: t.TempDir(), Ask: &inOrder{answers: []string{answers[0], robot}}}
	_, draft, err := draft(t.Context(), a, l)
	if err != nil {
		t.Fatal(err)
	}
	before := graphOf(t, a, draft)
	graph, written, err := design(t.Context(), a, l, draft)
	if err != nil {
		t.Fatal(err)
	}
	g, err := spec.ParseGraph(graph)
	if err != nil {
		t.Fatal(err)
	}
	if g.Lines["book_visit.day"].Text != "Which day suits you?" || g.Intents["are_you_a_robot"].Line != "aside.robot" ||
		g.Lines["book_visit.time"].Text != before.Lines["book_visit.time"].Text {
		t.Error("the words aren't the designer's, or one that it left out changed")
	}
	if len(g.Handlers.OffMap) != 2 || !slices.Equal(says(g.Handlers.Silence), says(before.Handlers.Silence)) {
		t.Errorf("the handlers: got %+v", g.Handlers)
	}
	steps, old := g.Flows["book_visit"].Steps, before.Flows["book_visit"].Steps
	for i, step := range steps {
		want := map[string]string{"day": "repair.day", "check_availability": "repair.first"}[step.ID]
		if got := strings.Join(says(step.Handlers.OffMap), " "); got != want {
			t.Errorf("the repair of %s: got %q", step.ID, got)
		}
		if step.ID != old[i].ID || step.Call != old[i].Call || !slices.Equal(says(step.Handlers.No), says(old[i].Handlers.No)) {
			t.Errorf("the step %s isn't the one of the draft", step.ID)
		}
	}
	question := g.Flows["about_a_visit"].Steps
	if g.Intents["about_a_visit"].Kind != spec.KindFlow || len(question) != 1 || question[0].Ask != "visit.ask" ||
		strings.Join(says(question[0].Handlers.OffMap), " ") != "repair.first" {
		t.Errorf("the question: got %+v", question)
	}
	// What is mended later is the designed agent.
	if again := graphOf(t, a, written); again.Lines["repair.day"].Text != "Any weekday is fine." {
		t.Error("the draft that is kept has no design")
	}
}

func TestCMP041_WhatTheDesignerCantChange(t *testing.T) {
	a := readAgent(t, dental)
	_, answers := recorded(t, dental)
	for name, c := range map[string]struct{ answer, want string }{
		"a task":                     {`{"flows": {}}`, "flows"},
		"a tool error":               {`{"handlers": {"tool_error": []}}`, "tool_error"},
		"a no at a step":             {`{"steps": {"book_visit": {"confirm": {"no": []}}}}`, "no"},
		"a new task":                 {`{"intents": {"sing": {"kind": "flow", "description": "Sing."}}}`, `/intents/sing: the kind has to be "answer"`},
		"an intent of the draft":     {`{"intents": {"parking": {"kind": "answer", "description": "Parking?", "line": "common.welcome"}}}`, "/intents/parking"},
		"an intent of the program":   {`{"intents": {"repeat": {"kind": "answer", "description": "What?", "line": "common.welcome"}}}`, "/intents/repeat"},
		"what a yes agrees to":       {`{"lines": {"book_visit.confirm.again": {"text": "Shall I book it?"}}}`, "/lines/book_visit.confirm.again"},
		"what an offer offers":       {`{"lines": {"book_visit.check_availability.taken": {"text": "How about {offer_time}?"}}}`, "exactly the values of the draft: {offer_day} {offer_time}"},
		"a question with a taken id": {`{"questions": {"service": {"description": "What?", "ask": "common.welcome", "again": "common.welcome"}}}`, "/questions/service"},
		"a step that isn't there":    {`{"steps": {"book_visit": {"dance": {}}}}`, "/steps/book_visit/dance"},
		"a flow that isn't there":    {`{"steps": {"sing": {"day": {"off_map": []}}}}`, "/steps/sing/day"},
		"a line that nobody wrote":   {`{"handlers": {"off_map": [{"then": "live", "say": "repair.lost"}]}}`, "repair.lost"},
		"a value that isn't known":   {`{"lines": {"book_visit.day": {"text": "What day, {name}?"}}}`, "{name}, which isn't known here"},
		"the greeting of the author": {`{"lines": {"greeting": {"text": "Yo."}}}`, "/lines/greeting"},
	} {
		t.Run(name, func(t *testing.T) {
			ask := &inOrder{answers: append(slices.Clone(answers[:1]), slices.Repeat([]string{c.answer}, 9)...)}
			_, err := Write(t.Context(), a, &LLM{Model: "test/one", Ask: ask, Dir: t.TempDir()})
			if !errors.Is(err, ErrStillWrong) || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got %v", err)
			}
		})
	}
}

func says(branches []spec.Branch) (lines []string) {
	for _, b := range branches {
		lines = append(lines, b.Say)
	}
	return lines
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
