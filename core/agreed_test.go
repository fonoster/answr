package core

import (
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/fonoster/answr/internal/jsonpatch"
	"github.com/fonoster/answr/spec"
)

// TestRandomWritesAreAgreed holds random conversations on graphs with a confirm before each write. A write only goes out
// with the values the caller agreed to last, by a yes to a confirm or an offer they had heard, and one yes sends one write.
func TestRandomWritesAreAgreed(t *testing.T) {
	visits, trips := cases+"/graphs/visits.json", cases+"/graphs/trips.json"
	refusal := []jsonpatch.Patch{
		{Op: "add", Path: "/tools/book/outcomes/taken", Value: map[string]any{"fields": map[string]any{"day": "offer_day", "time": "offer_time"}}},
		{Op: "add", Path: "/flows/book/steps/5/on/taken", Value: map[string]any{"then": "offer", "say": "book.taken", "set": map[string]any{"day": "offer_day", "time": "offer_time"}}},
		{Op: "add", Path: "/tools/book/outcomes/closed", Value: map[string]any{}},
		{Op: "add", Path: "/flows/book/steps/5/on/closed", Value: map[string]any{"then": "ask", "say": "common.what_change"}},
	}
	clearing := []jsonpatch.Patch{{Op: "add", Path: "/handlers/no/0", Value: map[string]any{"then": "ask", "clear": []any{"time"}}}}
	staying := []jsonpatch.Patch{{Op: "add", Path: "/handlers/no/0", Value: map[string]any{"then": "stay", "say": "common.what_change"}}}

	for _, c := range []struct {
		title string
		graph *spec.Graph
	}{
		{"visits", loadGraph(t, visits)},
		{"visits that can be refused", loadGraph(t, visits, refusal...)},
		{"trips", loadGraph(t, trips)},
		{"trips, where a no clears the time", loadGraph(t, trips, clearing...)},
		{"trips, where a no stays", loadGraph(t, trips, staying...)},
		{"dental", loadGraph(t, dentalGraph)},
	} {
		t.Run(c.title, func(t *testing.T) {
			writes := 0
			for seed := range uint64(2000) {
				writes += agreedSession(t, c.graph, rand.New(rand.NewPCG(seed, 1)))
				if t.Failed() {
					return
				}
			}
			if writes < 30 {
				t.Errorf("only %d writes went out, so this shows little", writes)
			}
		})
	}
}

func agreedSession(t *testing.T, g *spec.Graph, random *rand.Rand) (writes int) {
	s, _, err := Step(g, spec.State{}, spec.Start{Context: contextOf(g), Date: "2026-12-21"})
	if err != nil {
		t.Fatal(err)
	}
	var agreed spec.Values // nil when there is no yes to spend
	var log []string
	calls := map[string]string{}
	for range 40 {
		e := randomEvent(g, s, calls, random)
		next, effects, err := Step(g, s, e)
		if err != nil {
			if !strings.Contains(err.Error(), "not supported yet") {
				t.Fatalf("%s: %v", encode(t, e), err)
			}
			if s.Pending != nil {
				return writes
			}
			continue
		}
		log = append(log, encode(t, e)+"\n    "+encode(t, effects))
		if h, ok := e.(spec.Heard); ok && h.Reading.Complete && !h.Reading.Aside && s.Pending == nil {
			agreed = agreement(g, s, h.Reading, agreed)
		}
		for _, effect := range effects {
			call, ok := effect.(spec.Call)
			if !ok {
				continue
			}
			calls[call.Call] = call.Tool
			if g.Tools[call.Tool].Effect != spec.EffectWrite {
				continue
			}
			writes++
			if !covers(g, next, call, agreed) {
				t.Errorf("a write nobody agreed to, agreed %s\n%s", encode(t, agreed), strings.Join(log, "\n"))
				return writes
			}
			agreed = nil
		}
		if s = next; s.Ended {
			break
		}
	}
	return writes
}

// agreement is what the caller has agreed to after a sentence, worked out apart from the runtime.
func agreement(g *spec.Graph, s spec.State, r spec.Reading, before spec.Values) spec.Values {
	waiting := s.Task.Waiting
	if waiting.For != spec.WaitingConfirm && waiting.For != spec.WaitingOffer {
		return before
	}
	has := func(id string) bool {
		return slices.ContainsFunc(r.Intents, func(i spec.IntentReading) bool { return i.ID == id })
	}
	question := maps.Clone(s.Task.Slots)
	maps.Copy(question, waiting.Offer)
	asked := s.Task.Flow + "/" + waiting.Step
	about := map[string]bool{}
	for _, step := range g.Flows[s.Task.Flow].Steps {
		if s.Task.Flow+"/"+step.ID != asked {
			continue
		}
		for _, slot := range slotsIn(g.Lines[step.Confirm]) {
			about[slot] = true
		}
		for _, slot := range step.With {
			about[slot] = true
		}
	}
	for slot := range waiting.Offer {
		about[slot] = true
	}
	collected := map[string][]string{} // by entity
	for _, step := range g.Flows[s.Task.Flow].Steps {
		if step.Collect != "" {
			entity := g.Slots[step.Collect].Entity
			collected[entity] = append(collected[entity], step.Collect)
		}
	}
	matches, named := map[string]bool{}, false
	for _, v := range r.Values {
		slots := collected[v.Entity]
		if v.Slot != nil {
			slots = slices.DeleteFunc(slices.Clone(slots), func(slot string) bool { return slot != *v.Slot })
		}
		if len(slots) != 1 || !about[slots[0]] {
			continue // no slot, or no telling which
		}
		slot := slots[0]
		matches[slot] = v.Problem == nil && v.Value == question[slot]
		named = named || matches[slot] && waiting.Offer[slot] != nil
	}
	for _, same := range matches {
		if !same {
			return nil
		}
	}
	switch {
	case has(affirm), named && !has(deny):
		return question
	case has(deny):
		return nil
	}
	return before
}

// covers compares a write with the agreement, by the slots it takes that the confirm before it reads out.
func covers(g *spec.Graph, s spec.State, call spec.Call, agreed spec.Values) bool {
	if agreed == nil {
		return false
	}
	var heard []string
	for _, step := range g.Flows[s.Task.Flow].Steps {
		if step.Confirm != "" {
			heard = slotsIn(g.Lines[step.Confirm])
		}
		if step.ID != s.Pending.Step {
			continue
		}
		for parameter, slot := range step.With {
			if slices.Contains(heard, slot) && agreed[slot] != call.Arguments[parameter] {
				return false
			}
		}
	}
	return true
}

func contextOf(g *spec.Graph) spec.Values {
	context := spec.Values{}
	for id, slot := range g.Slots {
		if slot.FilledBy == spec.FilledByContext {
			context[id] = "4417"
		}
	}
	return context
}
