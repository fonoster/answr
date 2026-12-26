package compiler

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/fonoster/answr/spec"
)

// compose puts the four answers together as the draft of a graph. Everything in it was chosen by the designer: this only knows
// the format.
func (d *designer) compose() (jsontext.Value, error) {
	d.from = map[string]string{}
	c := &composer{designer: d, entities: d.words.Entities, slots: map[string]any{}, fields: map[string]map[string]map[string]any{},
		intents: map[string]any{}, flows: map[string]any{}, lines: map[string]spec.Line{}}
	c.found = c.usable()
	c.addSlots()
	for _, id := range append(keys(d.brief.Goals), keys(d.brief.Lookups)...) {
		c.addFlow(id)
	}
	for _, id := range keys(d.plan.Situations) {
		c.addIntent(id)
	}
	for _, name := range always {
		c.line("common."+name, d.replies.Always[name], "always."+name)
	}
	goodbye := []spec.Case{}
	for id, line := range spoken {
		all := d.replies.Controls[id]
		var cases []spec.Case
		for i, v := range all {
			source := fmt.Sprintf("controls.%s[%d]", id, i)
			if v.At == nil && v.Not == nil {
				if id != "goodbye" { // the usual one is in the agent file
					c.line(line, v.Say, source)
				}
				break
			}
			name := fmt.Sprintf("said.%s.%d", id, i)
			c.line(name, v.Say, source)
			cases = append(cases, spec.Case{Moment: v.Moment, Line: name})
		}
		if id == "goodbye" {
			goodbye = cases
		} else if cases != nil {
			c.cases(line, cases)
		}
	}
	if len(c.problems) > 0 {
		return nil, spec.Problems(c.problems)
	}
	return json.Marshal(map[string]any{"entities": c.entities, "slots": c.slots, "fields": c.fields, "intents": c.intents, "flows": c.flows,
		"lines": c.lines, "goodbye": goodbye}, json.Deterministic(true))
}

type composer struct {
	*designer
	found    map[string]string // a field of a tool to the fact that a lookup finds with it
	entities map[string]jsontext.Value
	slots    map[string]any
	fields   map[string]map[string]map[string]any
	intents  map[string]any
	flows    map[string]any
	lines    map[string]spec.Line
	problems list
}

// usable are the fields that a lookup offers for a fact that it doesn't ask for, such as the first free time. The value goes
// where the next task looks for it, so "I'll take that one" is enough.
func (c *composer) usable() map[string]string {
	found := map[string]string{}
	for _, id := range keys(c.brief.Lookups) {
		look := c.brief.Lookups[id]
		for _, name := range c.outcomes() {
			if tool, _, _ := strings.Cut(name, "."); tool != look.Tool {
				continue
			}
			for _, v := range c.replies.Outcomes[name] {
				for f, field := range v.Offer {
					if !slices.Contains(look.Facts, f) {
						found[strings.Trim(field, "{}")] = f
					}
				}
			}
		}
	}
	return found
}

func (c *composer) addSlots() {
	for _, id := range keys(c.brief.Facts) {
		f, w := c.brief.Facts[id], c.words.Slots[id]
		s := spec.Slot{Entity: w.Entity, Description: f.What, Cues: w.Cues, FilledBy: spec.FilledByCaller, Keep: spec.KeepTask, Sensitive: w.Sensitive, From: f.From}
		if f.About != aboutThing {
			s.Keep = spec.KeepCall
		}
		c.slots[id] = s
	}
	for _, name := range c.outcomes() {
		tool, outcome, _ := strings.Cut(name, ".")
		fields, _ := c.designer.fields(name)
		for field, schema := range fields {
			if to := c.found[field]; to != "" {
				if c.fields[tool] == nil {
					c.fields[tool] = map[string]map[string]any{}
				}
				if c.fields[tool][outcome] == nil {
					c.fields[tool][outcome] = map[string]any{}
				}
				c.fields[tool][outcome][field] = to
				continue
			}
			for _, id := range heard(field, schema) {
				if _, ok := c.slots[id]; !ok {
					w := c.words.Slots[id]
					c.slots[id] = spec.Slot{Entity: w.Entity, FilledBy: spec.FilledByTool, Sensitive: w.Sensitive}
				}
			}
		}
	}
}

func (c *composer) addFlow(id string) {
	steps, before := []any{}, []string{}
	g, isGoal := c.brief.Goals[id]
	list := g.Steps
	if !isGoal {
		look := c.brief.Lookups[id]
		list = append(slices.Clone(look.Facts), look.Tool)
	}
	for _, step := range list {
		if has(c.brief.Facts, step) {
			steps = append(steps, c.collect(id, step))
			before = append(before, step)
		} else {
			steps = append(steps, c.call(id, step, before, isGoal))
		}
	}
	flow := map[string]any{}
	if isGoal {
		if *g.ReadBack {
			steps = append(steps, c.confirm(id))
		}
		steps = append(steps, c.call(id, g.Ends, before, false))
		flow["back"] = spec.Back{Line: c.line(id+".back", c.replies.Back[id].Say, "back."+id), No: c.replies.Back[id].No}
	}
	flow["steps"] = steps
	c.flows[id] = flow
}

