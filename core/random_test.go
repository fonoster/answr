package core

import (
	"maps"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fonoster/answr/spec"
)

// TestRandom feeds random valid events to whole sessions. pureStep checks that no argument changes.
func TestRandom(t *testing.T) {
	for _, file := range []string{cases + "/graphs/visits.json", cases + "/graphs/trips.json", dentalGraph} {
		t.Run(filepath.Base(filepath.Dir(file))+"/"+filepath.Base(file), func(t *testing.T) {
			g := loadGraph(t, file)
			finished := 0
			for seed := range uint64(60) {
				if randomSession(t, g, rand.New(rand.NewPCG(seed, 0))) {
					finished++
				}
			}
			if finished == 0 {
				t.Error("no session finished a flow, so the events don't get far enough")
			}
		})
	}
}

// randomSession says whether a write went out and got its result.
func randomSession(t *testing.T, g *spec.Graph, random *rand.Rand) bool {
	context := spec.Values{}
	for id, slot := range g.Slots {
		if slot.FilledBy == spec.FilledByContext {
			context[id] = "4417"
		}
	}
	s, _, err := pureStep(t, g, spec.State{}, spec.Start{Context: context, Date: "2026-12-21"})
	if err != nil {
		t.Fatal(err)
	}
	calls, wrote := map[string]string{}, false // tool by call id
	for range 60 {
		e := randomEvent(g, s, calls, random)
		next, effects, err := pureStep(t, g, s, e)
		if err != nil {
			if !strings.Contains(err.Error(), "not supported yet") {
				t.Fatalf("%s: %v", encode(t, e), err)
			}
			if s.Pending != nil {
				return wrote // a sentence kept for later isn't supported, so no result of this call will be
			}
			continue
		}
		if h, ok := e.(spec.Heard); ok && h.Reading.Complete && !h.Reading.Aside && s.Pending == nil && len(effects) == 0 {
			t.Fatalf("nothing answers %s in %s", encode(t, e), encode(t, s))
		}
		if r, ok := e.(spec.ToolResult); ok && g.Tools[calls[r.Call]].Effect == spec.EffectWrite {
			wrote = true
		}
		for _, effect := range effects {
			if c, ok := effect.(spec.Call); ok {
				if calls[c.Call] != "" {
					t.Fatalf("the call id %s went out twice", c.Call)
				}
				calls[c.Call] = c.Tool
			}
		}
		if s = saveAndLoad(t, next); s.Ended {
			break
		}
	}
	return wrote
}

func randomEvent(g *spec.Graph, s spec.State, calls map[string]string, random *rand.Rand) spec.Event {
	if len(s.Late) > 0 && random.IntN(3) == 0 {
		return randomResult(g, s.Late[0], calls[s.Late[0]], random)
	}
	if s.Pending != nil && random.IntN(3) > 0 {
		return randomResult(g, s.Pending.ID, calls[s.Pending.ID], random)
	}
	intents := slices.Sorted(maps.Keys(g.Intents))
	// Not off_map, which ends most sessions early.
	intents = append(intents, affirm, affirm, affirm, affirm, deny, stopTask, repeat, thanks, greet, inform, inform, inform)
	if random.IntN(20) == 0 {
		intents = []string{goodbye}
	}
	h := sentence(nil)
	h.Reading.Complete, h.Reading.Aside = random.IntN(20) > 0, random.IntN(20) == 0
	for range 1 + random.IntN(2) {
		h.Reading.Intents = append(h.Reading.Intents, spec.IntentReading{ID: pick(intents, random), Confidence: 1})
	}
	for range random.IntN(4) {
		h.Reading.Values = append(h.Reading.Values, randomValue(g, random))
	}
	return h
}

func randomValue(g *spec.Graph, random *rand.Rand) spec.ValueReading {
	slot := pick(slices.Sorted(maps.Keys(g.Slots)), random)
	v := spec.ValueReading{Entity: g.Slots[slot].Entity, Value: valueOf(g, slot, random)}
	if random.IntN(4) == 0 {
		v.Slot = &slot
	}
	switch problem := ""; random.IntN(8) {
	case 0:
		problem = spec.ProblemInvalid
		v.Problem, v.Value = &problem, nil
	case 1:
		problem = spec.ProblemPartial
		v.Problem = &problem
	}
	return v
}

func randomResult(g *spec.Graph, call, tool string, random *rand.Rand) spec.ToolResult {
	outcome := pick(g.Tools[tool].Outcomes, random)
	r := spec.ToolResult{Call: call, Outcome: outcome.Name, Fields: map[string]any{}}
	for _, name := range slices.Sorted(maps.Keys(outcome.Value.Fields)) {
		if random.IntN(20) > 0 {
			r.Fields[name] = valueOf(g, outcome.Value.Fields[name].Slot, random)
		}
	}
	return r
}

func valueOf(g *spec.Graph, slot string, random *rand.Rand) any {
	if values := slices.Sorted(maps.Keys(g.Entities[g.Slots[slot].Entity].Values)); len(values) > 0 {
		return pick(values, random)
	}
	return pick([]string{"Ana Diaz", "Leo Marsh"}, random)
}

func pick[T any](list []T, random *rand.Rand) T { return list[random.IntN(len(list))] }
