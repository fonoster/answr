package spec

import (
	"cmp"
	"encoding/json/jsontext"
	"fmt"
	"iter"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/fonoster/answr/internal/limit"
)

// The lines the runtime uses by name. Every graph has them.
const (
	LineGreeting = "greeting"
	LineGoodbye  = "goodbye"
	LineHowHelp  = "common.how_help"
	LineStopped  = "common.stopped"
	LineWelcome  = "common.welcome"

	LineMissed = "common.part_missed" // optional
)

// maxProblems is how many a graph reports. A small graph can have millions: every slot of a line, wherever it is said.
const maxProblems = 100

var placeholder = regexp.MustCompile(`\{([^{}]*)\}`)

// finding is a problem and the name it is about, which sorts problems with the same path and code.
type finding struct {
	Problem
	name string
}

type set map[string]bool

func (s set) plus(names ...string) set {
	out := maps.Clone(s)
	for _, name := range names {
		out[name] = true
	}
	return out
}

type checker struct {
	graph    *Graph
	uses     map[string][]string // names in each line
	findings []finding
}

// check finds what the schema can't: names that lead nowhere, missing parts, and values used too early.
// It stops when there are more than maxProblems, and more says so.
func check(g *Graph) (problems Problems, more bool) {
	c := &checker{graph: g, uses: map[string][]string{}}
	more = c.stopsEarly()
	slices.SortStableFunc(c.findings, func(a, b finding) int {
		return cmp.Or(strings.Compare(a.Path, b.Path), strings.Compare(a.Code, b.Code), strings.Compare(a.name, b.name))
	})
	for _, f := range c.findings {
		problems = append(problems, f.Problem)
	}
	return problems, more
}

// tooMany is what add panics with to leave the walk, however deep it is.
type tooMany struct{}

func (c *checker) stopsEarly() (stopped bool) {
	defer func() {
		switch r := recover(); r {
		case nil:
		case tooMany{}:
			stopped = true
		default:
			panic(r)
		}
	}()
	c.walk()
	return false
}

