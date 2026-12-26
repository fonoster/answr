// Package nlutest has what tests use in place of the matching model, so they can make and run whole bundles of the dental
// agent without it.
package nlutest

import (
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
	"sync"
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
	g := dentalGraph(t)
	e := embedder{intents: intents(g), known: map[string]string{}}
	for key, v := range g.Entities["service"].Values {
		e.things = append(e.things, nlu.Clean(key), nlu.Clean(v.Say))
	}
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
		if !slices.Contains(e.intents, match.Intent) {
			t.Fatalf("%q was recorded with the intent %q, which the dental graph doesn't have", clean, match.Intent)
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

var trained struct {
	sync.Mutex
	examples string
	head     *nlu.Head
}

// Head is the classifier of Examples. It is trained once for all the tests of a package, since the same phrasings give the
// same one.
func Head(t testing.TB) *nlu.Head {
	t.Helper()
	data := Examples(t)
	trained.Lock()
	defer trained.Unlock()
	if trained.head == nil || trained.examples != string(data) {
		x, err := nlu.ReadExamples(data)
		if err != nil {
			t.Fatal(err)
		}
		head, err := nlu.Train(t.Context(), Embedder(t), x)
		if err != nil {
			t.Fatal(err)
		}
		trained.examples, trained.head = string(data), head
	}
	return trained.head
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
	things  []string          // the services. The reader asks for "how much is it" again as "how much is it cleaning"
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
	for _, thing := range e.things {
		if rest, cut := strings.CutSuffix(clean, " "+thing); cut && !ok {
			intent, ok = e.known[rest]
		}
	}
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
