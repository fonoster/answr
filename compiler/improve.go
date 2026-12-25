package compiler

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/fonoster/answr/internal/limit"
	"github.com/fonoster/answr/nlu"
	"github.com/fonoster/answr/spec"
)

//go:embed prompts/improve.md
var improvePrompt string

// The target of what a classifier understands, of a hundred sentences that it wasn't trained on. Missing it is no error.
const (
	MinRight = 90
	MaxWrong = 2
)

const (
	weakAtOnce = 10 // intents that the LLM gets in one round
	perWeak    = 25 // sentences that it writes for each
	missesOf   = 6  // sentences of each that it sees
	leastGain  = 2  // in a thousand sentences, for another round
)

// Improved is what became of the sentences of a source.
type Improved struct {
	*Source
	First, Last nlu.Score // of the sentences that the source had at first, by classifiers that weren't trained on them
	Rounds      int       // that helped
	Stopped     error     // why there were no more rounds, when it is neither the target nor a round that didn't help
}

// Good says that a score reaches the target.
func Good(s nlu.Score) bool {
	return 100*s.Right >= MinRight*s.Total() && 100*s.Wrong <= MaxWrong*s.Total()
}

// costOf counts a wrong intent as three misses, as the thresholds do.
func costOf(s nlu.Score) int { return s.Unsure + 3*s.Wrong }

// Improve has the LLM write more sentences for the intents that are taken for another one. It stops at the target, when a round
// doesn't help, and at the limit of what l may spend. What the LLM can't do is no error, as in Mend.
func Improve(ctx context.Context, a *spec.Agent, l *LLM, s *Source, e nlu.Embedder) (*Improved, error) {
	_, results, err := nlu.Learn(ctx, e, s.Examples)
	if err != nil {
		return nil, err
	}
	// Every round is scored on the same sentences. Those that a round adds would make it look better or worse than it is.
	first := map[string]bool{}
	for _, r := range results {
		first[r.Text] = true
	}
	g, err := spec.ParseGraph(s.Files[GraphPath])
	if err != nil {
		return nil, err
	}
	agent, err := about(a)
	if err != nil {
		return nil, err
	}
	system := improvePrompt + "\n<guide>\n" + phrasePrompt + "</guide>\n"
	score := nlu.ScoreOf(results)
	best := &Improved{Source: s, First: score, Last: score}
	for !Good(best.Last) {
		weak := Weak(results)
		weak = weak[:min(weakAtOnce, len(weak))]
		question := fmt.Sprintf("%s\nThe intents:\n%s\n%s", agent, listed(g), confused(weak))
		var next *Source
		err := l.answer(ctx, fmt.Sprintf("improve.%d", best.Rounds+1), system, question, func(answer jsontext.Value) (err error) {
			next, err = best.with(weak, answer)
			return err
		})
		if ctx.Err() != nil {
			return nil, err
		} else if err != nil {
			best.Stopped = err
			break
		}
		_, after, err := nlu.Learn(ctx, e, next.Examples)
		if err != nil {
			return nil, err
		}
		after = slices.DeleteFunc(after, func(r nlu.Result) bool { return !first[r.Text] })
		score := nlu.ScoreOf(after)
		gain := costOf(best.Last) - costOf(score)
		if gain <= 0 {
			break
		}
		best.Source, best.Last, results = next, score, after
		best.Rounds++
		if 1000*gain < leastGain*score.Total() {
			break
		}
	}
	return best, nil
}

// WeakIntent is one that is under the target.
type WeakIntent struct {
	Name   string
	Score  nlu.Score
	Taken  string // the intent that its sentences are most often taken for
	misses []nlu.Result
}

// Weak finds the intents under the target, the worst first.
func Weak(results []nlu.Result) []WeakIntent {
	by := map[string]*WeakIntent{}
	taken := map[string]map[string]int{}
	for _, r := range results {
		w := by[r.Want]
		if w == nil {
			w = &WeakIntent{Name: r.Want}
			by[r.Want], taken[r.Want] = w, map[string]int{}
		}
		w.Score.Add(r)
		if r.Got != r.Want {
			w.misses = append(w.misses, r)
			if r.Nearest != r.Want {
				taken[r.Want][r.Nearest]++
			}
		}
	}
	var weak []WeakIntent
	for _, name := range slices.Sorted(maps.Keys(by)) {
		w := by[name]
		if Good(w.Score) {
			continue
		}
		for _, other := range slices.Sorted(maps.Keys(taken[name])) {
			if taken[name][other] > taken[name][w.Taken] {
				w.Taken = other
			}
		}
		// The ones that are taken for another intent say the most.
		slices.SortStableFunc(w.misses, func(a, b nlu.Result) int { return cmp.Compare(harm(b), harm(a)) })
		weak = append(weak, *w)
	}
	slices.SortStableFunc(weak, func(a, b WeakIntent) int {
		return cmp.Compare(costOf(b.Score)*a.Score.Total(), costOf(a.Score)*b.Score.Total())
	})
	return weak
}

func harm(r nlu.Result) int {
	switch {
	case r.Got != spec.OffMap:
		return 2
	case r.Nearest != r.Want:
		return 1
	}
	return 0
}

// confused tells the LLM what to write.
func confused(weak []WeakIntent) string {
	var b strings.Builder
	var names []string
	b.WriteString("What the small model gets wrong:\n")
	for _, w := range weak {
		names = append(names, w.Name)
		fmt.Fprintf(&b, "\n%s: %d of %d sentences understood. Some that weren't:\n", w.Name, w.Score.Right, w.Score.Total())
		for _, r := range w.misses[:min(missesOf, len(w.misses))] {
			switch {
			case r.Got != spec.OffMap:
				fmt.Fprintf(&b, "- %q was taken for %s\n", r.Text, r.Got)
			case r.Nearest != r.Want:
				fmt.Fprintf(&b, "- %q wasn't sure, and nearest to %s\n", r.Text, r.Nearest)
			default:
				fmt.Fprintf(&b, "- %q wasn't sure\n", r.Text)
			}
		}
	}
	fmt.Fprintf(&b, "\nWrite %d sentences for each of these: %s\n", perWeak, strings.Join(names, ", "))
	return b.String()
}

// with adds the sentences of an answer to those to train on. One that is there already, in any intent or in the test, is left
// out, and the LLM isn't told.
func (s *Source) with(weak []WeakIntent, answer jsontext.Value) (*Source, error) {
	var got map[string][]string
	if err := json.Unmarshal(answer, &got); err != nil {
		return nil, err
	}
	known := map[string]string{"": ""}
	for intent, p := range s.Examples {
		for _, text := range slices.Concat(p.Train, p.Check, p.Alone) {
			known[nlu.Clean(text)] = intent
		}
	}
	x := maps.Clone(s.Examples)
	for _, w := range weak {
		if len(got[w.Name]) == 0 {
			return nil, fmt.Errorf("there are no sentences for the intent %q", limit.Short(w.Name))
		}
		p := x[w.Name]
		p.Train = slices.Clone(p.Train)
		for _, text := range got[w.Name] {
			clean := nlu.Clean(text)
			if _, ok := known[clean]; ok {
				continue
			}
			known[clean] = w.Name
			p.Train = append(p.Train, text)
		}
		x[w.Name] = p
	}
	data, err := write(x)
	if err != nil {
		return nil, err
	}
	files := maps.Clone(s.Files)
	files[ExamplesPath] = data
	return &Source{Files: files, Examples: x, draft: s.draft}, nil
}
