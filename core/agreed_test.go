package core

import (
	"encoding/json/jsontext"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/fonoster/answr/internal/jsonpatch"
	"github.com/fonoster/answr/spec"
)

// TestRandomWritesAreAgreed holds random conversations, also during calls. A write only goes out with the last values the
// caller gave, and for a request that wasn't carried out yet. With a confirm before each write, it also needs the caller to
// agree to its values, by a yes to a confirm or an offer they had heard, and one yes sends one write. And a write the caller
// is owed does go out: once they agreed, or without a confirm gave every value, and then neither changed nor dropped it. After
// a no, none goes out until there is a yes, a request or a new value for the same flow, and one that could be for a lookup
// doesn't count. What the live model reads in a
// sentence counts from when the sentence was said. A write that failed is retried when the handler says so and nobody objected.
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

	patient := []jsonpatch.Patch{
		{Op: "replace", Path: "/handlers/tool_error", Value: []any{
			map[string]any{"then": "retry", "say": "common.still_there"}, map[string]any{"then": "ask", "say": "common.what_change"}}},
		{Op: "replace", Path: "/handlers/off_map", Value: []any{
			map[string]any{"then": "live", "say": "common.not_understood"}, map[string]any{"then": "stay", "say": "common.not_understood"},
			map[string]any{"then": "finish"}}},
	}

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

	sessions := 1500
	if more, err := strconv.Atoi(os.Getenv("ANSWR_TEST_SESSIONS")); err == nil {
		sessions = more // CI plays more of them without the race detector
	}
	for _, c := range []struct {
		title    string
		graph    *spec.Graph
		confirms bool
	}{
		{"visits", loadGraph(t, visits), true},
		{"visits that can be refused", loadGraph(t, visits, refusal...), true},
		{"visits confirmed before the check", loadGraph(t, visits, early...), true},
		{"visits that retry", loadGraph(t, visits, patient...), true},
		{"visits without a confirm that retry", loadGraph(t, visits, append(patient, unconfirmed...)...), false},
		{"visits without a confirm", loadGraph(t, visits, unconfirmed...), false},
		{"visits without a confirm that can be refused", loadGraph(t, visits, append(refusal, unconfirmed...)...), false},
		{"trips", loadGraph(t, trips), true},
		{"trips, where a no clears the time", loadGraph(t, trips, clearing...), true},
		{"trips, where a no stays", loadGraph(t, trips, staying...), true},
		{"trips without a confirm", withoutConfirms(t, trips), false},
		{"dental", loadGraph(t, dentalGraph), true},
		{"dental without a confirm", withoutConfirms(t, dentalGraph), false},
	} {
		t.Run(c.title, func(t *testing.T) {
			writes := 0
			for seed := range uint64(sessions) {
				writes += agreedSession(t, c.graph, c.confirms, rand.New(rand.NewPCG(seed, 1)))
				if t.Failed() {
					return
				}
			}
			if writes < sessions/75 {
				t.Errorf("only %d writes went out, so this shows little", writes)
			}
		})
	}
}

// TestRandomRequestsAreCarriedOut has a caller who books for Ana Diaz and asks to cancel other visits in the middle of it, in
// every way they can: each visit has its own name, so it shows when a name goes to the wrong task. Each cancellation that
// wasn't taken back is sent, once.
func TestRandomRequestsAreCarriedOut(t *testing.T) {
	unconfirmed := []jsonpatch.Patch{{Op: "remove", Path: "/flows/book/steps/4"}, {Op: "remove", Path: "/flows/cancel/steps/1"}}
	sessions := 2000
	if more, err := strconv.Atoi(os.Getenv("ANSWR_TEST_SESSIONS")); err == nil {
		sessions = more
	}
	for _, c := range []struct {
		title    string
		g        *spec.Graph
		confirms bool
	}{
		{"with a confirm", loadGraph(t, cases+"/graphs/visits.json"), true},
		{"without", loadGraph(t, cases+"/graphs/visits.json", unconfirmed...), false},
	} {
		t.Run(c.title, func(t *testing.T) {
			sent := 0
			for seed := range uint64(sessions) {
				p := &canceler{g: c.g, confirms: c.confirms, random: rand.New(rand.NewPCG(seed, 2))}
				sent += p.session(t)
				if t.Failed() {
					return
				}
			}
			if sent < sessions/2 {
				t.Errorf("only %d cancellations, so this shows little", sent)
			}
		})
	}
}

// canceler is that caller, with the cancellations that have to be sent.
type canceler struct {
	g        *spec.Graph
	confirms bool // every write is confirmed, so a no doesn't take a request back
	random   *rand.Rand

	waits   []string // by name, in the order they were asked for
	last    string   // the one they named last, which "no, Sam Lee" corrects
	unnamed bool     // they asked for one and didn't say the name yet
	hidden  bool     // and only the live model will find that they asked
	sealed  bool     // one of them starts next, so names said now could be for that one
	another bool     // they said no, and then asked for another visit for themselves
	names   int
}

func (c *canceler) session(t *testing.T) (sent int) {
	s, _, err := Step(c.g, spec.State{}, spec.Start{Date: "2026-12-21"})
	if err != nil {
		t.Fatal(err)
	}
	var log []string
	for i := 0; i < 20 || len(c.waits) > 0 || c.unnamed || c.hidden; i++ {
		if i == 120 {
			t.Errorf("these are never canceled: %v\n%s", c.waits, strings.Join(log, "\n"))
			return sent
		}
		e := c.next(s, i < 20)
		next, effects, err := Step(c.g, s, e)
		if err != nil {
			t.Fatalf("%v\n%s", err, strings.Join(log, "\n"))
		}
		log = append(log, encode(t, e)+"\n    "+encode(t, effects))
		for _, effect := range effects {
			say, _ := effect.(spec.Say)
			call, ok := effect.(spec.Call)
			if c.sealed && (call.Tool == "book" || say.Line == "book.confirm") {
				t.Errorf("the booking goes on before the cancellation\n%s", strings.Join(log, "\n"))
				return sent
			}
			if !ok {
				continue
			}
			name := call.Arguments["name"]
			switch {
			case call.Tool == "book" && name != "Ana Diaz":
				t.Errorf("a visit is booked for %v\n%s", name, strings.Join(log, "\n"))
				return sent
			case call.Tool == "cancel":
				i := slices.IndexFunc(c.waits, func(w string) bool { return w == name })
				if i < 0 {
					t.Errorf("nobody asked to cancel the visit of %v, only of %v\n%s", name, c.waits, strings.Join(log, "\n"))
					return sent
				}
				c.waits = slices.Delete(c.waits, i, i+1)
				sent++
			}
		}
		c.another = c.another && (s.Task.Flow != "cancel" || next.Task.Flow != "book")
		s = next
		if c.another && s.Task.Flow == "" {
			t.Errorf("the other visit is forgotten\n%s", strings.Join(log, "\n"))
			return sent
		}
		c.sealed = c.sealed && s.Task.Flow != "cancel" && s.Task.Flow != ""
		if s.Ended {
			t.Errorf("the call is over\n%s", strings.Join(log, "\n"))
			return sent
		}
	}
	return sent
}

