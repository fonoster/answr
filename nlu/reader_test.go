package nlu

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/fonoster/answr/internal/jsonpatch"
	"github.com/fonoster/answr/notes"
	"github.com/fonoster/answr/spec"
)

const (
	conformance = "../spec/conformance"
	dentalGraph = "../examples/dental/graph.json"
)

type readingCase struct {
	caseHeader
	readingItem
	Graph  string            `json:"graph"`
	Change []jsonpatch.Patch `json:"change"`
	Items  []readingItem     `json:"items"`
}

type readingItem struct {
	Turn    caseTurn      `json:"turn"`
	Matches fakeMatcher   `json:"matches"`
	Words   fakeWords     `json:"words"`
	Text    *string       `json:"text"`
	Final   bool          `json:"final"`
	Ended   bool          `json:"ended"`
	Before  string        `json:"before"`
	Reading *spec.Reading `json:"reading"`
}

type caseTurn struct {
	Date     string      `json:"date"`
	Flow     string      `json:"flow"`
	Waiting  string      `json:"waiting"`
	Slot     string      `json:"slot"`
	Slots    spec.Values `json:"slots"`
	Known    spec.Values `json:"known"`
	Partial  spec.Values `json:"partial"`
	Asked    bool        `json:"asked"`
	Rejected spec.Values `json:"rejected"`
	Answered []string    `json:"answered"`
}

// fakeMatcher has the matches of a case, by clean text.
type fakeMatcher map[string]struct {
	Intent     string  `json:"intent"`
	Confidence float64 `json:"confidence"`
	Alone      string  `json:"alone"`
}

func (f fakeMatcher) Match(_ context.Context, text string) (Match, error) {
	m, ok := f[Clean(text)]
	if !ok {
		return Match{}, fmt.Errorf("no match for %q", Clean(text))
	}
	return Match(m), nil
}

// fakeWords says which intents have a word in their phrasings.
type fakeWords map[string][]string

type wordsMatcher struct {
	fakeMatcher
	words fakeWords
}

func (m wordsMatcher) Explains(word string, intents []string) (explains, known bool) {
	return slices.ContainsFunc(m.words[word], func(i string) bool { return slices.Contains(intents, i) }), m.words != nil
}

func runReading(ctx context.Context, data []byte) error {
	var c readingCase
	if err := json.Unmarshal(data, &c, json.RejectUnknownMembers(true)); err != nil {
		return err
	}
	g, err := readGraph(filepath.Join(conformance, c.Graph), c.Change...)
	if err != nil {
		return err
	}
	if c.Items == nil {
		return c.run(ctx, g)
	}
	if len(c.Items) == 0 || !reflect.ValueOf(c.readingItem).IsZero() {
		return errors.New("a case has either items or one sentence")
	}
	for i, item := range c.Items {
		if itemErr := item.run(ctx, g); itemErr != nil {
			err = errors.Join(err, fmt.Errorf("item %d: %w", i, itemErr))
		}
	}
	return err
}

func (i readingItem) run(ctx context.Context, g *spec.Graph) error {
	if i.Text == nil || i.Reading == nil {
		return errors.New("needs a text and a reading")
	}
	r, err := NewReader(g, wordsMatcher{i.Matches, i.Words})
	if err != nil {
		return err
	}
	call := after(i.Before)
	said := call.With(notes.Note{By: notes.Typed, Words: &notes.Words{Text: *i.Text, Final: i.Final}})
	if i.Ended {
		said = call.With(notes.Note{By: notes.Speech, Words: &notes.Words{Text: *i.Text, Ended: true}})
	}
	got, err := r.Read(ctx, said, spec.Turn(i.Turn))
	if err != nil {
		return fmt.Errorf("%q: %w", *i.Text, err)
	}
	return sameJSON(*i.Text, got, *i.Reading)
}

func sameJSON(text string, got, want any) error {
	g, err := json.Marshal(got, json.Deterministic(true))
	if err != nil {
		return err
	}
	w, err := json.Marshal(want, json.Deterministic(true))
	if err != nil {
		return err
	}
	if string(g) != string(w) {
		return fmt.Errorf("%q\n got %s\nwant %s", text, g, w)
	}
	return nil
}

func readGraph(file string, change ...jsonpatch.Patch) (*spec.Graph, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	if len(change) > 0 {
		if data, err = jsonpatch.Apply(data, change...); err != nil {
			return nil, err
		}
	}
	return spec.ParseGraph(data)
}

