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
	for _, file := range []string{cases + "/graphs/visits.json", cases + "/graphs/trips.json", cases + "/graphs/moments.json", dentalGraph, "../examples/dental/by-hand/graph.json"} {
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
	s, _, err := pureStep(t, g, spec.State{}, spec.Start{Context: contextOf(g), Date: "2026-12-21"})
	if err != nil {
		t.Fatal(err)
	}
	calls, wrote := map[string]string{}, false // tool by call id
	sent, unsure := map[string]spec.Call{}, map[string]bool{}
	elsewhere := false // the live model has a sentence that was no answer to a question of a task
	for range 60 {
		e := randomEvent(g, s, calls, random)
		next, effects, err := pureStep(t, g, s, e)
		if err != nil {
			if !strings.Contains(err.Error(), "not supported yet") {
				t.Fatalf("%s: %v", encode(t, e), err)
			}
			continue
		}
		if matters(s, e) && len(effects) == 0 {
			t.Fatalf("nothing answers %s in %s", encode(t, e), encode(t, s))
		}
		if r, ok := e.(spec.ToolResult); ok && s.Pending != nil && r.Call == s.Pending.ID {
			unsure[r.Call] = !worked(g, calls[r.Call], r)
		}
		if r, ok := e.(spec.ToolResult); ok && g.Tools[calls[r.Call]].Effect == spec.EffectWrite {
			wrote = true
		}
		if _, ok := e.(spec.Heard); ok {
			elsewhere = !busy(s) && len(s.Kept) == 0 && next.Live != nil && (s.LiveAsked && s.Task.Waiting.For != "" || s.Task.Waiting.For == spec.WaitingQuestion)
		} else if _, ok := e.(spec.LiveDone); !ok {
			elsewhere = false
		}
		for _, effect := range effects {
			if c, ok := effect.(spec.Call); ok && elsewhere && g.Tools[c.Tool].Effect == spec.EffectWrite {
				t.Fatalf("%s goes out after %s, but nobody agreed to it in %s", c.Tool, encode(t, e), encode(t, s))
			}
			if line, ok := effect.(spec.Say); ok && line.Text == "" {
				t.Fatalf("nothing is said after %s", encode(t, e))
			}
			if c, ok := effect.(spec.Call); ok {
				if problem := sameCall(g, sent, unsure, c); problem != "" {
					t.Fatalf("%s: %s", encode(t, c), problem)
				}
				calls[c.Call], sent[c.Call] = c.Tool, c
			}
		}
		if s = saveAndLoad(t, next); s.Ended {
			break
		}
	}
	return wrote
}

// matters says that an event has to give an effect. The others are ignored, or wait.
func matters(s spec.State, e spec.Event) bool {
	switch e := e.(type) {
	case spec.Heard:
		return e.Reading.Complete && !e.Reading.Aside && !busy(s)
	case spec.ToolResult:
		return s.Pending != nil && e.Call == s.Pending.ID
	case spec.LiveDone:
		return s.Stale == 0 && !(s.Live != nil && s.Live.Rest.Part) // or the same reply already said something
	}
	return false
}

func busy(s spec.State) bool { return s.Pending != nil || s.Live != nil }

// worked says that a tool gave an outcome of its own, with all its fields.
func worked(g *spec.Graph, tool string, r spec.ToolResult) bool {
	outcome, ok := g.Tools[tool].Outcomes.Get(r.Outcome)
	for name := range outcome.Fields {
		ok = ok && r.Fields[name] != nil
	}
	return ok
}

// sameCall says what is wrong with the id of a call, or "". Only a call that ended in an error can use its id again, and a
// write that did has to.
func sameCall(g *spec.Graph, sent map[string]spec.Call, unsure map[string]bool, c spec.Call) string {
	if before, ok := sent[c.Call]; ok && !(unsure[c.Call] && before.Tool == c.Tool && maps.Equal(before.Arguments, c.Arguments)) {
		return "its id was for something else, or that call worked"
	}
	for id, before := range sent {
		if unsure[id] && id != c.Call && g.Tools[c.Tool].Effect == spec.EffectWrite && before.Tool == c.Tool && maps.Equal(before.Arguments, c.Arguments) {
			return "nobody knows if " + id + " did the same"
		}
	}
	return ""
}

