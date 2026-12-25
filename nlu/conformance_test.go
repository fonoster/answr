package nlu

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/fonoster/answr/spec"
)

// errOtherRunner is for a format that belongs to the runner of another package.
var errOtherRunner = errors.New("another runner has this format")

type caseHeader struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Format string `json:"format"`
}

type cleanCase struct {
	caseHeader
	Rows []struct {
		Text  string `json:"text"`
		Clean string `json:"clean"`
	} `json:"rows"`
}

type matchCase struct {
	caseHeader
	Head struct {
		Intents       []string    `json:"intents"`
		Coef          [][]float64 `json:"coef"`
		Bias          []float64   `json:"bias"`
		Vectors       [][]float64 `json:"vectors"`
		Owner         []int32     `json:"owner"`
		MinConfidence float64     `json:"minConfidence"`
		MinSimilarity float64     `json:"minSimilarity"`
		Alone         [][]float64 `json:"alone,omitzero"`
		AloneOwner    []int32     `json:"aloneOwner,omitzero"`
	} `json:"head"`
	Vector     []float64 `json:"vector"`
	Intent     string    `json:"intent"`
	Confidence float64   `json:"confidence"`
	Alone      string    `json:"alone,omitzero"`
}

type wordsCase struct {
	caseHeader
	Clean    string             `json:"clean"`
	Features int                `json:"features"`
	Values   map[string]float64 `json:"values"`
}

type trainCase struct {
	caseHeader
	Vectors   map[string][][]float64 `json:"vectors"`
	Coef      [][]float64            `json:"coef"`
	Bias      []float64              `json:"bias"`
	Tolerance float64                `json:"tolerance"`
}

type thresholdsCase struct {
	caseHeader
	Rows []struct {
		Want       string  `json:"want"`
		Intent     string  `json:"intent"`
		Confidence float64 `json:"confidence"`
		Similarity float64 `json:"similarity"`
	} `json:"rows"`
	MinConfidence float64 `json:"minConfidence"`
	MinSimilarity float64 `json:"minSimilarity"`
}

func TestConformance(t *testing.T) {
	files, err := filepath.Glob("../spec/conformance/NLU-*.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no NLU cases in spec/conformance")
	}
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".json")
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if err := runCase(t.Context(), name, data); errors.Is(err, errOtherRunner) {
				t.Skip(err)
			} else if err != nil {
				t.Error(err)
			}
		})
	}
}

func TestConformanceRejects(t *testing.T) {
	const valid = `{"id": "NLU-900", "title": "t", "format": "clean", "rows": [{"text": "A", "clean": "a"}]}`
	if err := runCase(t.Context(), "NLU-900", []byte(valid)); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, old, new, want string }{
		{"a file name that isn't the id", "NLU-900", "NLU-901", "id is"},
		{"an unknown format", `"clean",`, `"cleans",`, "unknown format"},
		{"an unknown key", `"rows"`, `"extra": 1, "rows"`, "extra"},
		{"an unknown key in a row", `"clean": "a"`, `"clean": "a", "extra": 1`, "extra"},
		{"a missing key", `, "clean": "a"`, "", "missing"},
		{"a wrong result", `"clean": "a"`, `"clean": "b"`, "want"},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := runCase(t.Context(), "NLU-900", []byte(strings.Replace(valid, c.old, c.new, 1)))
			wantError(t, err, c.want)
		})
	}
}

func runCase(ctx context.Context, name string, data []byte) error {
	var h caseHeader
	if err := json.Unmarshal(data, &h); err != nil {
		return err
	}
	if h.ID != name {
		return fmt.Errorf("id is %q in the file of %s", h.ID, name)
	}
	switch h.Format {
	case "clean":
		return runClean(data)
	case "words":
		return runWords(data)
	case "match":
		return runMatch(ctx, data)
	case "train":
		return runTrain(ctx, data)
	case "thresholds":
		return runThresholds(data)
	case "reading":
		return runReading(ctx, data)
	case "hear", "say", "correct":
		return fmt.Errorf("%w: %s", errOtherRunner, h.Format)
	}
	return fmt.Errorf("unknown format %q", h.Format)
}

