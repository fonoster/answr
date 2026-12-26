package compiler

import (
	"encoding/json/v2"
	"regexp"
	"slices"
	"strings"

	"github.com/fonoster/answr/nlu"
	"github.com/fonoster/answr/spec"
)

// These checks find what doesn't fit together: names that lead nowhere, a tool without its facts, a question that nobody can
// answer. Like check, they never judge how the agent talks.

var gapKinds = []string{"answer", "change", "worked_out", "approve"}

func (d *designer) checkBrief() spec.Problems {
	var l list
	b := d.brief
	for _, id := range keys(b.Facts) {
		f := b.Facts[id]
		if !slices.Contains([]string{aboutCaller, aboutOther, aboutThing}, f.About) {
			l.add(at("facts", id, "about"), "it is caller, other or thing")
		}
		if other, ok := b.Facts[f.From]; f.From != "" && (!ok || other.From != "" || f.From == id) {
			l.add(at("facts", id, "from"), "it names another fact, which has no `from`")
		}
	}
	needs := func(path, tool string, facts []string) {
		for _, p := range required(d.tool(tool).Parameters) {
			if d.given(facts, p) == "" {
				l.add(path, "%s needs %q, and no fact before it gives that", tool, p)
			}
		}
	}
	effect := func(tool string) string {
		if t := d.tool(tool); t != nil {
			return t.Effect
		}
		return ""
	}
	used := map[string]bool{}
	for _, id := range keys(b.Goals) {
		g := b.Goals[id]
		var facts []string
		for _, step := range g.Steps {
			switch {
			case has(b.Facts, step):
				facts = append(facts, step)
			case effect(step) == spec.EffectRead:
				used[step] = true
				needs(at("goals", id, "steps"), step, facts)
			default:
				l.add(at("goals", id, "steps"), "%q is no fact, and no tool that only reads", step)
			}
		}
		if effect(g.Ends) != spec.EffectWrite {
			l.add(at("goals", id, "ends"), "%q is no tool that changes something", g.Ends)
			continue
		}
		used[g.Ends] = true
		needs(at("goals", id, "steps"), g.Ends, facts)
		if g.ReadBack == nil {
			l.add(at("goals", id, "read_back"), "it is missing")
		}
	}
	same := map[string]string{}
	for _, id := range keys(b.Lookups) {
		look := b.Lookups[id]
		if has(b.Goals, id) {
			l.add(at("lookups", id), "a goal has this id")
		}
		for _, f := range look.Facts {
			if !has(b.Facts, f) {
				l.add(at("lookups", id, "facts"), "%q isn't in `facts`", f)
			}
		}
		if effect(look.Tool) != spec.EffectRead {
			l.add(at("lookups", id, "tool"), "%q is no tool that only reads", look.Tool)
			continue
		}
		used[look.Tool] = true
		needs(at("lookups", id, "facts"), look.Tool, look.Facts)
		key := look.Tool + " " + strings.Join(slices.Sorted(slices.Values(look.Facts)), " ")
		if other := same[key]; other != "" {
			l.add(at("lookups", id), "%s has the same tool and the same facts, so they are one", other)
		}
		same[key] = id
	}
	for _, t := range d.agent.Tools {
		if !used[t.Name] {
			l.add("/goals", "nothing uses the tool %q", t.Name)
		}
	}
	for _, name := range d.outcomes() {
		fields, _ := d.fields(name)
		for _, field := range keys(fields) {
			to, ok := b.Returns[name][field]
			if effect, _, _ := strings.Cut(name, "."); d.tool(effect).Effect == spec.EffectRead && !ok {
				l.add(at("returns", name), "the field %q is missing", field)
			} else if to != "" && !has(b.Facts, to) {
				l.add(at("returns", name, field), "%q isn't in `facts`", to)
			}
		}
	}
	prompt := plain(d.agent.SystemPrompt)
	for _, id := range keys(b.Answers) {
		var a struct {
			Quotes []string `json:"quotes"`
		}
		if err := json.Unmarshal(b.Answers[id], &a); err != nil || len(a.Quotes) == 0 {
			l.add(at("answers", id, "quotes"), "without words of the prompt it is a gap")
		}
		for _, quote := range a.Quotes {
			if !strings.Contains(prompt, plain(quote)) {
				l.add(at("answers", id, "quotes"), "this isn't in the prompt word for word: %q", quote)
			}
		}
	}
	for _, id := range keys(b.Gaps) {
		var g struct {
			Kind string `json:"kind"`
		}
		if err := json.Unmarshal(b.Gaps[id], &g); err != nil || !slices.Contains(gapKinds, g.Kind) {
			l.add(at("gaps", id, "kind"), "it is one of: %s", strings.Join(gapKinds, ", "))
		}
	}
	return spec.Problems(l)
}

