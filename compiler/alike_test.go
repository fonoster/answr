package compiler

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/fonoster/answr/nlu"
	"github.com/fonoster/answr/spec"
)

func TestCMP030_IntentsThatAreTooAlike(t *testing.T) {
	var results []nlu.Result
	add := func(n int, want, got, nearest string) {
		for range n {
			results = append(results, nlu.Result{Text: fmt.Sprint(len(results)), Want: want, Got: got, Nearest: nearest})
		}
	}
	add(16, "start", "start", "start")
	add(1, "start", spec.OffMap, "stop") // 16: it only wasn't sure
	add(3, "start", "stop", "stop")      // 17
	add(18, "stop", "stop", "stop")
	add(2, "stop", spec.OffMap, "start") // 38
	add(36, "due", "due", "due")
	add(4, "due", "balance", "balance") // 76: exactly a tenth of both, and all one way
	add(37, "pay", "pay", "pay")
	add(3, "pay", "balance", "balance") // one too few
	add(40, "refund", "refund", "refund")
	add(4, "refund", "charge", "charge") // under a tenth
	add(40, "charge", "charge", "charge")
	add(2, "tiny", "small", "small") // most of both, and too few to say
	add(1, "small", "small", "small")
	add(10, "joke", spec.OffMap, spec.OffMap) // that isn't an intent to merge with
	add(10, spec.OffMap, "joke", "joke")

	add(10, "book", "inform", "inform") // nor is a control intent
	add(10, "inform", "book", "book")

	got := Alike(results, map[string]spec.Intent{"book": {Kind: spec.KindFlow}, "inform": {Kind: spec.KindControl}})
	want := []AlikePair{
		{"start", "stop", 6, 40, []nlu.Result{results[17], results[38]}},
		{"balance", "due", 4, 40, []nlu.Result{results[76]}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got\n%+v\nwant\n%+v", got, want)
	}
}
