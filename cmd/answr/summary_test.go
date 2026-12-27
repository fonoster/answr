package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fonoster/answr/compiler"
	"github.com/fonoster/answr/evals"
	"github.com/fonoster/answr/nlu"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/spec"
)

func TestShares(t *testing.T) {
	for _, c := range []struct {
		score                nlu.Score
		right, unsure, wrong int
	}{
		{nlu.Score{Right: 199, Wrong: 1}, 99, 0, 1}, // both are half a percent away
		{nlu.Score{Right: 1, Unsure: 1, Wrong: 1}, 33, 33, 34},
		{nlu.Score{Right: 402, Unsure: 57, Wrong: 13}, 85, 12, 3},
		{nlu.Score{Right: 7}, 100, 0, 0},
	} {
		right, unsure, wrong := shares(c.score)
		if right != c.right || unsure != c.unsure || wrong != c.wrong {
			t.Errorf("%+v: got %d, %d and %d, want %d, %d and %d", c.score, right, unsure, wrong, c.right, c.unsure, c.wrong)
		}
	}
}

func TestCMP028_TheSummary(t *testing.T) {
	results := func(want, got, nearest string, n int) (all []nlu.Result) {
		for range n {
			all = append(all, nlu.Result{Want: want, Got: got, Nearest: nearest})
		}
		return all
	}
	learned := append(results("hours", "hours", "hours", 3), results("hours", spec.OffMap, "book", 2)...)
	learned = append(append(learned, results("book", "book", "book", 20)...), results(spec.OffMap, spec.OffMap, spec.OffMap, 4)...)
	s := &compiler.Source{Examples: nlu.Examples{
		"hours": {Train: make([]string, 1200)}, "book": {Train: make([]string, 34)}, spec.OffMap: {Train: make([]string, 4)},
	}}
	p := &compiler.Packed{Bundle: make([]byte, 3_140_000), Learned: learned,
		Tested: append(append(results("hours", "hours", "hours", 5), results("hours", spec.OffMap, "hours", 2)...), results("book", "hours", "hours", 1)...)}
	b := &spec.Bundle{Speech: &spec.Speech{Voice: "a/b"}, Clips: map[string][]byte{spec.ClipID("a/b", "Hi."): nil, "a wording with a value": nil}, Graph: &spec.Graph{
		Policy: spec.Policy{Variety: 1},
		Flows:  map[string]spec.Flow{"book": {}}, Tools: map[string]spec.Tool{"check": {}, "book": {}},
		Lines: map[string]spec.Line{"hi": {Text: "Hi.", Ways: []spec.Way{{Text: "Hello."}, {Text: "Hey."}}}, "bye": {Text: "Bye."}},
	}}
	failed := evals.Result{Failure: &evals.Failure{}}
	run := built{
		start:    time.Now(),
		improved: &compiler.Improved{Rounds: 2, First: nlu.Score{Right: 7, Unsure: 3}, Last: nlu.Score{Right: 8, Unsure: 2}},
		mended:   &compiler.Mended{First: []evals.Result{failed, failed, {}}, Results: []evals.Result{failed, {}, {}}},
		llm:      &compiler.LLM{Asked: 12, Used: providers.Usage{InputTokens: 1234567, OutputTokens: 890}, Spent: 1.236},
	}
	var out, warning strings.Builder
	command{out: &out, err: &warning}.summary("shop.answr", s, p, b, run)
	const want = `shop.answr is ready (3.1 MB, 0 s)

  Understands   2 intents, from 1,234 phrases
                4 more for what it should not act on
  Improved      in 2 rounds: 70% right before, and 80% after
  Tested on     8 other phrases: 62% right, 25% unsure, 13% wrong
  Weakest       hours, 60% right, taken for book
  Does          1 task, with 2 tools
  Says          2 lines, in 4 wordings
  Recorded      1 of 4 texts
                1 more for other wordings
  Calls         2 of 3 scripted calls passed
                1 before the LLM mended the agent
  LLM           12 questions, 1,234,567 tokens in, 890 out, at most $1.24
`
	if out.String() != want {
		t.Errorf("got\n%s\nwant\n%s", out.String(), want)
	}
	if !strings.Contains(warning.String(), "the target, which is 90% right and at most 2% wrong") {
		t.Errorf("got the warning %q", warning.String())
	}
	for line := range strings.Lines(out.String()) {
		if len(line) > 80 {
			t.Errorf("%d columns: %s", len(line), line)
		}
	}
}

func TestCMP031_WarnsOfIntentsThatAreTooAlike(t *testing.T) {
	var out, warning strings.Builder
	c := command{out: &out, err: &warning}
	c.warnAlike(nil)
	if warning.String() != "" {
		t.Errorf("without any it says %q", warning.String())
	}
	alike := []compiler.AlikePair{{A: "start", B: "stop", Mixed: 27, Total: 48, Mistaken: []nlu.Result{
		{Text: "¿me mandan \"papel\"?", Want: "start", Nearest: "stop"}, {Text: "no more paper", Want: "stop", Nearest: "start"}}}}
	const pair = `
  start and stop: 27 of 48 phrases mixed up
    "¿me mandan \"papel\"?" is start, and looked like stop
    "no more paper" is stop, and looked like start
`
	const advice = `
Merge two that mean the same to the agent. Otherwise make their descriptions and phrases differ more.
This finds only the clearest pairs, so there can be others.
`
	for n, want := range map[int]string{
		1: "warning: 1 pair of intents too alike, so the agent can take one for the other:\n" + pair + advice,
		7: "warning: 7 pairs of intents too alike, so the agent can take one for the other:\n" + strings.Repeat(pair, 5) + "\n  and 2 more pairs\n" + advice,
	} {
		warning.Reset()
		c.warnAlike(slices.Repeat(alike, n))
		if warning.String() != want {
			t.Errorf("got\n%s\nwant\n%s", warning.String(), want)
		}
	}
	if out.String() != "" {
		t.Errorf("stdout has %q", out.String())
	}
}
