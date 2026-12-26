package nlu

import (
	"context"
	"errors"
	"hash/fnv"
	"math"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"

	"github.com/fonoster/answr/spec"
)

type fakeEmbedder struct {
	model  spec.MatchModel
	vector func(clean string) []float32
}

func (f fakeEmbedder) Model() spec.MatchModel { return f.model }

func (f fakeEmbedder) Embed(_ context.Context, clean string) ([]float32, error) {
	return f.vector(clean), nil
}

// newFake gives every sentence its own direction, always the same one.
func newFake() fakeEmbedder {
	model := spec.MatchModel{
		ID: "test/model@1", Digest: "sha256:01", Tokenizer: "sha256:02", Dimensions: 8,
		MaxTokens: 128, Pooling: "mean", Cleaning: "words-1",
	}
	return fakeEmbedder{model, func(clean string) []float32 {
		h := fnv.New64a()
		h.Write([]byte(clean))
		random := rand.New(rand.NewPCG(h.Sum64(), 0))
		v := make([]float64, model.Dimensions)
		for i := range v {
			v[i] = random.NormFloat64()
		}
		scale(v, 1/math.Sqrt(dot(v, v)))
		return toFloat32(v)
	}}
}

func wantError(t *testing.T, err error, part string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), part) {
		t.Errorf("got the error %v, want one with %q", err, part)
	}
}

func trained(t *testing.T) *Head {
	t.Helper()
	h, _, err := learn(t.Context(), newFake(), Examples{
		"book":      {Train: []string{"book me in", "a visit please"}, Check: []string{"i need a visit"}},
		spec.OffMap: {Train: []string{"do you like jazz"}},
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestNewMatcherRefusesAnotherModel(t *testing.T) {
	h := trained(t)
	if _, err := NewMatcher(h, newFake()); err != nil {
		t.Fatal(err)
	}
	fields := reflect.TypeFor[spec.MatchModel]()
	if fields.NumField() != 7 {
		t.Fatalf("the model has %d fields", fields.NumField())
	}
	for i := range fields.NumField() {
		name := fields.Field(i).Tag.Get("json")
		t.Run(name, func(t *testing.T) {
			e := newFake()
			if f := reflect.ValueOf(&e.model).Elem().Field(i); f.Kind() == reflect.Int {
				f.SetInt(f.Int() + 1)
			} else {
				f.SetString(f.String() + "x")
			}
			_, err := NewMatcher(h, e)
			if !errors.Is(err, ErrOtherModel) {
				t.Fatalf("got %v", err)
			}
			wantError(t, err, ": "+name+" was ")
		})
	}
}

func TestMatchEmptySentence(t *testing.T) {
	e := newFake()
	e.vector = func(clean string) []float32 {
		t.Errorf("the embedder was called with %q", clean)
		return make([]float32, e.model.Dimensions)
	}
	m, err := NewMatcher(trained(t), e)
	if err != nil {
		t.Fatal(err)
	}
	got, err := m.Match(t.Context(), " …?! ")
	if err != nil {
		t.Fatal(err)
	}
	if want := (Match{Intent: spec.OffMap}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}