// next is what the caller says or gets.
func (c *canceler) next(s spec.State, asks bool) spec.Event {
	booking := s.Task.Flow == "book"
	switch {
	case busy(s) && (c.unnamed || c.hidden && c.random.IntN(2) == 0):
		return c.sayName()
	case busy(s) && booking && asks && c.random.IntN(3) > 0:
		return c.meanwhile(s.Pending != nil && s.Pending.Tool == "book")
	case s.Live != nil:
		if request := "cancel"; s.Stale == 0 && s.Live.Rest.Heard.Text == "hidden" { // and no older answer is due
			c.hidden = false
			return spec.LiveDone{Intent: &request}
		}
		if no := deny; s.Stale == 0 && s.Live.Rest.Heard.Text == "no" && (booking || s.Aside != nil && s.Aside.Flow == "book") {
			return spec.LiveDone{Intent: &no} // it was "no, cancel that visit"
		}
		text := "Parrots can wait outside."
		return spec.LiveDone{Text: &text}
	case s.Pending != nil:
		r := randomResult(c.g, s.Pending.ID, s.Pending.Tool, c.random)
		for r.Outcome == spec.OutcomeError || !worked(c.g, s.Pending.Tool, r) {
			r = randomResult(c.g, s.Pending.ID, s.Pending.Tool, c.random)
		}
		return r
	case booking && asks && c.random.IntN(3) == 0:
		return c.atQuestion(s)
	}
	switch waiting := s.Task.Waiting; {
	case s.Task.Flow == "", waiting.For == spec.WaitingChange && booking:
		c.last = "Ana Diaz"
		return sentence([]string{"book"}, c.value("day"), c.value("time"), called("Ana Diaz"))
	case waiting.For == spec.WaitingSlot && waiting.Slot == "name":
		c.last = "Ana Diaz"
		return sentence([]string{inform}, called("Ana Diaz"))
	case waiting.For == spec.WaitingSlot:
		return sentence([]string{inform}, c.value(waiting.Slot))
	}
	return sentence([]string{affirm})
}

func called(name string) spec.ValueReading {
	return spec.ValueReading{Entity: "person_name", Value: name}
}

func (c *canceler) value(slot string) spec.ValueReading {
	return spec.ValueReading{Entity: c.g.Slots[slot].Entity, Value: valueOf(c.g, slot, c.random)}
}

func (c *canceler) newName() spec.ValueReading {
	c.names++
	c.last = "Leo Marsh " + strconv.Itoa(c.names)
	return called(c.last)
}

// asksFor asks for one more cancellation, by name.
func (c *canceler) asksFor(intents ...string) spec.Heard {
	name := c.newName()
	c.waits = append(c.waits, name.Value.(string))
	return sentence(append(intents, "cancel"), name)
}

// sayName says the name for a cancellation that has none, or first asks for the same again.
func (c *canceler) sayName() spec.Event {
	if !c.unnamed || c.random.IntN(3) == 0 {
		return sentence([]string{"cancel"})
	}
	c.unnamed = false
	name := c.newName()
	c.waits = append(c.waits, name.Value.(string))
	return sentence([]string{inform}, name)
}

// meanwhile is something said during a call or a live turn of the booking. "Book it" while that is being written is about it.
func (c *canceler) meanwhile(writing bool) spec.Event {
	last := len(c.waits) - 1
	switch n := c.random.IntN(14); {
	case n == 0 && last < 0 && !c.sealed: // "cancel my other visit", and the name comes later
		c.unnamed = true
		return sentence([]string{"cancel"})
	case n <= 2 && last < 0 && !c.sealed:
		c.unnamed = true
		return sentence([]string{offMap, "cancel"})
	case n == 3 && last < 0 && !c.sealed:
		c.unnamed, c.hidden = true, true
		h := sentence([]string{offMap})
		h.Text = "hidden"
		return h
	case n <= 5:
		return c.asksFor()
	case n == 6:
		h := c.asksFor(offMap)
		h.Text = pick([]string{"", "no"}, c.random)
		return h
	case n == 7 && last >= 0: // the same again
		c.last = pick(c.waits, c.random)
		return sentence([]string{"cancel"}, called(c.last))
	case n == 8 && last >= 0:
		return sentence([]string{pick([]string{"cancel", offMap}, c.random), "cancel"})
	case n == 9 && slices.Contains(c.waits, c.last) && !c.sealed && !c.hidden: // it was another name
		i := slices.Index(c.waits, c.last)
		name := c.newName()
		c.waits[i] = c.last
		return sentence([]string{pick([]string{inform, deny}, c.random)}, name)
	case n == 10 && !c.sealed && !c.hidden:
		if !c.confirms {
			c.waits = nil
		}
		return sentence([]string{deny})
	case c.sealed && !c.another && !c.hidden && !writing && n >= 11: // "no, cancel that visit. And book Monday"
		c.another = true
		return pick([]spec.Heard{sentence([]string{"book"}, c.value("day")), sentence([]string{"book"}),
			sentence([]string{"book"}, c.value("day"), c.value("time"), called("Ana Diaz"))}, c.random)
	case n == 11 && last >= 0 && !c.hidden:
		c.sealed = true
		return sentence([]string{deny, "cancel"})
	case n == 12 && last >= 0 && !c.sealed && !c.hidden: // "forget it, just cancel that visit"
		h := sentence([]string{stopTask, "cancel"})
		i := 0
		if c.random.IntN(2) == 0 {
			i = c.random.IntN(len(c.waits))
			c.last = c.waits[i]
			h.Reading.Values = []spec.ValueReading{called(c.last)}
		}
		if c.sealed = true; !c.confirms {
			c.waits = []string{c.waits[i]}
		}
		return h
	}
	h := pick([]spec.Heard{sentence([]string{"hours"}), sentence([]string{"opening"}, c.value("day")), sentence([]string{offMap}),
		sentence([]string{"book"})}, c.random)
	if hasIntent(h.Reading, "book") {
		c.last = "" // the next name can be for this booking
	}
	return h
}

// atQuestion asks for a cancellation at an open question of the booking.
func (c *canceler) atQuestion(s spec.State) spec.Event {
	asksYes := s.Task.Waiting.For == spec.WaitingConfirm || s.Task.Waiting.For == spec.WaitingOffer
	h := sentence([]string{"cancel"})
	switch n := c.random.IntN(4); {
	case n == 0 && asksYes:
		return c.asksFor(affirm)
	case n == 1 && len(c.waits) > 0: // the first one that waits
	default:
		h = c.asksFor()
	}
	h.Unheard = c.random.IntN(2) == 0
	c.sealed = h.Unheard
	return h
}

