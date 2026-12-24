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
// agree to its values, by a yes to a confirm or an offer they had heard, and one yes sends one write. And a write the caller
// is owed does go out: once they agreed, or without a confirm gave every value, and then neither changed nor dropped it.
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

	// The caller confirms before the check, so sentences wait between the yes and the write.
	early := []jsonpatch.Patch{
		{Op: "remove", Path: "/flows/book/steps/2"},
		{Op: "add", Path: "/flows/book/steps/4", Value: map[string]any{
			"id": "check", "call": "check", "with": map[string]any{"day": "day", "time": "time"},
			"on": map[string]any{
				"open":  map[string]any{"then": "next"},
				"taken": map[string]any{"then": "offer", "say": "book.taken", "set": map[string]any{"day": "offer_day", "time": "offer_time"}},
				"full":  map[string]any{"then": "ask", "say": "book.full", "clear": []any{"day"}},
			},
		}},
	}
	unconfirmed := []jsonpatch.Patch{{Op: "remove", Path: "/flows/book/steps/4"}, {Op: "remove", Path: "/flows/cancel/steps/1"}}

	for _, c := range []struct {
		title    string
		graph    *spec.Graph
		confirms bool
	}{
		{"visits", loadGraph(t, visits), true},
		{"visits that can be refused", loadGraph(t, visits, refusal...), true},
		{"visits confirmed before the check", loadGraph(t, visits, early...), true},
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
	said := caller{given: spec.Values{}, asked: map[string]bool{}, maybe: map[string]bool{}}
	var log []string
	calls := map[string]string{}
	for range 40 {
		e := randomEvent(g, s, calls, random)
		next, effects, err := Step(g, s, e)
		if err != nil {
			if !strings.Contains(err.Error(), "not supported yet") {
				t.Fatalf("%s: %v", encode(t, e), err)
			}
			if s.Pending != nil || len(s.Kept) > 0 {
				return writes // a sentence that waits needs a handler that isn't supported yet
			}
			continue
		}
		log = append(log, encode(t, e)+"\n    "+encode(t, effects))
		if h, ok := e.(spec.Heard); ok && h.Reading.Complete && !h.Reading.Aside && s.Pending == nil {
			now := agreement(g, s, h.Reading, agreed)
			if s.Aside != nil && agreed != nil {
				// Only an accepted offer of a lookup changes what was agreed for the task it interrupted.
				both := maps.Clone(agreed)
				maps.Copy(both, now)
				now = both
			}
			agreed = now
		}
		said.follow(g, s, next, e)
		said.owe(g, s, next, e, confirms, agreed != nil)
		if said.lost(next) {
			t.Errorf("the write of %s never goes out\n%s", said.owed, strings.Join(log, "\n"))
			return writes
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
			problem := said.contradicts(g, next, call)
			if confirms && !covers(g, next, call, agreed) {
				problem = "nobody agreed to it, only to " + encode(t, agreed)
			}
			if problem != "" {
				t.Errorf("a wrong write: %s\n%s", problem, strings.Join(log, "\n"))
				return writes
			}
			agreed = nil
			if next.Task.Flow == said.owed {
				said.owed = ""
			}
		}
		if s = next; s.Ended {
			return writes
		}
	}
	if said.owed != "" && !carriedOut(t, g, s, said.owed) {
		t.Errorf("the write of %s never goes out\n%s", said.owed, strings.Join(log, "\n"))
	}
	return writes
}

// carriedOut plays a caller who only answers what is asked, and tools that work, until the write of a flow goes out.
func carriedOut(t *testing.T, g *spec.Graph, s spec.State, flow string) bool {
	for range 20 {
		var e spec.Event
		switch waiting := s.Task.Waiting; {
		case s.Pending != nil:
			step := stepOf(g, s)
			for _, outcome := range g.Tools[step.Call].Outcomes {
				if then := step.On[outcome.Name].Then; then == spec.ThenNext || then == spec.ThenFinish {
					fields := map[string]any{}
					for name, field := range outcome.Value.Fields {
						fields[name] = valueOf(g, field.Slot, rand.New(rand.NewPCG(1, 1)))
					}
					e = spec.ToolResult{Call: s.Pending.ID, Outcome: outcome.Name, Fields: fields}
				}
			}
		case waiting.For == spec.WaitingSlot:
			value := valueOf(g, waiting.Slot, rand.New(rand.NewPCG(1, 1)))
			e = sentence([]string{inform}, spec.ValueReading{Entity: g.Slots[waiting.Slot].Entity, Slot: &waiting.Slot, Value: value})
		default:
			e = sentence([]string{affirm})
		}
		next, effects, err := Step(g, s, e)
		if err != nil {
			return strings.Contains(err.Error(), "not supported yet") // nothing to learn from this one
		}
		for _, effect := range effects {
			if call, ok := effect.(spec.Call); ok && next.Task.Flow == flow && g.Tools[call.Tool].Effect == spec.EffectWrite {
				return true
			}
		}
		if s = next; s.Ended {
			return false
		}
	}
	return false
}

// stepOf is the step whose call is pending.
func stepOf(g *spec.Graph, s spec.State) spec.Step {
	for _, step := range g.Flows[s.Task.Flow].Steps {
		if s.Pending != nil && step.ID == s.Pending.Step {
			return step
		}
	}
	return spec.Step{}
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
	maybe map[string]bool // slots named next to a question during a call, which only count if they are asked for
	owed  string          // the flow whose write has to go out
	waits []string        // flows asked for during a call, that wait for the active one
}