func required(parameters spec.Schema) (names []string) {
	all, _ := parameters["required"].([]any)
	for _, v := range all {
		if name, ok := v.(string); ok {
			names = append(names, name)
		}
	}
	return names
}

func plain(text string) string { return strings.ToLower(strings.Join(strings.Fields(text), " ")) }

func (d *designer) checkPlan() spec.Problems {
	var l list
	b, all := d.brief, d.plan.Situations
	if n := len(all); n > d.most() {
		l.add("/situations", "there are %d, and at most %d can be told apart: merge what is close, and give the rare ones to a live kind", n, d.most())
	}
	covered, live := map[string]bool{}, 0
	for _, id := range keys(all) {
		s := all[id]
		if !ids.MatchString(id) || has(controls, id) || id == spec.OffMap {
			l.add(at("situations", id), "it needs another id, in lower case with _")
		}
		if s.Live {
			live++
		}
		for _, source := range s.From {
			covered[source] = true
			if !has(b.Answers, source) && !has(b.Gaps, source) && !d.isTask(source) {
				l.add(at("situations", id, "from"), "the brief has no %q", source)
			}
		}
		for key, facts := range map[string][]string{"gives": s.Gives, "clears": s.Clears, "changes": s.Changes} {
			for _, f := range facts {
				if !has(b.Facts, f) {
					l.add(at("situations", id, key), "%q is no fact", f)
				}
			}
		}
		if s.Drops != nil {
			for _, other := range s.Drops.Until {
				if !has(all, other) {
					l.add(at("situations", id, "drops", "until"), "there is no situation %q", other)
				}
			}
		}
		if s.Live && d.isTask(id) {
			l.add(at("situations", id, "live"), "it is a task, so the program does it")
		}
		d.moment(&l, at("situations", id), spec.Moment{At: s.At})
	}
	if live < 1 || live > liveKinds {
		l.add("/situations", "there are %d live kinds, and it takes one to %d", live, liveKinds)
	}
	for _, id := range append(keys(b.Goals), keys(b.Lookups)...) {
		if !has(all, id) {
			l.add("/situations", "the goal or lookup %q is missing", id)
		}
	}
	for _, id := range append(keys(b.Answers), keys(b.Gaps)...) {
		if to, ok := d.plan.ToLive[id]; ok && !all[to].Live {
			l.add(at("to_live", id), "%q is no live kind", to)
		} else if !ok && !covered[id] {
			l.add("/to_live", "nothing takes %q", id)
		}
	}
	for _, id := range keys(d.plan.ToLive) {
		if !has(b.Answers, id) && !has(b.Gaps, id) {
			l.add(at("to_live", id), "the brief has no such answer or gap")
		}
	}
	for _, id := range keys(b.Facts) {
		if b.Facts[id].About == aboutOther && !slices.ContainsFunc(keys(all), func(s string) bool { return slices.Contains(all[s].Clears, id) }) {
			l.add("/situations", "%s can be about somebody else, and nothing clears it", id)
		}
	}
	return spec.Problems(l)
}

var ids = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// moment checks the names of an `at` and a `not`.
func (d *designer) moment(l *list, path string, m spec.Moment) {
	for key, names := range map[string][]string{"at": m.At, "not": m.Not} {
		for _, name := range names {
			_, outcome := d.fields(name)
			slot, known := strings.CutPrefix(name, spec.SlotKnown)
			if !outcome && !has(d.plan.Situations, name) && !d.isTask(name) && !(known && has(d.brief.Facts, slot)) {
				l.add(path+"/"+key, "there is no goal, lookup, situation, outcome or fact %q", name)
			}
		}
	}
}

