package core

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/fonoster/answr/internal/jsonpatch"
	"github.com/fonoster/answr/spec"
)

// TestRandomWritesAreAgreed holds random conversations, also during calls. A write only goes out with the last values the
// caller gave, and for a request that wasn't carried out yet. With a confirm before each write, it also needs the caller to
// agree to its values, by a yes to a confirm or an offer they had heard, and one yes sends one write.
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

	unconfirmed := []jsonpatch.Patch{{Op: "remove", Path: "/flows/book/steps/4"}, {Op: "remove", Path: "/flows/cancel/steps/1"}}

	for _, c := range []struct {
		title    string
		graph    *spec.Graph
		confirms bool
	}{
		{"visits", loadGraph(t, visits), true},
		{"visits that can be refused", loadGraph(t, visits, refusal...), true},
		{"visits without a confirm", loadGraph(t, visits, unconfirmed...), false},
		{"visits without a confirm that can be refused", loadGraph(t, visits, append(refusal, unconfirmed...)...), false},
		{"trips", loadGraph(t, trips), true},
		{"trips, where a no clears the time", loadGraph(t, trips, clearing...), true},
		{"trips, where a no stays", loadGraph(t, trips, staying...), true},
		{"dental", loadGraph(t, dentalGraph), true},
	} {
		t.Run(c.title, func(t *testing.T) {
			writes := 0
			for seed := range uint64(1500) {
				writes += agreedSession(t, c.graph, c.confirms, rand.New(rand.NewPCG(seed, 1)))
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

func agreedSession(t *testing.T, g *spec.Graph, confirms bool, random *rand.Rand) (writes int) {
	s, _, err := Step(g, spec.State{}, spec.Start{Context: contextOf(g), Date: "2026-12-21"})
	if err != nil {
		t.Fatal(err)
	}
	var agreed spec.Values // nil when there is no yes to spend
	said := caller{given: spec.Values{}, asked: map[string]bool{}}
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
		said.follow(g, s, next, e)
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
			problem := said.contradicts(g, next, call)
			if confirms && !covers(g, next, call, agreed) {
				problem = "nobody agreed to it, only to " + encode(t, agreed)
			}
			if problem != "" {
				t.Errorf("a wrong write: %s\n%s", problem, strings.Join(log, "\n"))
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

// caller is what the caller said, worked out apart from the runtime. Where that isn't certain, it knows nothing.
type caller struct {
	given spec.Values     // the last value of each slot of the active flow
	asked map[string]bool // flows asked for and not carried out yet
}

func (c *caller) follow(g *spec.Graph, before, after spec.State, e spec.Event) {
	switch e := e.(type) {
	case spec.Heard:
		if e.Reading.Complete && !e.Reading.Aside {
			c.hear(g, before, after, e.Reading)
		}
	case spec.ToolResult:
		if p := before.Pending; p != nil && p.ID == e.Call {
			for _, step := range g.Flows[before.Task.Flow].Steps {
				if step.ID == p.Step && g.Tools[step.Call].Effect == spec.EffectWrite && step.On[e.Outcome].Then == spec.ThenFinish {
					delete(c.asked, before.Task.Flow)
				}
			}
		}
	}
	if before.Task.Flow != after.Task.Flow {
		c.given = spec.Values{}
	}
}

func (c *caller) hear(g *spec.Graph, before, after spec.State, r spec.Reading) {
	flow, waiting := before.Task.Flow, before.Task.Waiting
	question, another, corrects, denies := false, false, false, false
	for _, intent := range r.Intents {
		switch kind := g.Intents[intent.ID].Kind; {
		case kind == spec.KindFlow && (intent.ID != flow || before.Pending == nil):
			c.asked[intent.ID] = true
			another = another || intent.ID != flow
		case kind == spec.KindAnswer:
			question = true
		case intent.ID == deny:
			corrects, denies = true, true
		case intent.ID == affirm:
			corrects = true
		}
	}
	if waiting.For == spec.WaitingOffer && after.Task.Waiting.For != spec.WaitingOffer {
		for slot := range waiting.Offer {
			delete(c.given, slot)
		}
	}
	for _, v := range r.Values {
		var slots []string
		for _, step := range g.Flows[flow].Steps {
			if step.Collect != "" && g.Slots[step.Collect].Entity == v.Entity && (v.Slot == nil || *v.Slot == step.Collect) {
				slots = append(slots, step.Collect)
			}
		}
		for _, slot := range slots {
			switch {
			case len(slots) > 1, another, v.Problem != nil:
				delete(c.given, slot)
			case question && (!corrects || waiting.For == spec.WaitingSlot):
				if waiting.Slot == slot {
					c.given[slot] = v.Value
				} else if before.Pending != nil {
					delete(c.given, slot) // it depends on what is asked when the sentence runs
				}
			case denies && waiting.Offer[slot] == v.Value:
			default:
				c.given[slot] = v.Value
			}
		}
	}
}

// contradicts says what is wrong with a write, or "".
func (c *caller) contradicts(g *spec.Graph, s spec.State, call spec.Call) string {
	if !c.asked[s.Task.Flow] {
		return "nobody asked for it since the last one"
	}
	for _, step := range g.Flows[s.Task.Flow].Steps {
		if step.ID != s.Pending.Step {
			continue
		}
		for parameter, slot := range step.With {
			if last, ok := c.given[slot]; ok && last != call.Arguments[parameter] {
				return fmt.Sprintf("the last %s was %v", slot, last)
			}
		}
	}
	return ""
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