func (c *checker) walk() {
	g := c.graph
	atStart := set{}
	for id, slot := range sorted(g.Slots) {
		if _, ok := g.Entities[slot.Entity]; !ok {
			c.unknown(pointer("slots", id, "entity"), "entity", slot.Entity)
		}
		if slot.FilledBy == FilledByContext {
			atStart[id] = true
			if slot.Keep != "" {
				c.add(CodeSchema, pointer("slots", id, "keep"), id, "%q is filled by context, so it is always kept for the whole call", id)
			}
		}
		if other, ok := g.Slots[slot.From]; slot.From != "" && !ok {
			c.unknown(pointer("slots", id, "from"), "slot", slot.From)
		} else if ok && (slot.From == id || other.Entity != slot.Entity || other.From != "") {
			c.add(CodeSchema, pointer("slots", id, "from"), id, "%q can only take the value of another slot of its entity, which has no from", id)
		}
	}
	for id, line := range sorted(g.Lines) {
		c.uses[id] = namesIn(line)
		for _, name := range c.uses[id] {
			c.slot(pointer("lines", id), name)
		}
		for i, other := range line.Cases {
			at := pointer("lines", id, "cases", strconv.Itoa(i))
			c.moment(at, other.Moment)
			if to, ok := g.Lines[other.Line]; !ok {
				c.unknown(at+"/line", "line", other.Line)
			} else if to.Cases != nil {
				c.add(CodeSchema, at+"/line", other.Line, "%q has cases of its own", other.Line)
			}
		}
	}
	for _, id := range []string{LineGreeting, LineGoodbye, LineHowHelp, LineStopped, LineWelcome} {
		if _, ok := g.Lines[id]; !ok {
			c.add(CodeMissingLine, "/lines", id, "the runtime needs the line %q", id)
			continue
		}
		c.line(pointer("lines", id), id, atStart)
	}
	for id, intent := range sorted(g.Intents) {
		c.line(pointer("intents", id, "line"), intent.Line, atStart)
		c.intent(id, intent, atStart)
		if _, ok := g.Flows[id]; !ok && intent.Kind == KindFlow {
			c.unknown(pointer("intents", id), "flow", id)
		}
	}
	for id, tool := range sorted(g.Tools) {
		for _, outcome := range tool.Outcomes {
			c.fields(pointer("tools", id, "outcomes", outcome.Name, "fields"), outcome.Value.Fields)
		}
		if tool.HTTP != nil && hasLogin(tool.HTTP.URL) {
			c.add(CodeBadSecret, pointer("tools", id, "http", "url"), "", loginAdvice)
		}
	}
	inAnyFlow := set{}
	for _, flow := range g.Flows {
		maps.Copy(inAnyFlow, collectedBy(flow))
	}
	c.handlers("/handlers", g.Handlers, atStart, inAnyFlow)
	c.line("/completed/say", g.Completed.Say, atStart)
	for reply, branch := range sorted(g.Completed.On) {
		c.listless(pointer("completed", "on", reply), branch, atStart, inAnyFlow)
	}
	for reply, branch := range sorted(g.Completed.Unasked) {
		c.listless(pointer("completed", "unasked", reply), branch, atStart, inAnyFlow)
	}
	for id, flow := range sorted(g.Flows) {
		if g.Intents[id].Kind != KindFlow {
			c.add(CodeMissingIntent, pointer("flows", id), id, "no intent of kind flow starts %q", id)
		}
		if flow.Back != nil {
			c.line(pointer("flows", id, "back", "line"), flow.Back.Line, atStart)
			if flow.Back.No != "" {
				c.heard(pointer("flows", id, "back", "no"), flow.Back.No)
			}
		}
		known, collected, ids := atStart, collectedBy(flow), set{}
		for i, step := range flow.Steps {
			at := pointer("flows", id, "steps", strconv.Itoa(i))
			if ids[step.ID] {
				c.add(CodeDuplicateID, at+"/id", step.ID, "another step of this flow has the id %q", step.ID)
			}
			ids[step.ID] = true
			known = c.step(at, step, known, collected)
		}
	}
}

func collectedBy(f Flow) set {
	slots := set{}
	for _, step := range f.Steps {
		if step.Collect != "" {
			slots[step.Collect] = true
		}
	}
	return slots
}

// step checks a step and returns what is known after it. A clear can only name the slots its flow collects.
func (c *checker) step(at string, s Step, known, collected set) set {
	c.handlers(at+"/handlers", s.Handlers, known, collected)
	switch {
	case s.Collect != "":
		c.slot(at+"/collect", s.Collect)
		c.line(at+"/ask", s.Ask, known)
		c.line(at+"/again", s.Again, known)
		unheard := maps.Clone(known)
		delete(unheard, s.Collect)
		c.line(at+"/invalid", s.Invalid, unheard)
		c.line(at+"/partial", s.Partial, unheard)
		return known.plus(s.Collect)
	case s.Confirm != "":
		c.line(at+"/confirm", s.Confirm, known)
		for i, other := range c.graph.Lines[s.Confirm].Cases { // a yes is to the values that were said
			said := c.slotsOf(other.Line)
			if slices.ContainsFunc(c.slotsOf(s.Confirm), func(slot string) bool { return !slices.Contains(said, slot) }) {
				c.add(CodeSchema, pointer("lines", s.Confirm, "cases", strconv.Itoa(i), "line"), other.Line, "%q confirms, so %q has to say its slots too", s.Confirm, other.Line)
			}
		}
		c.line(at+"/again", s.Again, known)
		return known
	}
	return c.call(at, s, known, collected)
}

