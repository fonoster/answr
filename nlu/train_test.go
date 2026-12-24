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
