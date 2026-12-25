package core

import (
	"encoding/json/jsontext"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"reflect"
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
// a no, none goes out until there is a later value, yes, request or question about the same flow. What the live model reads in a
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
		sentences := []spec.Heard{sentence([]string{offMap}), sentence([]string{inform}, v), sentence([]string{request})}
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
	said := caller{given: spec.Values{}, asked: map[string]bool{}, maybe: map[string]bool{}, saidAt: map[string]int{}, overAt: map[string]int{}}
	var log []string
	calls := map[string]string{}
	questions := questionsOf(g)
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
			if waiting := s.Task.Waiting; waiting.For == spec.WaitingConfirm && effects[len(effects)-1].(spec.Say).Line != waiting.Line {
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
			said.saidAt[h.Text] = said.now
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
		if h, ok := e.(spec.Heard); ok && h.Reading.Complete && !h.Reading.Aside && !busy(s) && !hasIntent(h.Reading, offMap) {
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
			agreed = handedAgreement(g, s, done, agreed)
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
			if line, ok := effect.(spec.Say); ok {
				if flows := questions[line.Line]; slices.Contains(flows, said.no) || slices.Contains(flows, "") && (s.Task.Flow == said.no || next.Task.Flow == said.no) {
					said.no = ""
				}
			}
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
		if aside := s.Aside; aside != nil && aside.Flow == said.no && next.Task.Flow == said.no && !reflect.DeepEqual(aside.Slots, next.Task.Slots) {
			said.no = "" // the lookup gave it another value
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
		if s = next; s.Ended {
			return false
		}
	}
	return false
}

// handedAgreement is what the caller has agreed to after the live model hands a sentence back.
func handedAgreement(g *spec.Graph, s spec.State, done spec.LiveDone, before spec.Values) spec.Values {
	if done.Intent == nil && len(done.Values) == 0 || s.Task.Waiting.For != spec.WaitingConfirm && s.Task.Waiting.For != spec.WaitingOffer {
		return before
	}
	r := spec.Reading{Values: done.Values}
	if len(r.Values) == 0 {
		r.Values = s.Live.Rest.Heard.Reading.Values
	}
	if done.Intent != nil {
		r.Intents = []spec.IntentReading{{ID: *done.Intent}}
	}
	now := agreement(g, s, r, nil)
	if now == nil || s.Live.Waited || s.Live.Denied || len(done.Values) == 0 && !hasIntent(r, affirm) {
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

// questionsOf are the lines that ask something, with the flows they ask it for. For a line any flow can say, that is "".
func questionsOf(g *spec.Graph) map[string][]string {
	questions := map[string][]string{}
	add := func(flow string, lines ...string) {
		for _, line := range lines {
			questions[line] = append(questions[line], flow)
		}
	}
	branches := func(flow string, list []spec.Branch) {
		for _, b := range list {
			if b.Then == spec.ThenAsk || b.Then == spec.ThenOffer {
				add(flow, b.Say, b.Again)
			}
		}
	}
	add("", g.Completed.Say)
	branches("", slices.Concat(g.Handlers.No, g.Handlers.ToolError))
	for id, flow := range g.Flows {
		for _, step := range flow.Steps {
			add(id, step.Ask, step.Confirm, step.Again, step.Invalid, step.Partial)
			branches(id, slices.Concat(step.Handlers.No, step.Handlers.ToolError))
			branches(id, slices.Collect(maps.Values(step.On)))
		}
	}
	return questions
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
func covers(g *spec.Graph, s spec.State, call spec.Call, agreed spec.Values, earlier []spec.Values) bool {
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
	given spec.Values     // the last value of each slot of the active flow
	asked map[string]bool // flows asked for and not carried out yet
	maybe map[string]bool // slots named next to a question during a call, which only count if they are asked for
	owed  string          // the flow whose write has to go out
	waits []string        // flows asked for during a call, that wait for the active one

	no        string // the flow the caller said no to, with no value, yes, request or question about it since
	objected  bool   // they said no or stop since the last write went out
	mayObject bool   // or anything else that could be an objection

	now    int
	saidAt map[string]int // by the text of a sentence, which is unique
	overAt map[string]int // when a flow was last carried out, or failed
	later  []meanwhile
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
		if m.at <= c.saidAt[s.Live.Rest.Heard.Text] || m.flow != s.Task.Flow || len(m.r.Values) == 0 {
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

// requestTakes says that one of the sentences that wait asks for another write, and that it collects all of these values.
func requestTakes(g *spec.Graph, s spec.State, values []spec.ValueReading) bool {
	return slices.ContainsFunc(s.Kept, func(k spec.Kept) bool {
		return slices.ContainsFunc(k.Heard.Reading.Intents, func(i spec.IntentReading) bool {
			return i.ID != s.Task.Flow && writesIn(g, i.ID) && collects(g, i.ID, values)
		})
	})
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
		if writesIn(g, *done.Intent) && s.Live.Waited && *done.Intent != s.Task.Flow && !c.isOver(*done.Intent, s.Live.Rest.Heard.Text) {
			waits = *done.Intent
		}
	}
	c.owed = ""
	if hasIntent(r, deny) || hasIntent(r, stopTask) {
		c.dropUnconfirmed(g)
	}
	for _, intent := range r.Intents {
		if g.Intents[intent.ID].Kind == spec.KindFlow && !c.isOver(intent.ID, s.Live.Rest.Heard.Text) {
			c.asked[intent.ID] = true // "forget it, cancel my visit"
		}
	}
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
		c.waits = append(c.waits, waits)
	}
	for slot := range s.Task.Waiting.Offer {
		delete(c.given, slot) // they may have accepted it
	}
	said := c.saidAt[s.Live.Rest.Heard.Text]
	if s.Aside != nil && !s.Live.Waited {
		s.Live = nil // "no, Friday" answers the question of the lookup
	}
	c.answer(g, s, r)
	for _, m := range c.later {
		if m.at > said && len(m.r.Values) > 0 {
			c.no = "" // a value said after the no can answer it
		}
	}
}

// answer follows a no until something answers it. "No, cancel my visit" is answered by the other flow, and "no, and when is
// the first opening?" isn't.
func (c *caller) answer(g *spec.Graph, s spec.State, r spec.Reading) {
	active, no, lookup := s.Task.Flow, hasIntent(r, deny), false
	held := s.Task.Waiting.For == ""
	if no && writesIn(g, active) && (busy(s) || held || hasIntent(r, offMap)) {
		c.no = active
	}
	if aside := s.Aside; no && busy(s) && aside != nil && writesIn(g, aside.Flow) {
		c.no = aside.Flow // said during a lookup, it can be about the flow it interrupted
	}
	request := slices.ContainsFunc(r.Intents, func(i spec.IntentReading) bool {
		lookup = lookup || i.ID != active && g.Intents[i.ID].Kind == spec.KindFlow && !writesIn(g, i.ID)
		return writesIn(g, i.ID) && (!no || i.ID != active)
	})
	value := (active == c.no || busy(s)) && !lookup && slices.ContainsFunc(r.Values, func(v spec.ValueReading) bool { return c.no != "" && collects(g, c.no, []spec.ValueReading{v}) })
	if request || value || hasIntent(r, affirm) && (active == c.no || s.Task.Waiting.For == spec.WaitingOffer) {
		c.no = ""
	}
	c.objected = c.objected || no || hasIntent(r, stopTask)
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
			if intent.ID == stopTask && busy(before) {
				c.waits = nil
			}
		case !slices.Contains([]string{inform, thanks, greet, repeat}, intent.ID):
			onlyValues = false
		}
	}
	if !busy(before) {
		if hasIntent(r, offMap) {
			return false
		}
		c.waits = slices.DeleteFunc(c.waits, func(f string) bool { return f == flow })
		if yes && after.Pending != nil && after.Task.Flow != flow && flow != "" && writesIn(g, flow) && writesIn(g, after.Task.Flow) {
			c.waits = append(c.waits, flow)
		}
		return false
	}
	if flow != "" && !now && writesIn(g, flow) && (writesIn(g, before.Task.Flow) || before.Task.Flow == "" || before.Aside != nil && before.Aside.Flow != flow) {
		c.waits = append(c.waits, flow)
		for _, intent := range r.Intents { // with no flow active, any of them can start and leave the others
			if before.Task.Flow == "" && intent.ID != flow && writesIn(g, intent.ID) {
				c.waits = append(c.waits, intent.ID)
			}
		}
	}
	return onlyValues && slices.ContainsFunc(c.waits, func(f string) bool { return collects(g, f, r.Values) })
}

// dropUnconfirmed takes back the requests that wait and wouldn't ask before they write: after a no, a stop or a failure, those
// need to be asked for again.
func (c *caller) dropUnconfirmed(g *spec.Graph) {
	c.waits = slices.DeleteFunc(c.waits, func(flow string) bool {
		if slices.ContainsFunc(g.Flows[flow].Steps, func(s spec.Step) bool { return s.Confirm != "" }) {
			return false
		}
		delete(c.asked, flow)
		return true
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
		if hasIntent(e.Reading, deny) || hasIntent(e.Reading, stopTask) {
			if before.Live != nil {
				for _, intent := range before.Live.Rest.Heard.Reading.Intents {
					active := intent.ID == before.Task.Flow || before.Aside != nil && intent.ID == before.Aside.Flow
					if !active && writesIn(g, intent.ID) {
						c.waits = append(c.waits, intent.ID)
					}
				}
			}
			c.dropUnconfirmed(g)
		}
		c.answer(g, before, e.Reading)
		stopped := slices.ContainsFunc(before.Kept, func(k spec.Kept) bool { return hasIntent(k.Heard.Reading, stopTask) })
		for _, intent := range e.Reading.Intents {
			if g.Intents[intent.ID].Kind == spec.KindFlow && (intent.ID != before.Task.Flow || !busy(before) || stopped) {
				c.asked[intent.ID] = true
			}
		}
		joins := c.queue(g, before, after, e.Reading)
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
			for slot := range c.maybe {
				delete(known, slot)
			}
			c.later = append(c.later, meanwhile{c.now, before.Task.Flow, e.Reading, known})
			c.mayObject = c.mayObject || hasIntent(e.Reading, deny) || hasIntent(e.Reading, stopTask) || len(e.Reading.Values) > 0 && !(joins && requestTakes(g, before, e.Reading.Values))
		}
		lookupWaits := slices.ContainsFunc(before.Kept, func(k spec.Kept) bool { // it can lose a value it has no slot for
			return slices.ContainsFunc(k.Heard.Reading.Intents, func(i spec.IntentReading) bool {
				return g.Intents[i.ID].Kind == spec.KindFlow && !writesIn(g, i.ID)
			})
		})
		if busy(before) && hasIntent(e.Reading, stopTask) {
			c.given = spec.Values{} // it discards what waits
		}
		if hasIntent(e.Reading, offMap) || busy(before) && lookupWaits || before.Pending != nil && hasIntent(e.Reading, stopTask) || before.Live != nil && (joins || len(e.Reading.Intents) > 0 && !onlyInforms(e.Reading)) {
			c.forget(g, before, e.Reading.Values) // it isn't certain when these run, and for which flow
		} else if !joins {
			c.hear(g, before, after, e.Reading)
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
				delete(c.asked, before.Task.Flow)
				c.dropUnconfirmed(g)
			}
			for _, step := range g.Flows[before.Task.Flow].Steps {
				if step.ID == p.Step && g.Tools[step.Call].Effect == spec.EffectWrite && step.On[e.Outcome].Then == spec.ThenFinish {
					c.overAt[before.Task.Flow] = c.now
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
	if before.Task.Flow != after.Task.Flow {
		for _, k := range after.Kept { // "book it", said before this flow started, waits for it now
			for _, intent := range k.Heard.Reading.Intents {
				if writesIn(g, intent.ID) && !c.isOver(intent.ID, k.Heard.Text) {
					c.waits = append(c.waits, intent.ID)
				}
			}
		}
	}
	c.waits = slices.DeleteFunc(c.waits, func(flow string) bool {
		return flow == after.Task.Flow || after.Aside != nil && flow == after.Aside.Flow
	})
	if before.Task.Flow != after.Task.Flow {
		c.given = spec.Values{}
	}
}

func onlyInforms(r spec.Reading) bool {
	return !slices.ContainsFunc(r.Intents, func(i spec.IntentReading) bool { return i.ID != inform })
}

func (c *caller) hear(g *spec.Graph, before, after spec.State, r spec.Reading) {
	flow, waiting := before.Task.Flow, before.Task.Waiting
	question, another, corrects, denies := false, false, false, false
	for _, intent := range r.Intents {
		switch kind := g.Intents[intent.ID].Kind; {
		case kind == spec.KindFlow && (intent.ID != flow || !busy(before)):
			c.asked[intent.ID] = true
			another = another || intent.ID != flow
		case kind == spec.KindAnswer:
			question = true
		case intent.ID == deny:
			corrects, denies = true, true
		case intent.ID == affirm:
			corrects = corrects || !busy(before) // during a call, a yes corrects nothing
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