func TestReadingCaseRejects(t *testing.T) {
	const valid = `{"id": "NLU-900", "title": "t", "format": "reading", "graph": "graphs/visits.json", "matches": {"hello": {"intent": "greet", "confidence": 1}},
		"text": "Hello", "reading": {"intents": [{"id": "greet", "confidence": 1}], "complete": false, "aside": false}}`
	if err := runCase(t.Context(), "NLU-900", []byte(valid)); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, old, new, want string }{
		{"an unknown key", `"text"`, `"extra": 1, "text"`, "extra"},
		{"a text with no match", `"hello"`, `"hi"`, "no match"},
		{"another confidence", `"greet", "confidence": 1}]`, `"greet", "confidence": 0.9}]`, "want"},
		{"no text", `"text": "Hello",`, "", "needs a text"},
		{"items and a text", `"text"`, `"items": [], "text"`, "either items"},
	} {
		t.Run(c.name, func(t *testing.T) {
			wantError(t, runCase(t.Context(), "NLU-900", []byte(strings.Replace(valid, c.old, c.new, 1))), c.want)
		})
	}
}

func TestNewReaderRejects(t *testing.T) {
	for _, c := range []struct {
		name, path string
		value      any
		want       string
	}{
		{"a language with no package", "/agent/language", "fr-FR", "fr-FR"},
		{"a type that no caller can fill", "/entities/person_name", map[string]any{"type": "email"}, `"name"`},
		{"a time without values", "/entities/time", map[string]any{"type": "time"}, `"time"`},
	} {
		t.Run(c.name, func(t *testing.T) {
			g, err := readGraph(dentalGraph, jsonpatch.Patch{Op: "replace", Path: jsontext.Pointer(c.path), Value: c.value})
			if err != nil {
				t.Fatal(err)
			}
			_, err = NewReader(g, fakeMatcher{})
			wantError(t, err, c.want)
		})
	}
}

type dentalTurn struct {
	Scenario string              `json:"scenario"`
	Text     string              `json:"text"`
	Turn     caseTurn            `json:"turn"`
	Intents  []string            `json:"intents"`
	Values   []spec.ValueReading `json:"values"`
}

func readDentalTurns(t *testing.T) (turns []dentalTurn, matches fakeMatcher) {
	t.Helper()
	data, err := os.ReadFile("testdata/dental-turns.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Matches fakeMatcher  `json:"matches"`
		Turns   []dentalTurn `json:"turns"`
	}
	if err := json.Unmarshal(data, &file, json.RejectUnknownMembers(true)); err != nil {
		t.Fatal(err)
	}
	if len(file.Turns) != 76 {
		t.Fatalf("%d turns, not 76", len(file.Turns))
	}
	return file.Turns, file.Matches
}

// checkDental reads every turn with a matcher, and lets it give other intents than the recorded ones for a few of them.
func checkDental(t *testing.T, m matcher, others int32) {
	t.Helper()
	g, err := readGraph(dentalGraph)
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(g, m)
	if err != nil {
		t.Fatal(err)
	}
	turns, _ := readDentalTurns(t)
	var wg sync.WaitGroup // a Reader is safe for concurrent use
	var different atomic.Int32
	for _, turn := range turns {
		wg.Go(func() {
			got, err := r.Read(t.Context(), typed(turn.Text, true), spec.Turn(turn.Turn))
			if err != nil {
				t.Errorf("%s, %q: %v", turn.Scenario, turn.Text, err)
				return
			}
			ids := []string{}
			for _, i := range got.Intents {
				ids = append(ids, i.ID)
			}
			if !slices.Equal(ids, turn.Intents) {
				different.Add(1)
				t.Logf("%s, %q: got the intents %v, want %v", turn.Scenario, turn.Text, got.Intents, turn.Intents)
			}
			if err := sameJSON(turn.Text, slices.Concat([]spec.ValueReading{}, got.Values), slices.Concat([]spec.ValueReading{}, turn.Values)); err != nil {
				t.Errorf("%s, %v", turn.Scenario, err)
			}
		})
	}
	wg.Wait()
	if n := different.Load(); n > others {
		t.Errorf("%d turns have other intents, and the limit is %d", n, others)
	}
}

func TestDental(t *testing.T) {
	_, matches := readDentalTurns(t)
	checkDental(t, matches, 0)
}

// after is a call whose last turn was a text.
func after(text string) notes.Call {
	if text == "" {
		return notes.Call{}
	}
	call, _, _ := notes.Next(typed(text, true).With(notes.Note{By: notes.Intent, Reading: &spec.Reading{Complete: true}}), 0)
	return call
}

// typed is a call with one sentence.
func typed(text string, final bool) notes.Call {
	return notes.Call{}.With(notes.Note{By: notes.Typed, Words: &notes.Words{Text: text, Final: final}})
}