func (c *composer) collect(flow, f string) any {
	name := flow + "." + f
	step := map[string]any{"id": f, "collect": f, "ask": name}
	c.pick(flow, name, momentsOf(c.replies.Asks[f], func(v asking) spec.Moment { return v.Moment }), func(i int) (string, string) {
		return c.replies.Asks[f][i].Say, fmt.Sprintf("asks.%s[%d].say", f, i)
	})
	if c.pick(flow, name+".again", momentsOf(c.replies.Asks[f], func(v asking) spec.Moment { return v.Moment }), func(i int) (string, string) {
		return c.replies.Asks[f][i].Again, fmt.Sprintf("asks.%s[%d].again", f, i)
	}) {
		step["again"] = name + ".again"
	}
	for i, v := range c.replies.Asks[f] {
		if m, ok := c.within(flow, v.Moment); ok && m.At == nil && m.Not == nil {
			invalid := i
			if v.Invalid == "" {
				invalid = len(c.replies.Asks[f]) - 1 // the last one always has it
			}
			step["invalid"] = c.line(name+".invalid", c.replies.Asks[f][invalid].Invalid, fmt.Sprintf("asks.%s[%d].invalid", f, invalid))
			if v.Partial != "" {
				step["partial"] = c.line(name+".partial", v.Partial, fmt.Sprintf("asks.%s[%d].partial", f, i))
			}
			break
		}
	}
	return step
}

func (c *composer) confirm(id string) any {
	b, name := c.replies.ReadBacks[id], id+".confirm"
	no := spec.Branch{Then: spec.ThenFinish, Say: c.line(name+".no", b.No, "read_backs."+id+".no")}
	if strings.Contains(b.No, "?") {
		no.Then = spec.ThenAsk
	}
	return map[string]any{"id": "confirm", "confirm": c.line(name, b.Say, "read_backs."+id+".say"),
		"again": c.line(name+".again", b.Again, "read_backs."+id+".again"), "handlers": spec.Handlers{No: []spec.Branch{no}}}
}

// call runs a tool. The replies of an outcome that are for one task are chosen here, and those for a moment of the call later.
func (c *composer) call(flow, tool string, facts []string, goesOn bool) any {
	t, with, on := c.tool(tool), map[string]string{}, map[string]any{}
	properties, _ := t.Parameters["properties"].(map[string]any)
	for p := range properties {
		if f := c.given(facts, p); f != "" {
			with[p] = f
		}
	}
	step := map[string]any{"id": tool, "call": tool, "with": with, "on": on}
	for _, o := range t.Outcomes {
		id, name := tool+"."+o.Name, flow+"."+tool+"."+o.Name
		all := c.replies.Outcomes[id]
		moments := momentsOf(all, func(v told) spec.Moment { return v.Moment })
		usual := all[c.usual(flow, moments)]
		b := spec.Branch{Then: spec.ThenFinish}
		if goesOn {
			b.Then = spec.ThenNext
		}
		for i, v := range all {
			if _, ok := c.within(flow, moments[i]); ok && (!maps.Equal(v.Offer, usual.Offer) || !slices.Equal(v.Clears, usual.Clears) || v.Yes != usual.Yes) {
				c.problems.add(at("outcomes", id), "all its replies need the same `offer`, `clears` and `yes`: only the words can be for a moment")
				break
			}
		}
		set, clears := map[string]string{}, []string{}
		for f, field := range usual.Offer {
			if slices.Contains(facts, f) {
				set[f] = strings.Trim(field, "{}")
			}
		}
		for _, f := range usual.Clears {
			if slices.Contains(facts, f) {
				clears = append(clears, f)
			}
		}
		decides := true
		switch {
		case len(set) > 0:
			b.Then, b.Set = spec.ThenOffer, set
			step["handlers"] = spec.Handlers{No: []spec.Branch{{Then: spec.ThenAsk, Clear: keys(set)}}}
		case len(clears) > 0:
			b.Then, b.Clear = spec.ThenAsk, clears
		default:
			decides = false
		}
		if b.Then == spec.ThenFinish && usual.Yes != "" {
			b.Asks = &spec.Asks{Line: name + ".ask", Yes: usual.Yes}
			c.pick(flow, name+".ask", moments, func(i int) (string, string) { return all[i].Ask, fmt.Sprintf("outcomes.%s[%d].ask", id, i) })
			if c.pick(flow, name+".ask.again", moments, func(i int) (string, string) { return all[i].Again, fmt.Sprintf("outcomes.%s[%d].again", id, i) }) {
				b.Asks.Again = name + ".ask.again"
			}
		}
		if c.pick(flow, name, moments, func(i int) (string, string) {
			text := all[i].Say
			if decides {
				text = strings.TrimSpace(text + " " + all[i].Ask)
			}
			return text, fmt.Sprintf("outcomes.%s[%d].say", id, i)
		}) {
			b.Say = name
		}
		if decides && c.pick(flow, name+".again", moments, func(i int) (string, string) {
			return all[i].Again, fmt.Sprintf("outcomes.%s[%d].again", id, i)
		}) {
			b.Again = name + ".again"
		}
		on[o.Name] = b
	}
	return step
}