func (c *checker) call(at string, s Step, known, collected set) set {
	tool, toolExists := c.graph.Tools[s.Call]
	if toolExists {
		c.arguments(at, s, tool, known)
		for _, outcome := range tool.Outcomes {
			if _, ok := s.On[outcome.Name]; !ok {
				c.add(CodeMissingBranch, at+"/on", outcome.Name, "the outcome %q of %s has no branch", outcome.Name, s.Call)
			}
		}
	} else {
		c.unknown(at+"/call", "tool", s.Call)
	}

	var onward []set // what each branch that goes on gives a value
	for name, branch := range sorted(s.On) {
		place := at + "/on" + pointer(name)
		outcome, ok := tool.Outcomes.Get(name)
		filled := set{}
		for _, field := range outcome.Fields {
			if field.Slot != "" {
				filled[field.Slot] = true
			}
		}
		switch branch.Then {
		case ThenNext:
			onward = append(onward, filled)
		case ThenOffer, ThenChoose:
			if !sendsAgain(s, tool, branch) {
				onward = append(onward, filled.plus(sortedKeys(branch.Set)...))
			}
		}
		if !ok {
			if toolExists {
				c.unknown(place, "outcome", name)
			}
			c.branch(place, branch, known, collected)
			continue
		}
		if branch.From != "" && outcome.Fields[branch.From].Each == nil {
			c.unknown(place+"/from", "list field", branch.From)
		}
		var given []string
		for _, field := range outcome.Fields[branch.From].Each {
			given = append(given, field.Slot)
		}
		c.branch(place, branch, known.plus(sortedKeys(filled)...), collected, given...)
	}
	if len(onward) == 0 {
		return known
	}
	// Any of those branches can be the one taken, so only what all of them give is known.
	always := onward[0]
	for _, given := range onward[1:] {
		maps.DeleteFunc(always, func(slot string, _ bool) bool { return !given[slot] })
	}
	return known.plus(sortedKeys(always)...)
}

// sendsAgain tells whether a yes to an offer or a choose sends the call again with other values. A write that offers other
// values was refused, so nothing is done yet.
func sendsAgain(s Step, tool Tool, b Branch) bool {
	if tool.Effect != EffectWrite {
		return false
	}
	for _, slot := range s.With {
		if _, ok := b.Set[slot]; ok {
			return true
		}
	}
	return false
}

func (c *checker) arguments(at string, s Step, tool Tool, known set) {
	properties, _ := tool.Parameters["properties"].(map[string]any)
	for parameter, slot := range sorted(s.With) {
		place := at + "/with" + pointer(parameter)
		if _, ok := properties[parameter]; !ok {
			c.unknown(place, "parameter", parameter)
		}
		c.slot(place, slot)
		c.known(place, slot, known)
	}
	required, _ := tool.Parameters["required"].([]any)
	for _, r := range required {
		parameter, _ := r.(string)
		if _, ok := s.With[parameter]; !ok {
			c.add(CodeMissingArgument, at+"/with", parameter, "%s needs the parameter %q", s.Call, parameter)
		}
	}
}

// branch checks what a branch names. Its option line, and the set of a choose, can also use the slots of one option. Its
// again is said after its clear, so it can't use those slots.
func (c *checker) branch(at string, b Branch, known, collected set, option ...string) {
	c.line(at+"/say", b.Say, known)
	uncleared := maps.Clone(known)
	for _, slot := range b.Clear {
		delete(uncleared, slot)
	}
	c.line(at+"/again", b.Again, uncleared)
	c.line(at+"/more", b.More, known)
	c.asks(at+"/asks", b.Asks, known)
	if b.Asks != nil && b.Then != ThenFinish {
		c.add(CodeSchema, at+"/asks", b.Then, "only a branch that finishes can ask a question of its own")
	}
	withOption := known.plus(option...)
	c.line(at+"/option", b.Option, withOption)
	sources := known
	if b.Then == ThenChoose {
		sources = withOption
	}
	for i, slot := range b.Clear {
		place := at + "/clear/" + strconv.Itoa(i)
		c.slot(place, slot)
		if _, ok := c.graph.Slots[slot]; ok && !collected[slot] {
			c.add(CodeNotCollected, place, slot, "no step collects the slot %q, so nothing would fill it again", slot)
		}
	}
	for to, from := range sorted(b.Set) {
		place := at + "/set" + pointer(to)
		c.slot(place, to)
		if from != to {
			c.slot(place, from)
		}
		c.known(place, from, sources)
	}
}