// queue follows which requests wait. It says whether the sentence only gives values, all for one of them.
func (c *caller) queue(g *spec.Graph, before, after spec.State, r spec.Reading) (joins bool) {
	flow, onlyValues, now, yes := "", len(r.Values) > 0, false, false
	for _, intent := range r.Intents {
		switch {
		case g.Intents[intent.ID].Kind == spec.KindFlow:
			onlyValues = false
			if flow == "" && intent.ID != before.Task.Flow {
				flow = intent.ID
			}
		case intent.ID == affirm:
			yes = true
		case intent.ID == deny, intent.ID == stopTask:
			onlyValues, now = false, true
			if intent.ID == stopTask && before.Pending != nil {
				c.waits = nil
			}
		case intent.ID != inform && intent.ID != thanks:
			onlyValues = false
		}
	}
	if before.Pending == nil {
		c.waits = slices.DeleteFunc(c.waits, func(f string) bool { return f == flow })
		if yes && after.Pending != nil && after.Task.Flow == before.Task.Flow && flow != "" && writesIn(g, flow) && writesIn(g, after.Task.Flow) {
			c.waits = append(c.waits, flow)
		}
		return false
	}
	if flow != "" && !now && writesIn(g, flow) && (writesIn(g, before.Task.Flow) || before.Aside != nil && before.Aside.Flow != flow) {
		c.waits = append(c.waits, flow)
	}
	return onlyValues && slices.ContainsFunc(c.waits, func(f string) bool {
		return !slices.ContainsFunc(r.Values, func(v spec.ValueReading) bool {
			return !slices.ContainsFunc(g.Flows[f].Steps, func(s spec.Step) bool {
				return s.Collect != "" && g.Slots[s.Collect].Entity == v.Entity && (v.Slot == nil || *v.Slot == s.Collect)
			})
		})
	})
}

func writesIn(g *spec.Graph, flow string) bool {
	return slices.ContainsFunc(g.Flows[flow].Steps, func(s spec.Step) bool { return g.Tools[s.Call].Effect == spec.EffectWrite })
}

// owe follows which write has to go out. Anything that could be a change or a no clears it.
func (c *caller) owe(g *spec.Graph, before, after spec.State, e spec.Event, confirms, agreed bool) {
	switch e := e.(type) {
	case spec.ToolResult:
		if p := before.Pending; p != nil && p.ID == e.Call && before.Task.Flow == c.owed {
			if then := stepOf(g, before).On[e.Outcome].Then; then != spec.ThenNext && then != spec.ThenFinish {
				c.owed = "" // the tool refused it
			}
		}
	case spec.Heard:
		if !e.Reading.Complete || e.Reading.Aside {
			return
		}
		another := false
		for _, intent := range e.Reading.Intents {
			switch {
			case intent.ID == deny, intent.ID == stopTask, intent.ID == goodbye:
				c.owed = ""
			case g.Intents[intent.ID].Kind == spec.KindFlow && intent.ID != before.Task.Flow:
				another = true
				if before.Pending == nil {
					c.owed = "" // it is asked for now, so it can replace the task
				}
			}
		}
		for _, v := range e.Reading.Values {
			for _, step := range g.Flows[c.owed].Steps {
				if step.Collect != "" && g.Slots[step.Collect].Entity == v.Entity {
					c.owed = ""
				}
			}
		}
		yes := before.Pending == nil && before.Task.Waiting.For == spec.WaitingConfirm &&
			slices.ContainsFunc(e.Reading.Intents, func(i spec.IntentReading) bool { return i.ID == affirm })
		if confirms && yes && agreed && (!another || after.Pending != nil) && after.Task.Flow == before.Task.Flow {
			c.owed = before.Task.Flow
		}
	}
	if !confirms && after.Pending != nil && (before.Pending == nil || after.Pending.ID != before.Pending.ID) && hasEveryValue(g, after) {
		c.owed = after.Task.Flow
	}
}

// hasEveryValue says that a flow with a write has all it asks for.
func hasEveryValue(g *spec.Graph, s spec.State) bool {
	for _, step := range g.Flows[s.Task.Flow].Steps {
		if _, ok := s.Task.Slots[step.Collect]; step.Collect != "" && !ok {
			return false
		}
	}
	return writesIn(g, s.Task.Flow)
}

// lost says that the flow of the owed write is gone.
func (c *caller) lost(s spec.State) bool {
	return c.owed != "" && !s.Ended && s.Task.Flow != c.owed && (s.Aside == nil || s.Aside.Flow != c.owed)
}

func (c *caller) follow(g *spec.Graph, before, after spec.State, e spec.Event) {
	switch e := e.(type) {
	case spec.Heard:
		if e.Reading.Complete && !e.Reading.Aside && !c.queue(g, before, after, e.Reading) {
			c.hear(g, before, after, e.Reading)
		}
	case spec.ToolResult:
		if p := before.Pending; p != nil && p.ID == e.Call {
			for _, step := range g.Flows[before.Task.Flow].Steps {
				if step.ID == p.Step && g.Tools[step.Call].Effect == spec.EffectWrite && step.On[e.Outcome].Then == spec.ThenFinish {
					delete(c.asked, before.Task.Flow)
				}
				if step.ID == p.Step && step.On[e.Outcome].Then != spec.ThenNext {
					for slot := range c.maybe {
						delete(c.given, slot)
					}
				}
			}
		}
	}
	if len(after.Kept) == 0 {
		clear(c.maybe)
	}
	c.waits = slices.DeleteFunc(c.waits, func(flow string) bool { return flow == after.Task.Flow })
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
			corrects = corrects || before.Pending == nil // during a call, a yes corrects nothing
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
				} else if _, filled := before.Task.Slots[slot]; before.Pending != nil && filled {
					c.maybe[slot] = true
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