func randomEvent(g *spec.Graph, s spec.State, calls map[string]string, random *rand.Rand) spec.Event {
	if len(s.Late) > 0 && random.IntN(3) == 0 {
		return randomResult(g, s.Late[0], calls[s.Late[0]], random)
	}
	if s.Pending != nil && random.IntN(3) > 0 {
		return randomResult(g, s.Pending.ID, calls[s.Pending.ID], random)
	}
	if s.Live != nil && random.IntN(3) > 0 || s.Stale > 0 && random.IntN(3) == 0 {
		return randomLiveDone(g, random)
	}
	if busy(s) && random.IntN(5) == 0 { // "it's for Leo Marsh", which can belong to several requests
		slot := pick(slices.Sorted(maps.Keys(g.Slots)), random)
		return sentence([]string{inform}, spec.ValueReading{Entity: g.Slots[slot].Entity, Value: valueOf(g, slot, random)})
	}
	if !busy(s) && (s.LiveAsked || s.Task.Waiting.For == spec.WaitingQuestion) && random.IntN(2) == 0 { // "no, and can I bring my parrot on Friday?"
		var values []spec.ValueReading
		for range random.IntN(3) {
			values = append(values, randomValue(g, random))
		}
		return sentence([]string{pick([]string{affirm, deny, inform}, random), offMap}, values...)
	}
	if s.Task.Waiting.For == spec.WaitingConfirm && random.IntN(3) == 0 { // a toothache, at "shall I book it?"
		asking := slices.DeleteFunc(slices.Sorted(maps.Keys(g.Intents)), func(id string) bool {
			return !slices.ContainsFunc(g.Intents[id].Replies, func(r spec.Reply) bool { return r.Asks != nil })
		})
		if len(asking) > 0 {
			return sentence([]string{pick(asking, random)})
		}
	}
	if !busy(s) && s.Task.Flow == "" && random.IntN(4) == 0 { // every detail at once, which soon gets to the question before a write
		flows := slices.DeleteFunc(slices.Sorted(maps.Keys(g.Intents)), func(id string) bool { return g.Intents[id].Kind != spec.KindFlow })
		var values []spec.ValueReading
		for _, slot := range slices.Sorted(maps.Keys(g.Slots)) {
			values = append(values, spec.ValueReading{Entity: g.Slots[slot].Entity, Slot: &slot, Value: valueOf(g, slot, random)})
		}
		return sentence([]string{pick(flows, random)}, values...)
	}
	intents := slices.Sorted(maps.Keys(g.Intents))
	intents = append(intents, offMap, affirm, affirm, affirm, affirm, deny, stopTask, repeat, thanks, greet, inform, inform, inform)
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

func randomLiveDone(g *spec.Graph, random *rand.Rand) spec.LiveDone {
	switch random.IntN(6) {
	case 0:
		return liveFailed()
	case 2, 3:
		yes := affirm
		return spec.LiveDone{Intent: &yes}
	case 1:
		text := pick([]string{"Parrots can wait outside.", " "}, random)
		return spec.LiveDone{Text: &text}
	}
	var done spec.LiveDone
	switch random.IntN(4) {
	case 0:
		text := "Is it a small parrot?"
		return spec.LiveDone{Text: &text, Asks: true}
	case 1:
		text := "Parrots can wait outside."
		done.Text = &text
	}
	if random.IntN(4) > 0 {
		intent := pick(append(slices.Sorted(maps.Keys(g.Intents)), affirm, affirm, affirm, deny, stopTask, repeat, "unknown"), random)
		done.Intent = &intent
	}
	for range random.IntN(3) {
		done.Values = append(done.Values, randomValue(g, random))
	}
	if done.Intent == nil && done.Values == nil {
		return liveFailed()
	}
	return done
}

func randomResult(g *spec.Graph, call, tool string, random *rand.Rand) spec.ToolResult {
	if random.IntN(8) == 0 {
		return spec.ToolResult{Call: call, Outcome: spec.OutcomeError}
	}
	// Patching a graph shuffles its outcomes, and a seed has to give the same session every time.
	outcomes := slices.SortedFunc(slices.Values(g.Tools[tool].Outcomes), func(a, b spec.Entry[spec.Outcome]) int { return strings.Compare(a.Name, b.Name) })
	outcome := pick(outcomes, random)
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