// intent checks what is only for the moment of an intent.
func (c *checker) intent(id string, intent Intent, atStart set) {
	if intent.Kind == KindControl && intent.Replies != nil && id != "goodbye" && id != "thanks" {
		c.add(CodeSchema, pointer("intents", id, "replies"), id, "nothing says the replies of %q", id)
	}
	for i, reply := range intent.Replies {
		at := pointer("intents", id, "replies", strconv.Itoa(i))
		c.moment(at, reply.Moment)
		if reply.Live && intent.Kind != KindAnswer {
			c.add(CodeSchema, at+"/live", id, "only an answer can be live, and %q is of kind %s", id, intent.Kind)
		}
		always := reply.At == nil && reply.Not == nil
		if i == len(intent.Replies)-1 && !always && intent.Kind != KindFlow {
			c.add(CodeMissingBranch, at, id, "the last reply of %q has to fit always, without at and not", id)
		}
		known := atStart
		if !always {
			known = atStart.plus(sortedKeys(c.graph.Slots)...) // it is only said when its slots are known
		}
		c.line(at+"/line", reply.Line, known)
		c.line(at+"/again", reply.Again, known)
		for slot, value := range sorted(reply.Offer) {
			place := at + "/offer" + pointer(slot)
			c.slot(place, slot)
			values := c.graph.Entities[c.graph.Slots[slot].Entity].Values
			if text, ok := value.(string); values != nil && ok {
				if _, ok := values[text]; !ok {
					c.unknown(place, "value", text)
				}
			}
		}
		c.asks(at+"/asks", reply.Asks, known)
	}
	for i, slot := range intent.Clears {
		c.slot(pointer("intents", id, "clears", strconv.Itoa(i)), slot)
	}
	if intent.Drops != nil {
		for i, other := range intent.Drops.Until {
			c.heard(pointer("intents", id, "drops", "until", strconv.Itoa(i)), other)
		}
	}
}

func (c *checker) asks(at string, asks *Asks, known set) {
	if asks == nil {
		return
	}
	c.line(at+"/line", asks.Line, known)
	c.line(at+"/again", asks.Again, known)
	c.heard(at+"/yes", asks.Yes)
	if asks.No != "" {
		c.heard(at+"/no", asks.No)
	}
}

// moment checks the names of an at and a not.
func (c *checker) moment(at string, m Moment) {
	for key, names := range sorted(map[string][]string{"at": m.At, "not": m.Not}) {
		for i, name := range names {
			place := at + pointer(key, strconv.Itoa(i))
			if slot, ok := strings.CutPrefix(name, SlotKnown); ok {
				c.slot(place, slot)
			} else if tool, outcome, ok := strings.Cut(name, "."); ok {
				if _, ok := c.graph.Tools[tool].Outcomes.Get(outcome); !ok {
					c.unknown(place, "outcome", name)
				}
			} else {
				c.heard(place, name)
			}
		}
	}
}

// heard checks the name of an intent. Every graph has the controls, also without naming them.
func (c *checker) heard(at, id string) {
	if _, ok := c.graph.Intents[id]; !ok && !slices.Contains(controls, id) {
		c.unknown(at, "intent", id)
	}
}

var controls = []string{"affirm", "deny", "goodbye", "greet", "repeat", "stop_task", "thanks"}

