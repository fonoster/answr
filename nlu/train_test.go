package nlu

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"slices"
	"testing"

	"github.com/fonoster/answr/spec"
)

func TestTrainIsTheSameOnAnyNumberOfProcessors(t *testing.T) {
	x := Examples{}
	for i, intent := range []string{"a", "b", "c", spec.OffMap} {
		var p Phrasings
		for n := range 40 * (i + 1) { // 400 in all, so the sums have several parts
			p.Train = append(p.Train, fmt.Sprintf("%s train %d", intent, n))
		}
		for n := range 5 {
			p.Check = append(p.Check, fmt.Sprintf("%s check %d", intent, n))
		}
		x[intent] = p
	}
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(0))
	var first []byte
	for _, processors := range []int{1, 8} {
		runtime.GOMAXPROCS(processors)
		h, err := Train(t.Context(), newFake(), x)
		if err != nil {
			t.Fatal(err)
		}
		data, err := h.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		if first == nil {
			first = data
		} else if !bytes.Equal(data, first) {
			t.Error("the bytes differ with 8 processors")
		}
	}
}

// Training once kept a gradient for every 64 phrasings, and took 10 GB with 259 intents. This counts every byte that it asks for
// until its first step, and not those in use at a moment, so it doesn't depend on when memory is freed.
func TestTrainingKeepsNoGradientForEachPhrasing(t *testing.T) {
	const intents, dimensions, words = 20, 8, 4000
	const gradient = 8 * intents * (dimensions + words + 1)
	stopped, stop := context.WithCancel(t.Context())
	stop()
	bytes := func(phrasings int) int {
		var spelled [][]feature
		var owner []int32
		for i := range phrasings {
			spelled = append(spelled, []feature{{i % words, 0.8}})
			owner = append(owner, int32(i%intents))
		}
		vectors := make([]float32, phrasings*dimensions)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		if _, _, err := fit(stopped, newObjective(vectors, spelled, words, owner, intents)); !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v", err)
		}
		runtime.ReadMemStats(&after)
		return int(after.TotalAlloc - before.TotalAlloc)
	}
	if more := bytes(6400) - bytes(640); more > 10*gradient {
		t.Errorf("5760 phrasings more take %d bytes, as much as %d gradients", more, more/gradient)
	} else {
		t.Logf("5760 phrasings more take %d bytes, and a gradient takes %d", more, gradient)
	}
}

// Each phrasing sets the thresholds by a classifier that wasn't trained on it, and those to check set nothing.
func TestLearnSetsTheThresholdsByCrossValidation(t *testing.T) {
	model := newFake().model
	model.Dimensions = 2
	asked := map[string]bool{}
	e := fakeEmbedder{model, func(clean string) []float32 {
		asked[clean] = true
		switch clean[:1] {
		case "y":
			return []float32{1, 0}
		case "n":
			return []float32{0, 1}
		}
		return []float32{0.8, 0.6} // "m" is between them, nearer to y
	}}
	x := Examples{
		"yes":       {Train: []string{"y1", "y2", "y3", "y4", "y5"}, Check: []string{"y9", "m9"}},
		spec.OffMap: {Train: []string{"n1", "n2", "n3", "n4", "n5", "m6"}, Check: []string{"n9"}},
	}
	h, results, err := Learn(t.Context(), e, x)
	if err != nil {
		t.Fatal(err)
	}
	if asked["y9"] || asked["m9"] || asked["n9"] {
		t.Error("it looked at the phrasings to check")
	}
	if len(results) != 11 || ScoreOf(results) != (Score{Right: 11}) {
		t.Errorf("got %+v", results)
	}
	if last := results[slices.IndexFunc(results, func(r Result) bool { return r.Text == "m6" })]; last.Nearest != "yes" || h.minConfidence <= 0.2 {
		t.Errorf("m6 should be nearest to yes, and under the threshold: %+v with %v", last, h.minConfidence)
	}
	tested, err := h.Test(t.Context(), e, x)
	if err != nil || len(tested) != 3 {
		t.Fatalf("got %+v and %v", tested, err)
	}
	// "m9" is close enough to m6, which the whole classifier has.
	if want := (Score{Right: 2, Unsure: 1}); ScoreOf(tested) != want {
		t.Errorf("got %+v, want %+v", tested, want)
	}

	// An intent with one phrasing can't be left out of the training.
	one := Examples{"yes": {Train: []string{"y1"}}, spec.OffMap: {Train: []string{"n1"}}}
	if h, results, err = Learn(t.Context(), e, one); err != nil || len(results) != 0 || h.minConfidence != 0.45 || h.minSimilarity != 0.5 {
		t.Errorf("got %v, %v and %v", results, h, err)
	}
}

// What remembers trains once on the same phrasings, and again on others. It gives what the training without it gives.
func TestRememberTraining(t *testing.T) {
	x := Examples{
		"book":      {Train: []string{"book a visit", "i need a visit"}},
		spec.OffMap: {Train: []string{"tell me a joke", "do you sell shoes"}},
	}
	e := newFake()
	m := Remember(e)
	want, wantResults, err := Learn(t.Context(), e, x)
	if err != nil {
		t.Fatal(err)
	}
	first, results, err := Learn(t.Context(), m, x)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, want) || !reflect.DeepEqual(results, wantResults) {
		t.Error("it isn't the same classifier")
	}
	if again, _, err := Learn(t.Context(), Remember(m), x); err != nil || again != first {
		t.Errorf("it trained again on the same phrasings: %v", err)
	}
	x["book"] = Phrasings{Train: []string{"book a visit", "i need a visit", "can i come in"}}
	if other, _, err := Learn(t.Context(), m, x); err != nil || other == first {
		t.Errorf("it didn't train on a new phrasing: %v", err)
	}
}