// purposefulEvent is what a caller with something to do would say or get. Random sentences alone seldom have a request
// complete, another one during its call that the matcher misses, and a value for it after that.
func purposefulEvent(g *spec.Graph, s spec.State, calls map[string]string, random *rand.Rand) spec.Event {
	var writing, lookups []string
	for _, id := range slices.Sorted(maps.Keys(g.Flows)) {
		if writesIn(g, id) {
			writing = append(writing, id)
		} else {
			lookups = append(lookups, id)
		}
	}
	request := pick(writing, random)
	var values []spec.ValueReading
	for _, step := range g.Flows[request].Steps {
		if step.Collect != "" {
			values = append(values, spec.ValueReading{Entity: g.Slots[step.Collect].Entity, Slot: &step.Collect, Value: valueOf(g, step.Collect, random)})
		}
	}
	switch {
	case s.Live != nil && random.IntN(2) == 0:
		return spec.LiveDone{Intent: &request}
	case busy(s) && random.IntN(2) == 0:
		v := pick(values, random)
		v.Slot = nil
		sentences := []spec.Heard{sentence([]string{offMap}), sentence([]string{inform}, v), sentence([]string{request}), sentence([]string{request}, v), sentence([]string{deny}, v)}
		if len(lookups) > 0 {
			sentences = append(sentences, sentence([]string{deny, pick(lookups, random)}))
		}
		return pick(sentences, random)
	case !busy(s) && s.Task.Flow == "":
		return sentence([]string{request}, values...)
	case !busy(s):
		return sentence([]string{affirm})
	}
	return randomEvent(g, s, calls, random)
}

// isClearYes says that the yes of a sentence counts, although something else in it wasn't understood.
func isClearYes(g *spec.Graph, r spec.Reading) bool {
	return hasIntent(r, affirm) && !slices.ContainsFunc(r.Intents, func(i spec.IntentReading) bool {
		return slices.Contains([]string{deny, stopTask, goodbye}, i.ID) || g.Intents[i.ID].Kind == spec.KindFlow
	})
}

func withoutConfirms(t *testing.T, file string) *spec.Graph {
	var remove []jsonpatch.Patch
	for id, flow := range loadGraph(t, file).Flows {
		for i, step := range slices.Backward(flow.Steps) {
			if step.Confirm != "" {
				remove = append(remove, jsonpatch.Patch{Op: "remove", Path: jsontext.Pointer(fmt.Sprintf("/flows/%s/steps/%d", id, i))})
			}
		}
	}
	return loadGraph(t, file, remove...)
}

