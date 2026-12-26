// Package nlutest has what tests use in place of the matching model, so they can make and run whole bundles of the dental
// agent without it.
package nlutest

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fonoster/answr/nlu"
	"github.com/fonoster/answr/spec"
)

// With 5 phrasings for each intent the classifier is about 0.94 sure. With one it would be under the 0.8 that goodbye
// needs in the graph.
const phrasings = 5

// Embedder knows the phrasings of Examples and the sentences recorded in nlu/testdata/dental-turns.json. Any other
// sentence is an error, so a test can't depend on a guess.
func Embedder(t testing.TB) nlu.Embedder {
	t.Helper()
	return embedderOf(t, dentalGraph(t), nil)
}

// Compiled is the same for the graph that the compiler makes for the dental agent, whose intents have other names.
func Compiled(t testing.TB, g *spec.Graph) (nlu.Embedder, nlu.Examples) {
	t.Helper()
	return embedderOf(t, g, map[string]string{"book_visit": "book", "move_visit": "move", "cancel_visit": "cancel", "find_opening": "first_free",
		"prices": "all_prices", "price_checkup": "price_of_one", "price_whitening": "price_of_one", "weekends": "hours"}), examples(intents(g))
}

func embedderOf(t testing.TB, g *spec.Graph, names map[string]string) nlu.Embedder {
	t.Helper()
	e := embedder{intents: intents(g), known: map[string]string{}}
	for intent, p := range examples(e.intents) {
		for _, text := range p.Train {
			e.known[nlu.Clean(text)] = intent
		}
	}
	var recorded struct {
		Matches map[string]struct {
			Intent     string  `json:"intent"`
			Confidence float64 `json:"confidence"`
		} `json:"matches"`
	}
	if err := json.Unmarshal(repoFile(t, "nlu/testdata/dental-turns.json"), &recorded); err != nil {
		t.Fatal(err)
	}
	for clean, match := range recorded.Matches {
		match.Intent = cmp.Or(names[match.Intent], match.Intent)
		if !slices.Contains(e.intents, match.Intent) {
			t.Fatalf("%q was recorded with the intent %q, which the graph doesn't have", clean, match.Intent)
		}
		if lowest := g.Intents[match.Intent].Confidence; lowest != nil && match.Confidence < *lowest {
			match.Intent = spec.OffMap
		}
		e.known[clean] = match.Intent
	}
	return e
}

// Examples is a nlu/examples.json for the dental graph, with phrasings that only Embedder knows.
func Examples(t testing.TB) []byte {
	t.Helper()
	data, err := json.Marshal(examples(intents(dentalGraph(t))), json.Deterministic(true))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func examples(intents []string) nlu.Examples {
	x := nlu.Examples{}
	for _, intent := range intents {
		p := nlu.Phrasings{Check: []string{}}
		for n := range phrasings {
			p.Train = append(p.Train, fmt.Sprintf("invented phrasing %d of %s", n+1, intent))
		}
		x[intent] = p
	}
	return x
}

func intents(g *spec.Graph) []string {
	all := append(slices.Collect(maps.Keys(g.Intents)), spec.OffMap)
	slices.Sort(all)
	return all
}

type embedder struct {
	intents []string          // one dimension for each
	known   map[string]string // the intent of each clean sentence
}

func (e embedder) Model() spec.MatchModel {
	return spec.MatchModel{
		ID:         "test/dental@1",
		Digest:     "sha256:" + strings.Repeat("01", 32),
		Tokenizer:  "sha256:" + strings.Repeat("02", 32),
		Dimensions: len(e.intents),
		MaxTokens:  128,
		Pooling:    "mean",
		Cleaning:   "words-1",
	}
}

func (e embedder) Embed(_ context.Context, clean string) ([]float32, error) {
	intent, ok := e.known[clean]
	if !ok {
		return nil, fmt.Errorf("nlutest doesn't know the sentence %q", clean)
	}
	v := make([]float32, len(e.intents))
	v[slices.Index(e.intents, intent)] = 1
	return v, nil
}

func dentalGraph(t testing.TB) *spec.Graph {
	t.Helper()
	g, err := spec.ParseGraph(repoFile(t, "examples/dental/graph.json"))
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// repoFile reads a file of this repository from the tests of any package.
func repoFile(t testing.TB, path string) []byte {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		_, err := os.Stat(filepath.Join(dir, "go.mod"))
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrNotExist) || dir == filepath.Dir(dir) {
			t.Fatalf("looking for go.mod: %v", err)
		}
		dir = filepath.Dir(dir)
	}
	data, err := os.ReadFile(filepath.Join(dir, path))
	if err != nil {
		t.Fatal(err)
	}
	return data
}
