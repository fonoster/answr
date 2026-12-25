package nlu

import (
	"context"
	"maps"
	"slices"

	"github.com/fonoster/answr/spec"
)

// Result is how a phrasing was understood by a classifier that wasn't trained on it.
type Result struct {
	Text    string
	Want    string
	Got     string // spec.OffMap when it wasn't sure enough
	Nearest string // the intent it was closest to, sure or not
}

// Score counts results. Unsure is a request that the agent knows and that was taken for off the map. The LLM answers it.
type Score struct{ Right, Unsure, Wrong int }

// Add counts one result more.
func (s *Score) Add(r Result) {
	switch r.Got {
	case r.Want:
		s.Right++
	case spec.OffMap:
		s.Unsure++
	default:
		s.Wrong++
	}
}

// Total is how many results it counts.
func (s Score) Total() int { return s.Right + s.Unsure + s.Wrong }

// ScoreOf counts all the results.
func ScoreOf(results []Result) (s Score) {
	for _, r := range results {
		s.Add(r)
	}
	return s
}

// Test runs the classifier on the phrasings to check, which nothing else reads. A classifier that was changed because of what
// this says isn't tested by it any more.
func (h *Head) Test(ctx context.Context, e Embedder, x Examples) ([]Result, error) {
	var results []Result
	for _, intent := range slices.Sorted(maps.Keys(x)) {
		for _, text := range x[intent].Check {
			clean := Clean(text)
			v, err := embed(ctx, e, clean)
			if err != nil {
				return nil, err
			}
			b := h.best(v, spell(clean, h.words))
			results = append(results, Result{text, intent, b.decide(h.minConfidence, h.minSimilarity), b.intent})
		}
	}
	return results, nil
}