func agreedSession(t *testing.T, g *spec.Graph, confirms bool, random *rand.Rand) (writes int) {
	s, _, err := Step(g, spec.State{}, spec.Start{Context: contextOf(g), Date: "2026-12-21"})
	if err != nil {
		t.Fatal(err)
	}
	var agreed spec.Values    // nil when there is no yes to spend
	var earlier []spec.Values // each yes since the last write, which still counts for a value the caller goes back to
	said := caller{given: spec.Values{}, forAside: spec.Values{}, got: map[string]int{}, asked: map[string]int{}, lastSaid: map[string]int{}, saidAt: map[string]int{}, asks: map[string][]spec.IntentReading{}, overAt: map[string]int{}}
	var log []string
	calls := map[string]string{}
	purposeful := random.IntN(2) == 0
	for range 40 {
		if !busy(s) && random.IntN(5) == 0 { // a yes to a reply that never reached the caller, which agrees to nothing
			yes := sentence([]string{affirm})
			yes.Unheard = true
			next, effects, err := Step(g, s, yes)
			if err != nil {
				t.Fatal(err)
			}
			log = append(log, encode(t, yes)+"\n    "+encode(t, effects))
			if len(effects) == 0 || slices.ContainsFunc(effects, func(e spec.Effect) bool { _, say := e.(spec.Say); return !say }) {
				t.Errorf("a yes to a reply that nobody heard did more than say it again\n%s", strings.Join(log, "\n"))
				return writes
			}
			if waiting := s.Task.Waiting; waiting.For == spec.WaitingConfirm && !s.LiveAsked && effects[len(effects)-1].(spec.Say).Line != waiting.Line {
				t.Errorf("a question that nobody heard didn't come back in full\n%s", strings.Join(log, "\n"))
				return writes
			}
			s = next
		}
		e := randomEvent(g, s, calls, random)
		if purposeful && random.IntN(2) == 0 {
			e = purposefulEvent(g, s, calls, random)
		}
		said.now++
		if h, ok := e.(spec.Heard); ok {
			h.Text = strconv.Itoa(said.now)
			said.saidAt[h.Text], said.asks[h.Text] = said.now, h.Reading.Intents
			e = h
		}
		next, effects, err := Step(g, s, e)
		if err != nil {
			if !strings.Contains(err.Error(), "not supported yet") {
				t.Fatalf("%s: %v", encode(t, e), err)
			}
			continue
		}
		log = append(log, encode(t, e)+"\n    "+encode(t, effects))
		if h, ok := e.(spec.Heard); ok && s.LiveAsked && !busy(s) && next.Live != nil { // it answers the live model, whatever it says
			h.Reading.Intents = append(without(h.Reading.Intents, affirm, deny, stopTask), spec.IntentReading{ID: offMap, Confidence: 1})
			e = h
		}
		if h, ok := e.(spec.Heard); ok && h.Reading.Complete && !h.Reading.Aside && !busy(s) && (!hasIntent(h.Reading, offMap) || isClearYes(g, h.Reading) && next.Live == nil) {
			now := agreement(g, s, h.Reading, agreed)
			if s.Aside != nil && agreed != nil {
				// Only an accepted offer of a lookup changes what was agreed for the task it interrupted.
				both := maps.Clone(agreed)
				maps.Copy(both, now)
				now = both
			}
			agreed = now
		}
		if done, ok := e.(spec.LiveDone); ok && s.Stale == 0 {
			own := spec.Reading{Intents: said.asks[s.Live.Rest.Heard.Text]}
			agreed = handedAgreement(g, s, done, hasIntent(own, deny) || hasIntent(own, stopTask), agreed)
		}
		if agreed != nil {
			earlier = append(earlier, agreed)
		}
		said.follow(g, s, next, e)
		said.owe(g, s, next, e, confirms, agreed != nil)
		h, _ := e.(spec.Heard)
		if _, ok := e.(spec.LiveDone); (ok || hasIntent(h.Reading, offMap) || saysNothing(h.Reading)) && said.lost(next) {
			said.owed = "" // off_map can finish a flow
		}
		if said.lost(next) {
			t.Errorf("the write of %s never goes out\n%s", said.owed, strings.Join(log, "\n"))
			return writes
		}
		if problem := said.wrongReply(g, s, e, effects); problem != "" {
			t.Errorf("%s\n%s", problem, strings.Join(log, "\n"))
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
			if r, ok := e.(spec.ToolResult); ok && s.Pending != nil && s.Pending.ID == r.Call && r.Call == call.Call && len(next.Kept) >= len(s.Kept) {
				if said.objected {
					t.Errorf("a retry the caller didn't want\n%s", strings.Join(log, "\n"))
					return writes
				}
				continue // a retry needs no new yes
			}
			said.objected, said.mayObject = false, false
			said.sentAt = said.now
			writes++
			problem := said.contradicts(g, next, call)
			if confirms && !covers(g, next, call, agreed, earlier) {
				problem = "nobody agreed to it, only to " + encode(t, agreed)
			}
			if said.no == next.Task.Flow {
				problem = "nothing answered the no"
			}
			if problem != "" {
				t.Errorf("a wrong write: %s\n%s", problem, strings.Join(log, "\n"))
				return writes
			}
			agreed, earlier = nil, nil
			if next.Task.Flow == said.owed {
				said.owed = ""
			}
		}
		if s = next; s.Ended {
			return writes
		}
		if s.Task.Flow != said.no && (s.Aside == nil || s.Aside.Flow != said.no) {
			said.no = ""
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
		case s.Live != nil:
			e = liveFailed()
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
		if _, ok := e.(spec.LiveDone); ok && (next.Ended || next.Task.Flow != flow && next.Aside == nil) {
			return true // the last entry of off_map gives up
		}
		if slices.ContainsFunc(s.Kept, func(k spec.Kept) bool {
			return hasIntent(k.Heard.Reading, offMap) || !collects(g, flow, k.Heard.Reading.Values)
		}) && (next.Ended || next.Task.Flow == "") {
			return true // it can do so without the live model
		}
		if s = next; s.Ended {
			return false
		}
	}
	return false
}

// handedAgreement is what the caller has agreed to after the live model hands a sentence back. `no` says that the caller's own
// sentence has a no or a stop.
func handedAgreement(g *spec.Graph, s spec.State, done spec.LiveDone, no bool, before spec.Values) spec.Values {
	if done.Intent == nil && len(done.Values) == 0 || s.Task.Waiting.For != spec.WaitingConfirm && s.Task.Waiting.For != spec.WaitingOffer {
		return before
	}
	r := spec.Reading{Values: done.Values}
	asked := slices.ContainsFunc(s.Live.Rest.Heard.Reading.Intents, func(i spec.IntentReading) bool {
		return g.Intents[i.ID].Kind == spec.KindFlow && (done.Intent == nil || i.ID != *done.Intent)
	})
	if len(r.Values) == 0 && !asked { // or they were for that request
		r.Values = s.Live.Rest.Heard.Reading.Values
	}
	if done.Intent != nil {
		r.Intents = []spec.IntentReading{{ID: *done.Intent}}
	}
	now := agreement(g, s, r, nil)
	if now == nil || no || s.Live.Waited || s.Live.Denied || len(done.Values) == 0 && !hasIntent(r, affirm) {
		if s.Aside != nil {
			return before
		}
		return nil
	}
	both := spec.Values{}
	if s.Aside != nil {
		maps.Copy(both, before)
	}
	maps.Copy(both, now)
	return both
}

func hasIntent(r spec.Reading, id string) bool {
	return slices.ContainsFunc(r.Intents, func(i spec.IntentReading) bool { return i.ID == id })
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
		for _, slot := range slotsIn(g.Lines[step.Confirm].Text) {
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
func covers(g *spec.Graph, s spec.State, call spec.Call, agreed spec.Values, earlier []spec.Values) bool {
	if agreed == nil {
		return false
	}
	var heard []string
	for _, step := range g.Flows[s.Task.Flow].Steps {
		if step.Confirm != "" {
			heard = slotsIn(g.Lines[step.Confirm].Text)
		}
		if step.ID != s.Pending.Step {
			continue
		}
		for parameter, slot := range step.With {
			back := slices.ContainsFunc(earlier, func(yes spec.Values) bool { return yes[slot] == call.Arguments[parameter] })
			if slices.Contains(heard, slot) && agreed[slot] != call.Arguments[parameter] && !back {
				return false
			}
		}
	}
	return true
}

// caller is what the caller said, worked out apart from the runtime. Where that isn't certain, it knows nothing.
type caller struct {
	given    spec.Values    // the last value of each slot of the active flow
	forAside spec.Values    // and of the task a lookup interrupted, said since
	got      map[string]int // by entity: when the active flow last got a value
	asked    map[string]int // how often a flow was asked for, and not carried out yet
	lastSaid map[string]int // when a flow was last asked for, got a value it could use, or had its offer accepted
	done     []done         // the writes that worked
	owed     string         // the flow whose write has to go out
	waits    []request      // the flows that wait for the task
	unsure   bool           // which of them wait, or with what, isn't certain

	no        string // the flow the caller said no to, with no value, yes, request or question about it since
	objected  bool   // they said no or stop since the last write went out
	mayObject bool   // or anything else that could be an objection

	now    int
	sentAt int            // when the last write went out
	saidAt map[string]int // by the text of a sentence, which is unique
	overAt map[string]int // when a flow was last carried out, or failed
	later  []meanwhile
	asks   map[string][]spec.IntentReading // by the text of a sentence
}

// request is a flow that waits, with the values that are certain.
type request struct {
	flow  string
	at    int
	given spec.Values
	got   map[string]int // by entity: when it last got a value
}

// done is a write that worked.
type done struct {
	call spec.Call
	at   int // when it was sent
}

// meanwhile is a sentence said during a call or a live turn, and what was known before it.
type meanwhile struct {
	at     int
	flow   string
	r      spec.Reading
	before spec.Values
}

// wrongReply finds a reply that is wrong whatever the writes are, or gives "".
func (c *caller) wrongReply(g *spec.Graph, s spec.State, e spec.Event, effects []spec.Effect) string {
	calls := func(id string) bool {
		return slices.ContainsFunc(effects, func(e spec.Effect) bool {
			call, ok := e.(spec.Call)
			return ok && (id == "" && g.Tools[call.Tool].Effect == spec.EffectWrite || call.Call == id)
		})
	}
	switch e := e.(type) {
	case spec.LiveDone:
		bye := slices.ContainsFunc(effects, func(e spec.Effect) bool { line, ok := e.(spec.Say); return ok && line.Line == spec.LineGoodbye })
		if s.Stale == 0 && s.Live.Waited && s.Task.Waiting.For != "" && bye {
			return "a sentence said before the question ends the call"
		}
	case spec.Heard:
		held := s.Task.Flow != "" && s.Task.Waiting.For == "" && !busy(s)
		only := !slices.ContainsFunc(e.Reading.Intents, func(i spec.IntentReading) bool { return i.ID != greet && i.ID != repeat })
		if held && only && len(e.Reading.Values) == 0 && calls("") {
			return "a greeting or a repeat sends a write"
		}
	case spec.ToolResult:
		if p := s.Pending; p != nil && p.ID == e.Call && !worked(g, p.Tool, e) && g.Tools[p.Tool].Effect == spec.EffectWrite {
			step := stepOf(g, s)
			if errorHandlers(g, step)[0].Then == spec.ThenRetry && s.Handled[toolError] == 0 && !c.mayObject && !calls(p.ID) {
				return "a write nobody objected to isn't retried"
			}
		}
	}
	return ""
}

// isOver says that a flow was carried out, or failed, after a sentence was said.
func (c *caller) isOver(flow, text string) bool { return c.overAt[flow] > c.saidAt[text] }

// giveTo takes the values said since a sentence away from the active flow, when the live model reads another request in it.
func (c *caller) giveTo(g *spec.Graph, s spec.State, flow string, sure bool) {
	var since []meanwhile
	sure = sure && len(c.waits) == 0
	for _, m := range c.later {
		if m.at <= c.saidAt[s.Live.Rest.Heard.Text] || len(m.r.Values) == 0 {
			continue
		}
		if m.flow != s.Task.Flow { // said during a lookup
			c.forget(g, s, m.r.Values)
			sure = false
			continue
		}
		since = append(since, m)
		c.forget(g, s, m.r.Values)
		sure = sure && onlyInforms(m.r) && collects(g, flow, m.r.Values)
	}
	if sure && len(since) > 0 {
		for _, step := range g.Flows[s.Task.Flow].Steps {
			for _, m := range since {
				for _, v := range m.r.Values {
					if value, ok := since[0].before[step.Collect]; ok && step.Collect != "" && g.Slots[step.Collect].Entity == v.Entity {
						c.given[step.Collect] = value
					}
				}
			}
		}
	}
}

func errorHandlers(g *spec.Graph, step spec.Step) []spec.Branch {
	if len(step.Handlers.ToolError) > 0 {
		return step.Handlers.ToolError
	}
	return g.Handlers.ToolError
}

// asksOnError says that the next entry for an error of the pending call is a question, so the flow goes on.
func asksOnError(g *spec.Graph, s spec.State) bool {
	step := stepOf(g, s)
	list := errorHandlers(g, step)
	i := min(s.Handled[toolError], len(list)-1)
	for s.Pending.Objected && g.Tools[step.Call].Effect == spec.EffectWrite && i < len(list)-1 && list[i].Then == spec.ThenRetry {
		i++ // a write they objected to isn't retried
	}
	next := list[i]
	return next.Then == spec.ThenAsk && next.Say != ""
}

// collects says that a flow asks for all of these values.
func collects(g *spec.Graph, flow string, values []spec.ValueReading) bool {
	return !slices.ContainsFunc(values, func(v spec.ValueReading) bool {
		return !slices.ContainsFunc(g.Flows[flow].Steps, func(s spec.Step) bool {
			return s.Collect != "" && g.Slots[s.Collect].Entity == v.Entity && (v.Slot == nil || *v.Slot == s.Collect)
		})
	})
}

// live follows a sentence that the live model hands back. Its values can run late, so nothing is certain about those slots.
func (c *caller) live(g *spec.Graph, s spec.State, done spec.LiveDone) {
	if done.Intent == nil && len(done.Values) == 0 {
		return
	}
	r := spec.Reading{Intents: slices.Clone(s.Live.Rest.Heard.Reading.Intents), Values: slices.Concat(done.Values, s.Live.Rest.Heard.Reading.Values)}
	waits := ""
	if done.Intent != nil {
		r.Intents = append(r.Intents, spec.IntentReading{ID: *done.Intent})
		again := slices.ContainsFunc(c.waits, func(q request) bool { return q.flow == *done.Intent })
		if writesIn(g, *done.Intent) && (s.Live.Waited || again) && *done.Intent != s.Task.Flow && !c.isOver(*done.Intent, s.Live.Rest.Heard.Text) {
			waits = *done.Intent
		}
	}
	r.Intents = append(r.Intents, slices.DeleteFunc(slices.Clone(c.asks[s.Live.Rest.Heard.Text]), func(i spec.IntentReading) bool {
		return i.ID == s.Task.Flow || g.Intents[i.ID].Kind != spec.KindFlow || hasIntent(r, i.ID) // it is in the list already
	})...)
	c.owed = ""
	said := c.saidAt[s.Live.Rest.Heard.Text]
	read := r
	if done.Intent != nil && !hasIntent(s.Live.Rest.Heard.Reading, *done.Intent) { // what it named takes the place of what we heard
		read.Intents = slices.DeleteFunc(slices.Clone(r.Intents), func(i spec.IntentReading) bool { return i.ID != *done.Intent && g.Intents[i.ID].Kind == spec.KindFlow })
	}
	if hasIntent(r, stopTask) || isBareNo(g, s, read) {
		c.dropUnconfirmed(g, s, said)
	}
	for _, intent := range r.Intents {
		if g.Intents[intent.ID].Kind == spec.KindFlow && !c.isOver(intent.ID, s.Live.Rest.Heard.Text) {
			c.asked[intent.ID]++ // "forget it, cancel my visit"
			c.lastSaid[intent.ID] = c.now
		}
	}
	for flow := range g.Flows {
		if len(r.Values) > 0 {
			c.lastSaid[flow] = c.now
		}
	}
	clear(c.forAside)
	c.unsure = c.unsure || len(c.waits) > 0 || waits != ""
	c.forget(g, s, r.Values)
	for i := range c.later {
		known := caller{given: c.later[i].before}
		known.forget(g, s, r.Values)
	}
	if waits != "" {
		alone := !slices.ContainsFunc(r.Intents, func(i spec.IntentReading) bool { return i.ID != waits && g.Intents[i.ID].Kind == spec.KindFlow })
		if writesIn(g, s.Task.Flow) {
			c.giveTo(g, s, waits, alone)
		}
		c.waits = append(c.waits, request{flow: waits, at: c.now, given: spec.Values{}, got: map[string]int{}})
	}
	for slot := range s.Task.Waiting.Offer {
		delete(c.given, slot) // they may have accepted it
	}
	if s.Aside != nil && !s.Live.Waited {
		s.Live = nil // "no, Friday" answers the question of the lookup
	}
	c.answer(g, s, r)
	for _, m := range c.later {
		aboutLookup := slices.ContainsFunc(m.r.Intents, func(i spec.IntentReading) bool { return g.Intents[i.ID].Kind == spec.KindFlow && !writesIn(g, i.ID) })
		if m.at > said && (len(m.r.Values) > 0 && !aboutLookup || hasIntent(m.r, c.no) && !hasIntent(m.r, deny)) {
			c.no = "" // a value or a request said after the no can answer it
		}
	}
}

// answer follows a no until something answers it. "No, cancel my visit" is answered by the other flow, and "no, and when is
// the first opening?" isn't.
func (c *caller) answer(g *spec.Graph, s spec.State, r spec.Reading) {
	active, no, lookup := s.Task.Flow, hasIntent(r, deny), false
	if no && writesIn(g, active) {
		c.no = active
	}
	if aside := s.Aside; no && busy(s) && aside != nil && writesIn(g, aside.Flow) {
		c.no = aside.Flow // said during a lookup, it can be about the flow it interrupted
	}
	request := slices.ContainsFunc(r.Intents, func(i spec.IntentReading) bool {
		lookup = lookup || i.ID != active && g.Intents[i.ID].Kind == spec.KindFlow && !writesIn(g, i.ID)
		return i.ID == c.no && !no
	})
	value := !lookup && slices.ContainsFunc(r.Values, func(v spec.ValueReading) bool {
		return c.no != "" && collects(g, c.no, []spec.ValueReading{v}) && (hasIntent(r, c.no) || !forLookup(g, s, c.no, v))
	})
	if request || value || hasIntent(r, affirm) && (active == c.no || s.Task.Waiting.For == spec.WaitingOffer) {
		c.no = ""
	}
	c.objected = c.objected || no || hasIntent(r, stopTask)
}

// forLookup says that a value could be for a lookup that is active or waits, and not only for the flow, which the caller
// didn't go back to since.
func forLookup(g *spec.Graph, s spec.State, flow string, v spec.ValueReading) bool {
	lookups := []string{s.Task.Flow}
	for _, k := range s.Kept {
		if hasIntent(k.Heard.Reading, flow) {
			lookups = nil
		}
		for _, i := range k.Heard.Reading.Intents {
			lookups = append(lookups, i.ID)
		}
	}
	return slices.ContainsFunc(lookups, func(id string) bool {
		return g.Intents[id].Kind == spec.KindFlow && !writesIn(g, id) && collects(g, id, []spec.ValueReading{v})
	})
}

// forget drops what we knew about the slots these values can go to.
func (c *caller) forget(g *spec.Graph, s spec.State, values []spec.ValueReading) {
	for _, v := range values {
		for _, step := range g.Flows[s.Task.Flow].Steps {
			if step.Collect != "" && g.Slots[step.Collect].Entity == v.Entity {
				delete(c.given, step.Collect)
			}
		}
	}
}

// queue follows which requests wait, and says whether the values of a sentence went to one of them. When that isn't certain,
// neither is anything about those values.
func (c *caller) queue(g *spec.Graph, before, after spec.State, r spec.Reading) (joins, certain bool) {
	flow, own := "", false
	for _, intent := range r.Intents {
		if g.Intents[intent.ID].Kind == spec.KindFlow {
			own = own || intent.ID == before.Task.Flow
			if flow == "" && intent.ID != before.Task.Flow {
				flow = intent.ID
			}
		}
	}
	aside := before.Aside != nil && flow == before.Aside.Flow
	no, stop := hasIntent(r, deny), hasIntent(r, stopTask)
	switch {
	case stop || hasIntent(r, offMap):
		c.unsure = c.unsure || len(c.waits) > 0
		return false, len(c.waits) == 0 && !c.unsure
	case flow != "" && writesIn(g, flow) && !aside:
		again := slices.ContainsFunc(c.waits, func(q request) bool { return q.flow == flow })
		if again || no {
			c.unsure = true
			return false, false
		}
		if busy(before) || after.Task.Flow != flow {
			q := request{flow: flow, at: c.now, given: spec.Values{}, got: map[string]int{}}
			q.hear(g, r.Values, c.now)
			c.waits = append(c.waits, q)
		}
		return false, false
	case len(c.waits) == 0 || len(r.Values) == 0:
		return false, !c.unsure
	case flow != "" || own || !busy(before):
		return false, !c.unsure
	case c.unsure || before.Aside != nil || !writesIn(g, before.Task.Flow):
		c.unsure = true
		return false, false
	}
	since := c.waits[len(c.waits)-1].at
	var got []int
	fits := -1
	for i, q := range c.waits {
		if slices.ContainsFunc(r.Values, func(v spec.ValueReading) bool { return q.got[v.Entity] >= since }) {
			got = append(got, i)
		}
		if collects(g, q.flow, r.Values) {
			fits = i
		}
	}
	task := slices.ContainsFunc(r.Values, func(v spec.ValueReading) bool { return c.got[v.Entity] > since })
	switch {
	case task || len(got) > 1:
		fits = -1
	case len(got) == 1 && !collects(g, c.waits[got[0]].flow, r.Values), len(got) == 0 && no && collects(g, before.Task.Flow, r.Values):
		fits = -1
	case len(got) == 1:
		fits = got[0]
	}
	if fits < 0 {
		return false, true
	}
	c.waits[fits].hear(g, r.Values, c.now)
	return true, true
}

// hear gives a request its values. Only those with one slot to go to are certain.
func (q *request) hear(g *spec.Graph, values []spec.ValueReading, now int) {
	for _, v := range values {
		q.got[v.Entity] = now
		slots := slotsFor(g, q.flow, v)
		for _, slot := range slots {
			delete(q.given, slot)
			if len(slots) == 1 && v.Slot == nil && v.Problem == nil {
				q.given[slot] = v.Value
			}
		}
	}
}

// slotsFor are the slots of a flow that a value can go to.
func slotsFor(g *spec.Graph, flow string, v spec.ValueReading) []string {
	var slots []string
	for _, step := range g.Flows[flow].Steps {
		if step.Collect != "" && g.Slots[step.Collect].Entity == v.Entity {
			slots = append(slots, step.Collect)
		}
	}
	return slots
}

// isBareNo says that a no can be about anything that was asked for.
func isBareNo(g *spec.Graph, s spec.State, r spec.Reading) bool {
	flow := slices.IndexFunc(r.Intents, func(i spec.IntentReading) bool {
		return i.ID != s.Task.Flow && g.Intents[i.ID].Kind == spec.KindFlow
	})
	lookup := s.Task.Flow != "" && hasIntent(r, s.Task.Flow) && !writesIn(g, s.Task.Flow)
	if flow >= 0 {
		lookup = !writesIn(g, r.Intents[flow].ID) // of two flows, the first one counts
	}
	return hasIntent(r, deny) && (flow < 0 && len(r.Values) == 0 || lookup)
}

// dropUnconfirmed takes back the requests that wait and wouldn't ask before they write: after a stop, a failure or a no that
// can be about them, they need to be asked for again. That may have been done already, when only the live model finds the no.
func (c *caller) dropUnconfirmed(g *spec.Graph, s spec.State, said int, but ...string) {
	c.waits = slices.DeleteFunc(c.waits, func(q request) bool {
		since := slices.ContainsFunc(c.later, func(m meanwhile) bool { return m.at > said && hasIntent(m.r, q.flow) })
		if since || slices.Contains(but, q.flow) || slices.ContainsFunc(g.Flows[q.flow].Steps, func(s spec.Step) bool { return s.Confirm != "" }) {
			return false
		}
		if c.asked[q.flow] = 0; q.flow == s.Task.Flow || s.Aside != nil && q.flow == s.Aside.Flow {
			c.asked[q.flow] = 1
		}
		return true
	})
}

// confirmed says that a flow asks for a yes before it writes.
func confirmed(g *spec.Graph, flow string) bool {
	return slices.ContainsFunc(g.Flows[flow].Steps, func(s spec.Step) bool { return s.Confirm != "" })
}

func writesIn(g *spec.Graph, flow string) bool {
	return slices.ContainsFunc(g.Flows[flow].Steps, func(s spec.Step) bool { return g.Tools[s.Call].Effect == spec.EffectWrite })
}

// owe follows which write has to go out. Anything that could be a change or a no clears it.
func (c *caller) owe(g *spec.Graph, before, after spec.State, e spec.Event, confirms, agreed bool) {
	switch e := e.(type) {
	case spec.ToolResult:
		if p := before.Pending; p != nil && p.ID == e.Call && before.Task.Flow == c.owed {
			then := stepOf(g, before).On[e.Outcome].Then
			if then != spec.ThenNext && then != spec.ThenFinish || !worked(g, p.Tool, e) {
				c.owed = "" // the tool refused it, or failed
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
				if !busy(before) {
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
		yes := !busy(before) && !hasIntent(e.Reading, offMap) && before.Task.Waiting.For == spec.WaitingConfirm &&
			slices.ContainsFunc(e.Reading.Intents, func(i spec.IntentReading) bool { return i.ID == affirm })
		if confirms && yes && agreed && (!another || after.Pending != nil) && after.Task.Flow == before.Task.Flow {
			c.owed = before.Task.Flow
		}
	}
	noWaits := slices.ContainsFunc(after.Kept, func(k spec.Kept) bool { return hasIntent(k.Heard.Reading, deny) })
	if !confirms && !c.objected && !noWaits && after.Pending != nil && (before.Pending == nil || after.Pending.ID != before.Pending.ID) && hasEveryValue(g, after) {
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
		if !e.Reading.Complete || e.Reading.Aside {
			return
		}
		if hasIntent(e.Reading, stopTask) || busy(before) && isBareNo(g, before, e.Reading) {
			if before.Live != nil {
				for _, intent := range before.Live.Rest.Heard.Reading.Intents {
					active := intent.ID == before.Task.Flow || before.Aside != nil && intent.ID == before.Aside.Flow
					if !active && writesIn(g, intent.ID) {
						c.waits = append(c.waits, request{flow: intent.ID})
					}
				}
			}
			c.dropUnconfirmed(g, before, c.now)
		}
		stopped := slices.ContainsFunc(before.Kept, func(k spec.Kept) bool { return hasIntent(k.Heard.Reading, stopTask) }) ||
			slices.ContainsFunc(before.Requests, func(q spec.Request) bool { return q.Now > 0 })
		for _, intent := range e.Reading.Intents {
			another := len(e.Reading.Values) > 0 && confirmed(g, intent.ID) // "and one on Monday", which asks for its own yes
			if g.Intents[intent.ID].Kind == spec.KindFlow && (intent.ID != before.Task.Flow || !busy(before) || stopped || another) {
				c.asked[intent.ID]++
			}
			c.lastSaid[intent.ID] = c.now
		}
		for flow := range g.Flows {
			if slices.ContainsFunc(e.Reading.Values, func(v spec.ValueReading) bool { return collects(g, flow, []spec.ValueReading{v}) }) {
				c.lastSaid[flow] = c.now
			}
		}
		if before.Task.Waiting.For == spec.WaitingOffer && hasIntent(e.Reading, affirm) {
			c.lastSaid[before.Task.Flow] = c.now
		}
		joins, certain := c.queue(g, before, after, e.Reading)
		c.objected = c.objected || hasIntent(e.Reading, deny)
		switch {
		case joins:
			c.answer(g, before, spec.Reading{Intents: e.Reading.Intents}) // the value is for a request, and a no counts for the task
		case !certain && hasIntent(e.Reading, deny) && len(e.Reading.Values) > 0:
			c.no = ""
		default:
			c.answer(g, before, e.Reading)
		}
		if busy(before) {
			known := maps.Clone(c.given)
			liveValues := before.Live != nil && len(before.Live.Rest.Heard.Reading.Values) > 0
			if !liveValues && !slices.ContainsFunc(before.Kept, func(k spec.Kept) bool { return len(k.Heard.Reading.Values) > 0 }) {
				for slot, value := range before.Task.Slots {
					if _, ok := known[slot]; !ok {
						known[slot] = value
					}
				}
			}
			c.later = append(c.later, meanwhile{c.now, before.Task.Flow, e.Reading, known})
			c.mayObject = c.mayObject || hasIntent(e.Reading, deny) || hasIntent(e.Reading, stopTask) || len(e.Reading.Values) > 0 && !joins
		}
		lookupWaits := slices.ContainsFunc(before.Kept, func(k spec.Kept) bool { // it can take a value that it wasn't asked with
			return slices.ContainsFunc(k.Heard.Reading.Intents, func(i spec.IntentReading) bool {
				return g.Intents[i.ID].Kind == spec.KindFlow && !writesIn(g, i.ID) && slices.ContainsFunc(e.Reading.Values, func(v spec.ValueReading) bool {
					return collects(g, i.ID, []spec.ValueReading{v}) && !slices.ContainsFunc(k.Heard.Reading.Values, func(has spec.ValueReading) bool {
						return has.Entity == v.Entity && has.Problem == nil
					})
				})
			})
		})
		if busy(before) && hasIntent(e.Reading, stopTask) {
			c.given = spec.Values{} // it discards what waits
		}
		if offer := before.Task.Waiting; offer.For == spec.WaitingOffer && after.Task.Waiting.For != spec.WaitingOffer {
			for slot := range offer.Offer {
				delete(c.given, slot) // they may have accepted it
			}
		}
		again := busy(before) && hasIntent(e.Reading, before.Task.Flow) // it can be for this run or for another one
		if !certain || again || hasIntent(e.Reading, offMap) || busy(before) && lookupWaits || before.Pending != nil && hasIntent(e.Reading, stopTask) || before.Live != nil && (joins || len(e.Reading.Intents) > 0 && !onlyInforms(e.Reading)) {
			c.forget(g, before, e.Reading.Values) // it isn't certain when these run, and for which flow
		} else if !joins {
			c.hear(g, before, after, e.Reading)
		}
		if !joins {
			c.hearForAside(g, before, e.Reading, certain && len(c.waits) == 0 && !hasIntent(e.Reading, offMap) && !hasIntent(e.Reading, stopTask))
			for _, v := range e.Reading.Values {
				if busy(before) && !onlyFor(g, before.Task.Flow, e.Reading) {
					continue // a flow that is asked for takes its values
				}
				if collects(g, before.Task.Flow, []spec.ValueReading{v}) || busy(before) && before.Aside != nil && collects(g, before.Aside.Flow, []spec.ValueReading{v}) {
					c.got[v.Entity] = c.now
				}
			}
		}
	case spec.LiveDone:
		if before.Stale == 0 {
			c.live(g, before, e)
		}
	case spec.ToolResult:
		if p := before.Pending; p != nil && p.ID == e.Call {
			// "Forget it" or "no, cancel my visit", said during the call, can end the flow too.
			stopped := slices.ContainsFunc(before.Kept, func(k spec.Kept) bool {
				return hasIntent(k.Heard.Reading, stopTask) || hasIntent(k.Heard.Reading, deny)
			})
			failed := !worked(g, p.Tool, e) && !asksOnError(g, before) && before.Aside == nil && after.Aside == nil && after.Task.Flow != before.Task.Flow
			if failed {
				c.overAt[before.Task.Flow] = c.now
			}
			if failed && !stopped {
				c.asked[before.Task.Flow]--
				if writesIn(g, before.Task.Flow) {
					var instead []string // "not that, cancel my visit": asked for in place of the task that failed
					for _, q := range before.Requests {
						if q.Now > 0 {
							instead = append(instead, q.Flow)
						}
					}
					c.dropUnconfirmed(g, after, c.now, instead...)
				}
			}
			for _, step := range g.Flows[before.Task.Flow].Steps {
				if step.ID == p.Step && g.Tools[step.Call].Effect == spec.EffectWrite && step.On[e.Outcome].Then == spec.ThenFinish {
					c.overAt[before.Task.Flow] = c.now
					c.asked[before.Task.Flow] = max(c.asked[before.Task.Flow]-1, 0)
					c.done = append(c.done, done{spec.Call{Tool: p.Tool, Arguments: p.Arguments}, c.sentAt})
				}
			}
		}
	}
	if before.Task.Flow != after.Task.Flow {
		c.startsWith(before, after)
	} else if len(after.Requests) < len(before.Requests) { // one cancellation after another
		c.given, c.unsure = spec.Values{}, true
	}
	if after.Aside == nil {
		clear(c.forAside)
	}
	if len(after.Requests) == 0 {
		c.waits, c.unsure = nil, false
	}
	c.unsure = c.unsure || len(after.Requests) != len(c.waits) || after.Live != nil && mayAsk(g, after.Live.Rest) ||
		slices.ContainsFunc(after.Kept, func(k spec.Kept) bool {
			return mayAsk(g, k) && slices.ContainsFunc([]string{offMap, stopTask, deny}, func(id string) bool { return hasIntent(k.Heard.Reading, id) })
		})
}

// mayAsk says that a sentence with a no or a stop, or off the map, has a request, which only counts once that is dealt with.
func mayAsk(g *spec.Graph, k spec.Kept) bool {
	return slices.ContainsFunc(k.Heard.Reading.Intents, func(i spec.IntentReading) bool { return writesIn(g, i.ID) })
}

// startsWith is what the caller said for the flow that is active now.
func (c *caller) startsWith(before, after spec.State) {
	c.given, c.got = spec.Values{}, map[string]int{}
	if before.Aside != nil && before.Aside.Flow == after.Task.Flow {
		c.given = maps.Clone(c.forAside)
		for slot := range before.Task.Waiting.Offer {
			delete(c.given, slot) // they may have accepted it
		}
	}
	c.unsure = c.unsure || len(c.waits) > 0 && (before.Aside != nil || after.Aside != nil)
	i := slices.IndexFunc(c.waits, func(q request) bool { return q.flow == after.Task.Flow })
	if i < 0 {
		return
	}
	if !c.unsure && len(after.Requests) == len(c.waits)-1 {
		c.given = c.waits[i].given
	}
	c.waits = slices.Delete(c.waits, i, i+1)
}

// hearForAside follows what the caller says during a lookup about the task it interrupted.
func (c *caller) hearForAside(g *spec.Graph, s spec.State, r spec.Reading, certain bool) {
	if s.Aside == nil {
		return
	}
	certain = certain && !slices.ContainsFunc(r.Intents, func(i spec.IntentReading) bool { return g.Intents[i.ID].Kind == spec.KindFlow }) &&
		collects(g, s.Aside.Flow, r.Values) && !slices.ContainsFunc(r.Values, func(v spec.ValueReading) bool { return collects(g, s.Task.Flow, []spec.ValueReading{v}) })
	for _, v := range r.Values {
		for _, slot := range slotsFor(g, s.Aside.Flow, v) {
			delete(c.forAside, slot)
			if certain && v.Problem == nil && len(slotsFor(g, s.Aside.Flow, v)) == 1 {
				c.forAside[slot] = v.Value
			}
		}
	}
}

// onlyFor says that a sentence asks for no other flow than this one.
func onlyFor(g *spec.Graph, flow string, r spec.Reading) bool {
	return !slices.ContainsFunc(r.Intents, func(i spec.IntentReading) bool { return i.ID != flow && g.Intents[i.ID].Kind == spec.KindFlow })
}

func onlyInforms(r spec.Reading) bool {
	return !slices.ContainsFunc(r.Intents, func(i spec.IntentReading) bool { return i.ID != inform })
}

func (c *caller) hear(g *spec.Graph, before, after spec.State, r spec.Reading) {
	flow, waiting := before.Task.Flow, before.Task.Waiting
	denies := hasIntent(r, deny)
	another := slices.ContainsFunc(r.Intents, func(i spec.IntentReading) bool { return i.ID != flow && g.Intents[i.ID].Kind == spec.KindFlow })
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
			case denies && waiting.Offer[slot] == v.Value:
			default:
				c.given[slot] = v.Value
			}
		}
	}
}

// contradicts says what is wrong with a write, or "".
func (c *caller) contradicts(g *spec.Graph, s spec.State, call spec.Call) string {
	if c.asked[s.Task.Flow] < 1 {
		return "nobody asked for it since the last one"
	}
	for _, d := range c.done {
		if d.call.Tool == call.Tool && maps.Equal(d.call.Arguments, call.Arguments) && c.lastSaid[s.Task.Flow] <= d.at {
			return "it was done already, and nobody asked for it again"
		}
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