func (d *designer) checkWords() spec.Problems {
	var l list
	want := map[string][]string{} // a slot to the values that the tools have for it
	for _, id := range keys(d.brief.Facts) {
		want[id] = nil
		for _, t := range d.agent.Tools {
			properties, _ := t.Parameters["properties"].(map[string]any)
			schema, _ := properties[d.parameter(id)].(map[string]any)
			want[id] = append(want[id], enum(schema)...)
		}
	}
	for _, name := range d.outcomes() {
		fields, _ := d.fields(name)
		for field, schema := range fields {
			if items := itemsOf(schema); items != nil {
				for id, item := range items {
					of, _ := item.(map[string]any)
					want[id] = append(want[id], enum(of)...)
				}
			} else {
				want[field] = append(want[field], enum(schema)...)
			}
		}
	}
	g := &spec.Graph{Agent: spec.GraphAgent{Language: d.agent.Language, Timezone: d.agent.Timezone}, Entities: map[string]spec.Entity{}, Slots: map[string]spec.Slot{}}
	for _, id := range keys(d.words.Entities) {
		var e spec.Entity
		if err := json.Unmarshal(d.words.Entities[id], &e, json.RejectUnknownMembers(true)); err != nil {
			l.add(at("entities", id), "%v", err)
		}
		for _, value := range keys(e.Values) {
			if e.Values[value].Say == "" {
				l.add(at("entities", id, "values", value), "it has no `say`")
			}
		}
		g.Entities[id] = e
	}
	have := map[string]map[string]bool{}
	for _, id := range keys(want) {
		s, ok := d.words.Slots[id]
		if !ok {
			l.add("/slots", "%q is missing", id)
			continue
		}
		if !has(g.Entities, s.Entity) {
			l.add(at("slots", id, "entity"), "there is no entity %q", s.Entity)
			continue
		}
		if have[s.Entity] == nil {
			have[s.Entity] = map[string]bool{}
		}
		for _, value := range want[id] {
			have[s.Entity][value] = true
		}
		if has(d.brief.Facts, id) {
			g.Slots[id] = spec.Slot{Entity: s.Entity, Cues: s.Cues, FilledBy: spec.FilledByCaller}
		}
	}
	for _, id := range keys(have) {
		if got, tools := keys(g.Entities[id].Values), keys(have[id]); !slices.Equal(got, tools) {
			l.add(at("entities", id, "values"), "the tools have %s, and not %s", strings.Join(tools, ", "), strings.Join(got, ", "))
		}
	}
	for _, id := range keys(d.words.Slots) {
		if !has(want, id) {
			l.add(at("slots", id), "it is no fact, and no field of a tool")
		}
	}
	if len(l) == 0 {
		if _, err := nlu.NewReader(g, nil); err != nil { // what the runtime can't hear yet
			l.add("/entities", "%v", err)
		}
	}
	return spec.Problems(l)
}

// heard are the slots of a field: itself, or those of the items of a list.
func heard(field string, schema spec.Schema) []string {
	if items := itemsOf(schema); items != nil {
		return keys(items)
	}
	return []string{field}
}

// The lines that the program says by itself, all of them needed.
var always = []string{"all_right", "anything_else", "give_up", "how_help", "not_understood", "one_moment", "part_missed", "still_there",
	"tool_error", "what_change"}

// The control intents with words of their own, and the line that each is.
var spoken = map[string]string{"goodbye": spec.LineGoodbye, "thanks": spec.LineWelcome, "stop_task": spec.LineStopped}