func (c *composer) addIntent(id string) {
	s := c.plan.Situations[id]
	intent := spec.Intent{Kind: spec.KindAnswer, Description: s.Means, Clears: s.Clears, Drops: s.Drops}
	if c.isTask(id) {
		intent.Kind = spec.KindFlow
	}
	for i, v := range c.replies.Situations[id] {
		if v.Say == "" {
			continue
		}
		name, source := fmt.Sprintf("said.%s.%d", id, i), fmt.Sprintf("situations.%s[%d]", id, i)
		r := spec.Reply{Moment: v.Moment, Line: c.line(name, v.Say, source+".say"), Next: v.Next, Offer: v.Offer,
			Live: !c.isTask(id) && (s.Live || v.Act == "puts_off" || v.Leaves != "")}
		if v.Again != "" {
			r.Again = c.line(name+".again", v.Again, source+".again")
		}
		if v.Instead != nil {
			r.Asks = &spec.Asks{Line: c.line(name+".ask", v.Instead.Ask, source+".instead.ask"), Yes: v.Instead.Yes, No: v.Instead.No}
		}
		intent.Replies = append(intent.Replies, r)
	}
	c.intents[id] = intent
}

func (c *composer) line(id, text, source string) string {
	c.lines[id] = spec.Line{Text: c.renamed(text)}
	c.from[id] = source
	return id
}

func (c *composer) cases(id string, cases []spec.Case) {
	l := c.lines[id]
	l.Cases = cases
	c.lines[id] = l
}

// renamed says a found value by the name of the fact that takes it.
func (c *composer) renamed(text string) string {
	for field, f := range c.found {
		text = strings.ReplaceAll(text, "{"+field+"}", "{"+f+"}")
	}
	return text
}

// pick writes the line of a list in one flow, with the others as its cases. It says if there is a line.
func (c *composer) pick(flow, id string, moments []spec.Moment, text func(i int) (text, source string)) bool {
	var cases []spec.Case
	for i, m := range moments {
		m, ok := c.within(flow, m)
		if !ok {
			continue
		}
		words, source := text(i)
		if m.At == nil && m.Not == nil {
			if words == "" {
				return false
			}
			c.line(id, words, source)
			c.cases(id, cases)
			return true
		}
		if words != "" {
			name := fmt.Sprintf("%s.%d", id, i)
			cases = append(cases, spec.Case{Moment: m, Line: c.line(name, words, source)})
		}
	}
	return false
}

// usual is the reply of a list that always fits in a flow.
func (c *composer) usual(flow string, moments []spec.Moment) int {
	return slices.IndexFunc(moments, func(m spec.Moment) bool {
		m, ok := c.within(flow, m)
		return ok && m.At == nil && m.Not == nil
	})
}

// within is a moment for who is in that flow. The flow itself is open then, and the others that can't be are left out. ok is
// false when it never fits there.
func (c *composer) within(flow string, m spec.Moment) (_ spec.Moment, ok bool) {
	closed := func(name string) bool { // a lookup can be asked in the middle of a goal, and nothing else in anything
		return name != flow && c.isTask(name) && (has(c.brief.Goals, flow) || has(c.brief.Lookups, name))
	}
	if slices.Contains(m.Not, flow) {
		return m, false
	}
	m.Not = slices.DeleteFunc(slices.Clone(m.Not), closed)
	if len(m.Not) == 0 {
		m.Not = nil
	}
	if slices.Contains(m.At, flow) {
		m.At = nil
		return m, true
	}
	if m.At != nil {
		m.At = slices.DeleteFunc(slices.Clone(m.At), closed)
		if len(m.At) == 0 {
			return m, false
		}
	}
	return m, true
}

// placed says for each problem of the graph in which reply it is.
func (d *designer) placed(err error) error {
	var problems spec.Problems
	if !errors.As(err, &problems) {
		return err
	}
	problems = slices.Clone(problems)
	for i, p := range problems {
		for _, id := range keys(d.from) {
			if strings.Contains(p.Message, `"`+id+`"`) || strings.HasSuffix(p.Path, "/lines/"+id) {
				problems[i].Message += ". It is " + d.from[id] + " of the replies"
			}
		}
	}
	return problems
}
