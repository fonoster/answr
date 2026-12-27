package main

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/fonoster/answr/compiler"
	"github.com/fonoster/answr/internal/limit"
	"github.com/fonoster/answr/nlu"
	"github.com/fonoster/answr/spec"
)

// built is what a run did, besides the bundle. All but start is only for compile.
type built struct {
	start    time.Time
	improved *compiler.Improved
	mended   *compiler.Mended
	llm      *compiler.LLM
}

// maxWeak is how many weak intents the summary names.
const maxWeak = 5

// maxAlike is how many pairs of intents that are too alike the warning names.
const maxAlike = 5

// summary shows what is in a bundle, and how well it understands. Every number comes from the bundle or the run.
func (c command) summary(path string, s *compiler.Source, p *compiler.Packed, b *spec.Bundle, run built) {
	fmt.Fprintf(c.out, "%s is ready (%s, %d s)\n\n", path, megabytes(len(p.Bundle)), int(time.Since(run.start).Seconds()+0.5))
	row := func(name, format string, args ...any) {
		fmt.Fprintf(c.out, "  %-13s %s\n", name, fmt.Sprintf(format, args...))
	}

	phrases := 0
	for intent, x := range s.Examples {
		if intent != spec.OffMap {
			phrases += len(x.Train) + len(x.Alone)
		}
	}
	row("Understands", "%s, from %s", count(len(s.Examples)-1, "intent"), count(phrases, "phrase"))
	row("", "%s more for what it should not act on", number(len(s.Examples[spec.OffMap].Train)))
	if i := run.improved; i != nil && i.Rounds > 0 {
		row("Improved", "in %s: %d%% right before, and %d%% after", count(i.Rounds, "round"), percent(i.First.Right, i.First), percent(i.Last.Right, i.Last))
	}
	tested := nlu.ScoreOf(p.Tested)
	if tested.Total() > 0 {
		right, unsure, wrong := shares(tested)
		row("Tested on", "%s: %d%% right, %d%% unsure, %d%% wrong", count(tested.Total(), "other phrase"), right, unsure, wrong)
	}
	weak := compiler.Weak(p.Learned)
	name := "Weakest"
	for _, w := range weak[:min(maxWeak, len(weak))] {
		text := fmt.Sprintf("%s, %d%% right", w.Name, percent(w.Score.Right, w.Score))
		if w.Taken != "" {
			text += ", taken for " + w.Taken
		}
		row(name, "%s", text)
		name = ""
	}

	row("Does", "%s, with %s", count(len(b.Graph.Flows), "task"), count(len(b.Graph.Tools), "tool"))
	wordings := 0
	for _, line := range b.Graph.Lines {
		wordings += 1 + len(line.Ways) + len(line.Closing)
	}
	row("Says", "%s, in %s", count(len(b.Graph.Lines), "line"), count(wordings, "wording"))
	if b.Speech != nil {
		texts, recorded, live := compiler.CountTexts(b)
		row("Recorded", "%s of %s", number(recorded), count(texts, "text"))
		if more := len(b.Clips) - recorded; more > 0 {
			row("", "%s more for other wordings", number(more))
		}
		if live > 0 {
			row("", "%s always spoken live", count(live, "line"))
		}
	}
	if m := run.mended; m != nil {
		row("Calls", "%d of %s passed", compiler.Passed(m.Results), count(len(m.Results), "scripted call"))
		if first := compiler.Passed(m.First); first < compiler.Passed(m.Results) {
			row("", "%d before the LLM mended the agent", first)
		}
	}
	if l := run.llm; l != nil && l.Asked == 0 {
		row("LLM", "saved answers, which cost nothing")
	} else if l != nil {
		row("LLM", "%s, %s tokens in, %s out, at most $%.2f",
			count(l.Asked, "question"), number(l.Used.InputTokens), number(l.Used.OutputTokens), l.Spent)
	}
	if !compiler.Good(tested) {
		fmt.Fprintf(c.err, "warning: it understands less than the target, which is %d%% right and at most %d%% wrong\n",
			compiler.MinRight, compiler.MaxWrong)
	}
	advice := "In the prompt, say how the two differ. If they mean the same to the agent, say that they are one."
	if run.llm == nil { // retrain, which reads no prompt
		advice = "In " + compiler.ExamplesPath + ", make the phrases of the two differ more. If they mean the same to the agent, merge them,\n" +
			"also in " + compiler.GraphPath + "."
	}
	c.warnAlike(compiler.Alike(p.Learned, b.Graph.Intents), advice)
}

// warnAlike names the pairs of intents that are too alike, with what was mistaken, and the advice of the command.
func (c command) warnAlike(alike []compiler.AlikePair, advice string) {
	if len(alike) == 0 {
		return
	}
	fmt.Fprintf(c.err, "warning: %s of intents too alike, so the agent can take one for the other:\n", count(len(alike), "pair"))
	for _, p := range alike[:min(maxAlike, len(alike))] {
		fmt.Fprintf(c.err, "\n  %s and %s: %d of %d phrases mixed up\n", p.A, p.B, p.Mixed, p.Total)
		for _, r := range p.Mistaken {
			fmt.Fprintf(c.err, "    %q is %s, and looked like %s\n", limit.Short(r.Text), r.Want, r.Nearest)
		}
	}
	if more := len(alike) - maxAlike; more > 0 {
		fmt.Fprintf(c.err, "\n  and %s\n", count(more, "more pair"))
	}
	fmt.Fprintf(c.err, "\n%s\nThis finds only the clearest pairs, so there can be others.\n", advice)
}

func percent(n int, of nlu.Score) int { return (200*n + of.Total()) / (2 * of.Total()) }

// shares are the three percentages, rounded so that they make 100. What is left goes to the largest fractions, and the worst comes first.
func shares(s nlu.Score) (right, unsure, wrong int) {
	type part struct {
		n  int
		to *int
	}
	parts := []part{{s.Wrong, &wrong}, {s.Unsure, &unsure}, {s.Right, &right}}
	left := 100
	for _, p := range parts {
		*p.to = 100 * p.n / s.Total()
		left -= *p.to
	}
	slices.SortStableFunc(parts, func(a, b part) int {
		return cmp.Compare(100*b.n%s.Total(), 100*a.n%s.Total())
	})
	for _, p := range parts[:left] {
		*p.to++
	}
	return right, unsure, wrong
}

func megabytes(size int) string { return fmt.Sprintf("%.1f MB", float64(size)/1e6) }

// number writes 1607 as 1,607.
func number(n int) string {
	digits := strconv.Itoa(n)
	var b strings.Builder
	for i, d := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(d)
	}
	return b.String()
}