// slotsOf are the slots in the reference wording of a line.
func (c *checker) slotsOf(line string) []string { return namesIn(Line{Text: c.graph.Lines[line].Text}) }

func (c *checker) handlers(at string, h Handlers, known, collected set) {
	for name, branches := range sorted(map[string][]Branch{
		"tool_error": h.ToolError, "no": h.No, "off_map": h.OffMap, "silence": h.Silence,
	}) {
		for i, branch := range branches {
			c.listless(at+pointer(name, strconv.Itoa(i)), branch, known, collected)
		}
	}
}

// listless checks a branch that follows no outcome, so it has no list to choose from.
func (c *checker) listless(at string, b Branch, known, collected set) {
	if b.Next != "" && b.Then != ThenLive {
		c.add(CodeSchema, at+"/next", b.Next, "only a live branch has a next")
	}
	if b.From != "" {
		c.unknown(at+"/from", "list field", b.From)
	}
	c.branch(at, b, known, collected)
}

func (c *checker) fields(at string, fields map[string]Field) {
	for name, field := range sorted(fields) {
		if field.Each == nil {
			c.slot(at+pointer(name), field.Slot)
		}
		for item, field := range sorted(field.Each) {
			c.slot(at+pointer(name, "each", item), field.Slot)
		}
	}
}

func (c *checker) slot(at, id string) {
	if _, ok := c.graph.Slots[id]; !ok {
		c.unknown(at, "slot", id)
	}
}

// known checks that a slot has a value by then. A slot that doesn't exist is already a problem.
func (c *checker) known(at, id string, known set) {
	if _, ok := c.graph.Slots[id]; ok && !known[id] {
		c.add(CodeValueNotKnown, at, id, "the slot %q isn't known here", id)
	}
}

// line checks a line named at a place, "" when the place names none.
func (c *checker) line(at, id string, known set) {
	if id == "" {
		return
	}
	if _, ok := c.graph.Lines[id]; !ok {
		c.unknown(at, "line", id)
		return
	}
	for _, name := range c.uses[id] {
		// A name that is no slot is already a problem of the line itself.
		if _, ok := c.graph.Slots[name]; ok && !known[name] {
			c.add(CodeValueNotKnown, at, name, "the line %q uses {%s}, which isn't known here", id, name)
		}
	}
}

func (c *checker) unknown(at, what, name string) {
	c.add(CodeUnknownRef, at, name, "there is no %s %q", what, name)
}

func (c *checker) add(code, path, name, format string, args ...any) {
	if len(c.findings) == maxProblems {
		panic(tooMany{})
	}
	for i, arg := range args {
		if text, ok := arg.(string); ok {
			args[i] = limit.Short(text)
		}
	}
	c.findings = append(c.findings, finding{Problem{code, path, fmt.Sprintf(format, args...)}, name})
}

// namesIn lists the {names} in every wording of a line, once each.
func namesIn(l Line) []string {
	names := set{}
	add := func(text string) {
		for _, match := range placeholder.FindAllStringSubmatch(text, -1) {
			names[match[1]] = true
		}
	}
	add(l.Text)
	for _, way := range l.Ways {
		add(way.Text)
	}
	for _, way := range l.Closing {
		add(way.Text)
	}
	return sortedKeys(names)
}

// sorted walks a map in the order of its keys, so checking always stops at the same problem.
func sorted[M ~map[string]V, V any](m M) iter.Seq2[string, V] {
	return func(yield func(string, V) bool) {
		for _, key := range sortedKeys(m) {
			if !yield(key, m[key]) {
				return
			}
		}
	}
}

func sortedKeys[M ~map[string]V, V any](m M) []string {
	return slices.Sorted(maps.Keys(m))
}

// pointer is where a problem is, with each name cut as in its message.
func pointer(tokens ...string) string {
	var p jsontext.Pointer
	for _, token := range tokens {
		p = p.AppendToken(limit.Short(token))
	}
	return string(p)
}
