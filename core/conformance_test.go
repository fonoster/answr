package core

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fonoster/answr/internal/jsonpatch"
	"github.com/fonoster/answr/spec"
)

const cases = "../spec/conformance"

type conformanceCase struct {
	ID     string            `json:"id"`
	Title  string            `json:"title"`
	Graph  string            `json:"graph"`
	Change []jsonpatch.Patch `json:"change"`
	Steps  []caseStep        `json:"steps"`
}

type caseStep struct {
	Event   jsontext.Value   `json:"event"`
	Effects []jsontext.Value `json:"effects"`
	Error   bool             `json:"error"`
	Turn    *caseTurn        `json:"turn"`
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

func TestConformance(t *testing.T) {
	files, err := filepath.Glob(cases + "/COR-*.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no cases in " + cases)
	}
	for _, file := range files {
		t.Run(strings.TrimSuffix(filepath.Base(file), ".json"), func(t *testing.T) { runCase(t, file) })
	}
}

func runCase(t *testing.T, file string) {
	var c conformanceCase
	if err := json.Unmarshal(read(t, file), &c, json.RejectUnknownMembers(true)); err != nil {
		t.Fatal(err)
	}
	if want := strings.TrimSuffix(filepath.Base(file), ".json"); c.ID != want {
		t.Fatalf("id is %q in the file of %s", c.ID, want)
	}
	if len(c.Steps) == 0 {
		t.Fatal("no steps")
	}
	g := loadGraph(t, filepath.Join(cases, c.Graph), c.Change...)
	var s spec.State
	for i, step := range c.Steps {
		if step.Error == (step.Effects != nil) {
			t.Fatalf("step %d needs either effects or error", i)
		}
		e, err := spec.UnmarshalEvent(step.Event)
		if err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
		next, effects, err := pureStep(t, g, s, e)
		if step.Error {
			if err == nil {
				t.Fatalf("%s\nstep %d: no error, but %s", c.Title, i, encode(t, effects))
			}
		} else if err != nil {
			t.Fatalf("%s\nstep %d: %v", c.Title, i, err)
		} else if want := decodeEffects(t, step.Effects); !reflect.DeepEqual(effects, want) {
			t.Fatalf("%s\nstep %d\n got %s\nwant %s", c.Title, i, encode(t, effects), encode(t, want))
		}
		s = saveAndLoad(t, next)
		if step.Turn != nil {
			if got, want := encode(t, caseTurn(s.Turn())), encode(t, *step.Turn); got != want {
				t.Fatalf("%s\nstep %d, turn\n got %s\nwant %s", c.Title, i, got, want)
			}
		}
	}
}

// pureStep runs a step twice, and fails when the two differ, when the state or the event changes, or when an error changes the
// state. loadGraph checks the graph.
func pureStep(t *testing.T, g *spec.Graph, s spec.State, e spec.Event) (spec.State, []spec.Effect, error) {
	t.Helper()
	stateBefore, eventBefore := encode(t, s), encode(t, e)
	next, effects, err := Step(g, s, e)
	after := encode(t, next)
	next2, effects2, err2 := Step(g, s, e)
	if !reflect.DeepEqual(next, next2) || !reflect.DeepEqual(effects, effects2) || (err == nil) != (err2 == nil) {
		t.Fatalf("the same step gave two results for %s", eventBefore)
	}
	if encode(t, s) != stateBefore || encode(t, e) != eventBefore || encode(t, next) != after {
		t.Fatalf("Step changed its arguments on %s", eventBefore)
	}
	if err != nil && (!reflect.DeepEqual(next, s) || effects != nil) {
		t.Fatalf("an error changed the state on %s", eventBefore)
	}
	return next, effects, err
}

func saveAndLoad(t *testing.T, s spec.State) spec.State {
	t.Helper()
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var loaded spec.State
	if err := json.Unmarshal(data, &loaded); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(loaded, s) {
		t.Fatalf("the state lost something as JSON\n got %#v\nwant %#v", loaded, s)
	}
	return loaded
}

func decodeEffects(t *testing.T, list []jsontext.Value) []spec.Effect {
	t.Helper()
	var effects []spec.Effect
	for _, data := range list {
		effect, err := spec.UnmarshalEffect(data)
		if err != nil {
			t.Fatal(err)
		}
		effects = append(effects, effect)
	}
	return effects
}

// loadGraph also fails the test at its end if the graph changed.
func loadGraph(t *testing.T, file string, changes ...jsonpatch.Patch) *spec.Graph {
	t.Helper()
	data := read(t, file)
	if len(changes) > 0 {
		var err error
		if data, err = jsonpatch.Apply(data, changes...); err != nil {
			t.Fatal(err)
		}
	}
	g, err := spec.ParseGraph(data)
	if err != nil {
		t.Fatal(err)
	}
	before := encode(t, g)
	t.Cleanup(func() {
		if encode(t, g) != before {
			t.Error("Step changed the graph")
		}
	})
	return g
}

func read(t *testing.T, file string) []byte {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func encode(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v, json.Deterministic(true))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