// readCase refuses unknown keys, and missing ones: they appear when the case is written again.
func readCase[T any](data []byte) (T, error) {
	var c T
	if err := json.Unmarshal(data, &c, json.RejectUnknownMembers(true)); err != nil {
		return c, err
	}
	again, err := json.Marshal(c)
	if err != nil {
		return c, err
	}
	var before, after any
	if err := errors.Join(json.Unmarshal(data, &before), json.Unmarshal(again, &after)); err != nil {
		return c, err
	}
	if !reflect.DeepEqual(before, after) {
		return c, fmt.Errorf("a key is missing or null\n got %v\nfull %v", before, after)
	}
	return c, nil
}

func runClean(data []byte) error {
	c, err := readCase[cleanCase](data)
	if err != nil {
		return err
	}
	for _, row := range c.Rows {
		if got := Clean(row.Text); got != row.Clean {
			err = errors.Join(err, fmt.Errorf("Clean(%q)\n got %q\nwant %q", row.Text, got, row.Clean))
		}
	}
	return err
}

func runWords(data []byte) error {
	c, err := readCase[wordsCase](data)
	if err != nil {
		return err
	}
	got := map[string]float64{}
	for _, f := range spell(c.Clean, c.Features) {
		got[strconv.Itoa(f.at)] = f.value
	}
	if !maps.EqualFunc(got, c.Values, func(a, b float64) bool { return math.Abs(a-b) <= 1e-4 }) {
		return fmt.Errorf("got %v, want %v", got, c.Values)
	}
	return nil
}

func runMatch(ctx context.Context, data []byte) error {
	c, err := readCase[matchCase](data)
	if err != nil {
		return err
	}
	model := spec.MatchModel{Dimensions: len(c.Vector)}
	written, err := (&Head{
		model:         model,
		intents:       c.Head.Intents,
		coef:          toFloat32(slices.Concat(c.Head.Coef...)),
		bias:          toFloat32(c.Head.Bias),
		vectors:       toFloat32(slices.Concat(c.Head.Vectors...)),
		owner:         c.Head.Owner,
		alone:         toFloat32(slices.Concat(c.Head.Alone...)),
		aloneOwner:    c.Head.AloneOwner,
		minConfidence: c.Head.MinConfidence,
		minSimilarity: c.Head.MinSimilarity,
	}).Bytes()
	if err != nil {
		return err
	}
	head, err := ReadHead(written)
	if err != nil {
		return err
	}
	m, err := NewMatcher(head, fakeEmbedder{model, func(string) []float32 { return toFloat32(c.Vector) }})
	if err != nil {
		return err
	}
	got, err := m.Match(ctx, "any sentence")
	if err != nil {
		return err
	}
	if got.Intent != c.Intent || got.Alone != c.Alone || math.Abs(got.Confidence-c.Confidence) > 1e-4 {
		return fmt.Errorf("got %+v, want %s with %v and alone %q", got, c.Intent, c.Confidence, c.Alone)
	}
	return nil
}

func runTrain(ctx context.Context, data []byte) error {
	c, err := readCase[trainCase](data)
	if err != nil {
		return err
	}
	var vectors []float32
	var owner []int32
	for i, intent := range slices.Sorted(maps.Keys(c.Vectors)) {
		for _, v := range c.Vectors[intent] {
			vectors = append(vectors, toFloat32(v)...)
			owner = append(owner, int32(i))
		}
	}
	coef, bias, err := fit(ctx, newObjective(vectors, nil, 0, owner, len(c.Vectors)))
	if err != nil {
		return err
	}
	near := func(a, b float64) bool { return math.Abs(a-b) <= c.Tolerance }
	if want := slices.Concat(c.Coef...); !slices.EqualFunc(coef, want, near) {
		err = fmt.Errorf("coef\n got %v\nwant %v", coef, want)
	}
	if !slices.EqualFunc(bias, c.Bias, near) {
		err = errors.Join(err, fmt.Errorf("bias\n got %v\nwant %v", bias, c.Bias))
	}
	return err
}

func runThresholds(data []byte) error {
	c, err := readCase[thresholdsCase](data)
	if err != nil {
		return err
	}
	var rows []checked
	for _, r := range c.Rows {
		rows = append(rows, checked{r.Want, best{r.Intent, r.Confidence, r.Similarity}})
	}
	if confidence, similarity := thresholds(rows); confidence != c.MinConfidence || similarity != c.MinSimilarity {
		return fmt.Errorf("got %v and %v, want %v and %v", confidence, similarity, c.MinConfidence, c.MinSimilarity)
	}
	return nil
}
