package nlu

import (
	"bytes"
	"fmt"
	"runtime"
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

func TestTrainSetsTheThresholdsWithTheCheckPhrasings(t *testing.T) {
	at := map[string][]float32{"yes": {1, 0}, "no": {0, 1}, "yes please": {1, 0}, "maybe": {0.8, 0.6}}
	model := newFake().model
	model.Dimensions = 2
	e := fakeEmbedder{model, func(clean string) []float32 { return at[clean] }}
	x := Examples{
		"yes":       {Train: []string{"yes"}},
		spec.OffMap: {Train: []string{"no"}},
	}
	wantThresholds := func(minConfidence, minSimilarity float64) {
		t.Helper()
		h, err := Train(t.Context(), e, x)
		if err != nil {
			t.Fatal(err)
		}
		if h.minConfidence != minConfidence || h.minSimilarity != minSimilarity {
			t.Errorf("got %v and %v, want %v and %v", h.minConfidence, h.minSimilarity, minConfidence, minSimilarity)
		}
	}
	wantThresholds(0.20, 0.30) // nothing to check, so every pair costs 0

	// "maybe" gets "yes" with 0.63, and "yes please" with 0.93.
	x["yes"] = Phrasings{Train: []string{"yes"}, Check: []string{"yes please"}}
	x[spec.OffMap] = Phrasings{Train: []string{"no"}, Check: []string{"maybe"}}
	wantThresholds(0.65, 0.30)
}
