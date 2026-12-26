package compiler

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/fonoster/answr/evals"
	"github.com/fonoster/answr/spec"
)

// scripted plays as many calls as it has numbers, and says that the first so many of them pass.
type scripted struct {
	passed []int
	played []*Source
}

func (p *scripted) play(_ context.Context, s *Source) ([]evals.Result, error) {
	results := make([]evals.Result, 5)
	for i := range results {
		results[i].Ref = string(rune('a' + i))
		if i >= p.passed[len(p.played)] {
			results[i].Failure = &evals.Failure{Heard: "nothing on Mars?", Expected: "a reply", Got: "no reply"}
			results[i].Call = []string{"Caller: nothing on Mars?", "  understood as: goodbye"}
		}
	}
	p.played = append(p.played, s)
	return results, nil
}

func TestCMP023_MendsWhatFailsAndKeepsTheBest(t *testing.T) {
	a, dir := readAgent(t, dental), t.TempDir()
	_, answers := recorded(t, dental)
	first, err := Write(t.Context(), a, &LLM{Model: "test/one", Ask: &inOrder{answers: answers}, Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	const pardon = `{"why": "It was unclear.", "graph": {"lines": {"common.not_understood": {"text": "Pardon?"}}}}`
	const sorry = `{"graph": {"lines": {"common.not_understood": {"text": "Sorry?"}}}}`
	const badLine = `{"graph": {"lines": {"common.not_understood": null}}}`
	line := func(s *Source) string {
		g, err := spec.ParseGraph(s.Files[GraphPath])
		if err != nil {
			t.Fatal(err)
		}
		return g.Lines["common.not_understood"].Text
	}
	old := line(first)
	for name, c := range map[string]struct {
		answers []string
		passed  []int // in each round, the one before the LLM is asked included
		want    string
		asked   int
		stopped error
	}{
		"nothing fails":               {nil, []int{5}, old, 0, nil},
		"mended at once":              {[]string{pardon}, []int{3, 5}, "Pardon?", 1, nil},
		"better twice":                {[]string{pardon, sorry}, []int{3, 4, 5}, "Sorry?", 2, nil},
		"no more than two rounds":     {[]string{pardon, sorry, pardon}, []int{1, 2, 3}, "Sorry?", 2, nil},
		"the second is worse":         {[]string{pardon, sorry}, []int{3, 4, 3}, "Pardon?", 2, nil},
		"the first is no better":      {[]string{pardon, sorry}, []int{3, 3, 4}, "Sorry?", 2, nil},
		"neither is better":           {[]string{pardon, sorry}, []int{3, 2, 3}, old, 2, nil},
		"an answer that breaks it":    {[]string{badLine, pardon}, []int{3, 5}, "Pardon?", 2, nil},
		"an LLM that is always wrong": {slices.Repeat([]string{badLine}, 5), []int{3}, old, 5, ErrStillWrong},
	} {
		t.Run(name, func(t *testing.T) {
			p, ask, dir := &scripted{passed: c.passed}, &inOrder{answers: c.answers}, t.TempDir()
			got, err := Mend(t.Context(), a, &LLM{Model: "test/one", Ask: ask, Dir: dir}, first, p.play)
			if err != nil {
				t.Fatal(err)
			}
			if line(got.Source) != c.want || len(ask.asked) != c.asked || len(p.played) != len(c.passed) || !errors.Is(got.Stopped, c.stopped) {
				t.Errorf("got %q after %d questions and %d rounds, and %v", line(got.Source), len(ask.asked), len(p.played), got.Stopped)
			}
			if want := slices.Max(c.passed); Passed(got.Results) != want || Passed(got.First) != c.passed[0] {
				t.Errorf("%d calls passed, and %d at first", Passed(got.Results), Passed(got.First))
			}
			for i, r := range ask.asked {
				text := r.Messages[0].Text
				if !strings.Contains(text, "understood as: goodbye") || !strings.Contains(r.System, "Mend the cause") || strings.Contains(text, "Safia Bennett") {
					t.Errorf("question %d is %s", i, text)
				}
			}
			if name == "the first is no better" {
				if text := ask.asked[1].Messages[0].Text; !strings.Contains(text, "3 calls passed with it, and 3 without it") || !strings.Contains(text, "Pardon?") {
					t.Error("the second question doesn't tell what was tried")
				}
			}

			// The same again, from what is recorded.
			again, err := Mend(t.Context(), a, &LLM{Model: "test/one", Dir: dir}, first, (&scripted{passed: c.passed}).play)
			if err != nil || line(again.Source) != c.want {
				t.Errorf("from what is recorded: got %q, %v", line(again.Source), err)
			}
		})
	}

	p := &scripted{passed: []int{3}}
	got, err := Mend(t.Context(), a, &LLM{Model: "test/one", Dir: t.TempDir()}, first, p.play)
	if err != nil || got.Source != first || !errors.Is(got.Stopped, ErrNotRecorded) {
		t.Errorf("nothing is recorded: got %v and %v", got.Stopped, err)
	}
	if line(first) != old {
		t.Error("the first source changed")
	}
}

func TestCMP024_WhatAMendCanChange(t *testing.T) {
	a := readAgent(t, dental)
	first, err := Write(t.Context(), a, &LLM{Model: a.Build.LLM, Dir: dental + "/recorded"})
	if err != nil {
		t.Fatal(err)
	}
	gone := first.Examples["parking"].Train[0]
	got, err := first.patched(a, []byte(`{
		"graph": {"intents": {"parking": null, "pets": {"kind": "answer", "description": "Are pets welcome?", "line": "answer.pets"}},
			"lines": {"answer.pets": {"text": "Sorry, no pets."}},
			"completed": {"say": "common.anything_else", "on": {"deny": {"then": "end", "say": "goodbye"},
				"thanks": {"then": "stay", "say": "common.welcome"}, "affirm": {"then": "stay", "say": "common.how_help"}}}},
		"sentences": {"pets": {"add": ["can I bring my dog", "are cats fine", "do you mind a dog", "is my parrot welcome", "any rule on pets"]},
			"off_map": {"add": ["`+gone+` for a hippo"]}, "address": {"drop": ["`+first.Examples["address"].Train[0]+`"]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	g, err := spec.ParseGraph(got.Files[GraphPath])
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := g.Intents["parking"]; ok || g.Lines["answer.pets"].Text != "Sorry, no pets." || g.Completed.On["thanks"].Then != spec.ThenStay {
		t.Errorf("got the graph %s", got.Files[GraphPath])
	}
	said := func(s *Source, intent string) int { return len(s.Examples[intent].Train) }
	if said(got, "parking") != 0 || said(got, "pets") != 5 || said(got, "address") != said(first, "address")-1 ||
		said(got, spec.OffMap) != said(first, spec.OffMap)+1 {
		t.Errorf("got the sentences %v", got.Examples)
	}
	if _, err := Read(got.Files); err != nil {
		t.Error(err)
	}
	for answer, want := range map[string]string{
		`{"draft": {}}`:            "draft",
		`{"graph": {"tools": {}}}`: "tools",
		`{"sentences": {"petz": {"add": ["can I bring my dog"]}}}`:                                               `no intent "petz"`,
		`{"graph": {"intents": {"pets": {"kind": "answer", "description": "Pets?", "line": "answer.parking"}}}}`: `0 sentences for the intent "pets"`,
		`{"graph": {"flows": {"cancel_visit": null}}}`:                                                           "cancel_visit",
	} {
		if _, err := first.patched(a, []byte(answer)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", answer, err, want)
		}
	}
}