func (d *designer) checkReplies() spec.Problems {
	var l list
	r, asked := d.replies, map[string]bool{}
	complete := func(section string, want, got []string) {
		for _, id := range want {
			if !slices.Contains(got, id) {
				l.add(at(section), "%q is missing", id)
			}
		}
		for _, id := range got {
			if !slices.Contains(want, id) {
				l.add(at(section, id), "there is no such thing in the brief or the situations")
			}
		}
	}
	readBacks := []string{}
	for _, id := range append(keys(d.brief.Goals), keys(d.brief.Lookups)...) {
		for _, f := range d.facts(id) {
			asked[f] = true
		}
		if g, ok := d.brief.Goals[id]; ok && *g.ReadBack {
			readBacks = append(readBacks, id)
		}
	}
	complete("asks", keys(asked), keys(r.Asks))
	complete("read_backs", readBacks, keys(r.ReadBacks))
	complete("outcomes", d.outcomes(), keys(r.Outcomes))
	complete("situations", keys(d.plan.Situations), keys(r.Situations))
	complete("back", keys(d.brief.Goals), keys(r.Back))
	complete("always", always, keys(r.Always))
	complete("controls", []string{"stop_task", "thanks"}, slices.DeleteFunc(keys(r.Controls), func(id string) bool { return id == "goodbye" }))

	// last says that something is always said: the last of a list fits at any moment.
	moments := func(path string, all []spec.Moment, optional bool) {
		for i, m := range all {
			d.moment(&l, path, m)
			if usual := m.At == nil && m.Not == nil; usual != (i == len(all)-1) && !(optional && !usual) {
				l.add(path, "the last one, and only that, has neither `at` nor `not`")
			}
		}
		if len(all) == 0 && !optional {
			l.add(path, "it is empty")
		}
	}
	for _, id := range keys(r.Asks) {
		moments(at("asks", id), momentsOf(r.Asks[id], func(v asking) spec.Moment { return v.Moment }), false)
		for i, v := range r.Asks[id] {
			if v.Say == "" || v.Invalid == "" && i == len(r.Asks[id])-1 {
				l.add(at("asks", id), "each needs `say`, and the last one `invalid` too")
			}
		}
	}
	for _, id := range keys(r.ReadBacks) {
		if b := r.ReadBacks[id]; b.Say == "" || b.Again == "" || b.No == "" {
			l.add(at("read_backs", id), "it needs `say`, `again` and `no`")
		}
	}
	for _, id := range keys(r.Outcomes) {
		moments(at("outcomes", id), momentsOf(r.Outcomes[id], func(v told) spec.Moment { return v.Moment }), false)
		fields, _ := d.fields(id)
		for _, v := range r.Outcomes[id] {
			if (v.Offer != nil || v.Clears != nil) && (v.Ask == "" || v.Again == "") {
				l.add(at("outcomes", id), "something is to be decided, so it needs `ask` and `again`")
			}
			if v.Ask != "" && v.Offer == nil && v.Clears == nil && v.Yes == "" {
				l.add(at("outcomes", id), "`ask` without `offer`, `clears` or `yes`: the program asks what is open by itself")
			}
			if v.Yes != "" && (!has(d.brief.Goals, v.Yes) || v.Ask == "") {
				l.add(at("outcomes", id, "yes"), "it names the goal that `ask` offers")
			}
			for _, f := range keys(v.Offer) {
				if field := strings.Trim(v.Offer[f], "{}"); !has(d.brief.Facts, f) || !has(fields, field) {
					l.add(at("outcomes", id, "offer"), "it gives a fact the value of a field of this outcome, in braces")
				}
			}
			for _, f := range v.Clears {
				if !has(d.brief.Facts, f) {
					l.add(at("outcomes", id, "clears"), "%q is no fact", f)
				}
			}
		}
	}
	for _, id := range keys(r.Situations) {
		moments(at("situations", id), momentsOf(r.Situations[id], func(v said) spec.Moment { return v.Moment }), d.isTask(id))
		s := d.plan.Situations[id]
		for _, v := range r.Situations[id] {
			if v.Say == "" && !d.isTask(id) {
				l.add(at("situations", id), "`say` is missing")
			}
			if v.Act == "no" && v.Again == "" || s.Drops != nil && v.Again == "" {
				l.add(at("situations", id), "it needs `again`")
			}
			for _, f := range keys(v.Offer) {
				if !slices.ContainsFunc(r.Asks[f], func(a asking) bool { return slices.Contains(a.At, id) }) {
					l.add(at("asks", f), "%s offers a value for it, so one with that `at` asks about that value, as a yes or no question", id)
				}
			}
			if v.Instead != nil && !has(d.plan.Situations, v.Instead.Yes) {
				l.add(at("situations", id, "instead", "yes"), "there is no goal or situation %q", v.Instead.Yes)
			}
		}
	}
	for _, id := range keys(r.Controls) {
		moments(at("controls", id), momentsOf(r.Controls[id], func(v control) spec.Moment { return v.Moment }), id == "goodbye")
	}
	for _, id := range keys(r.Approve) {
		if !has(r.Situations, id) {
			l.add(at("approve", id), "there is no such situation")
		}
	}
	return spec.Problems(l)
}

func momentsOf[T any](all []T, of func(T) spec.Moment) (moments []spec.Moment) {
	for _, v := range all {
		moments = append(moments, of(v))
	}
	return moments
}
