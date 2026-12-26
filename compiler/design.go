package compiler

import (
	"context"
	_ "embed"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/fonoster/answr/internal/limit"
	"github.com/fonoster/answr/spec"
)

//go:embed prompts/design.md
var designPrompt string

// designed is what the conversation designer writes: words, answers and repair. It has no way to change a task or a tool.
type designed struct {
	Who     string                    `json:"who"`   // the person that it writes as, and
	Calls   []string                  `json:"calls"` // sample calls: both only for the LLM itself, and for who reads its answer
	Lines   map[string]jsontext.Value `json:"lines"`
	Intents map[string]jsontext.Value `json:"intents"`
	// Questions ask what a vague request is about. Each is a flow with one step and no tool, so its question stays open.
	Questions map[string]question `json:"questions"`
	Handlers  struct {
		OffMap  jsontext.Value `json:"off_map,omitzero"`
		Silence jsontext.Value `json:"silence,omitzero"`
	} `json:"handlers"`
	Steps map[string]map[string]struct {
		OffMap jsontext.Value `json:"off_map,omitzero"`
	} `json:"steps"` // flow, step
}

// design asks for the words of a draft. It gives the graph, and the draft with the words in it.
func design(ctx context.Context, a *spec.Agent, l *LLM, draft jsontext.Value) (graph []byte, written jsontext.Value, err error) {
	agent, err := about(a)
	if err != nil {
		return nil, nil, err
	}
	shown := draft.Clone()
	if err := shown.Canonicalize(); err != nil {
		return nil, nil, err
	}
	question := fmt.Sprintf("%s\nThe draft:\n%s\n", agent, shown)
	err = l.answer(ctx, "design", designPrompt, question, func(answer jsontext.Value) (err error) {
		if written, err = worded(draft, answer); err != nil {
			return err
		}
		graph, err = assemble(a, written)
		return err
	})
	return graph, written, err
}

// worded is a draft with what the designer wrote.
func worded(draft, answer jsontext.Value) (jsontext.Value, error) {
	var d designed
	if err := json.Unmarshal(answer, &d, json.RejectUnknownMembers(true)); err != nil {
		return nil, spec.Problems{{Code: spec.CodeSchema, Message: err.Error()}}
	}
	var whole drafted
	if err := json.Unmarshal(draft, &whole); err != nil {
		return nil, err
	}
	var problems spec.Problems
	add := func(code, path, format string, args ...any) {
		problems = append(problems, spec.Problem{Code: code, Path: path, Message: fmt.Sprintf(format, args...)})
	}

	for _, id := range slices.Sorted(maps.Keys(d.Intents)) {
		var intent spec.Intent
		at := "/intents/" + limit.Short(id)
		if _, ok := whole.Intents[id]; ok {
			add(spec.CodeDuplicateID, at, "the draft has this intent. Only its line can change")
		} else if err := json.Unmarshal(d.Intents[id], &intent); err != nil {
			add(spec.CodeSchema, at, "%v", err)
		} else if intent.Kind != spec.KindAnswer {
			add(spec.CodeSchema, at, `the kind has to be "answer": the tasks are fixed`)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(d.Questions)) {
		_, old := whole.Intents[id]
		_, answer := d.Intents[id]
		if old || answer || defines(whole.Slots, id) || defines(whole.Entities, id) {
			add(spec.CodeDuplicateID, "/questions/"+limit.Short(id), "an intent, a slot or an entity has this id")
		}
	}
	flows := map[string]flow{}
	for id, data := range whole.Flows {
		var f flow
		if err := json.Unmarshal(data, &f); err != nil {
			return nil, err
		}
		flows[id] = f
	}
	for _, id := range slices.Sorted(maps.Keys(agreed(flows))) {
		if text, ok := d.Lines[id]; ok && !slices.Equal(valuesIn(text), valuesIn(whole.Lines[id])) {
			add(spec.CodeSchema, "/lines/"+limit.Short(id), "this line asks for a yes, so it says exactly the values of the draft: %s",
				strings.Join(valuesIn(whole.Lines[id]), " "))
		}
	}
	for _, id := range slices.Sorted(maps.Keys(d.Steps)) {
		for _, name := range slices.Sorted(maps.Keys(d.Steps[id])) {
			i := slices.IndexFunc(flows[id].Steps, func(s map[string]jsontext.Value) bool { return textOf(s["id"]) == name })
			if i < 0 {
				add(spec.CodeUnknownRef, "/steps/"+limit.Short(id)+"/"+limit.Short(name), "the draft has no such step")
				continue
			}
			if d.Steps[id][name].OffMap == nil {
				continue
			}
			step := flows[id].Steps[i]
			own := map[string]jsontext.Value{}
			if old := step["handlers"]; old != nil {
				if err := json.Unmarshal(old, &own); err != nil {
					return nil, err
				}
			}
			var err error
			if step["handlers"], err = json.Marshal(merged(own, map[string]jsontext.Value{"off_map": d.Steps[id][name].OffMap}),
				json.Deterministic(true)); err != nil {
				return nil, err
			}
		}
		if f, ok := flows[id]; ok {
			data, err := json.Marshal(f, json.Deterministic(true))
			if err != nil {
				return nil, err
			}
			whole.Flows[id] = data
		}
	}
	if len(problems) > 0 {
		return nil, problems
	}

	whole.Lines = merged(whole.Lines, d.Lines)
	whole.Intents, whole.Flows = merged(whole.Intents, d.Intents), merged(whole.Flows, nil)
	for id, q := range d.Questions {
		if err := q.addTo(&whole, id); err != nil {
			return nil, err
		}
	}
	handlers := map[string]jsontext.Value{}
	if d.Handlers.OffMap != nil {
		handlers["off_map"] = d.Handlers.OffMap
	}
	if d.Handlers.Silence != nil {
		handlers["silence"] = d.Handlers.Silence
	}
	whole.Handlers = merged(whole.Handlers, handlers)
	return json.Marshal(whole, json.Deterministic(true))
}

type question struct {
	Description string         `json:"description"`
	Ask         string         `json:"ask"`
	Again       string         `json:"again"`
	OffMap      jsontext.Value `json:"off_map,omitzero"`
}

// addTo adds the question to a draft. What the caller answers starts another flow, so the slot is never filled: the only value
// of its entity is a word that nobody says.
func (q question) addTo(d *drafted, id string) error {
	step := map[string]any{"id": "which", "collect": id, "ask": q.Ask, "again": q.Again, "invalid": q.Again}
	if q.OffMap != nil {
		step["handlers"] = map[string]any{"off_map": q.OffMap}
	}
	entity := map[string]any{"type": "choice", "values": map[string]any{"unsaid": map[string]any{"say": id + "_unsaid"}}}
	return errors.Join(
		put(d.Intents, id, map[string]any{"kind": spec.KindFlow, "description": q.Description}),
		put(d.Flows, id, map[string]any{"steps": []any{step}}),
		putIn(&d.Slots, id, map[string]any{"entity": id}),
		putIn(&d.Entities, id, entity))
}

func put(to map[string]jsontext.Value, id string, v any) (err error) {
	to[id], err = json.Marshal(v, json.Deterministic(true))
	return err
}

func putIn(object *jsontext.Value, id string, v any) error {
	all := map[string]jsontext.Value{}
	if *object != nil {
		if err := json.Unmarshal(*object, &all); err != nil {
			return err
		}
	}
	if err := put(all, id, v); err != nil {
		return err
	}
	data, err := json.Marshal(all, json.Deterministic(true))
	*object = data
	return err
}

// flow is one of the draft, with its steps as they were written.
type flow struct {
	Steps []map[string]jsontext.Value `json:"steps"`
}

// agreed are the lines that ask for a yes: a caller must hear all that they agree to.
func agreed(flows map[string]flow) map[string]bool {
	ids := map[string]bool{}
	for _, f := range flows {
		for _, step := range f.Steps {
			if confirm := textOf(step["confirm"]); confirm != "" {
				ids[confirm], ids[textOf(step["again"])] = true, true
			}
			var on map[string]spec.Branch
			if json.Unmarshal(step["on"], &on) != nil {
				continue // assemble has checked the draft
			}
			for _, b := range on {
				switch b.Then {
				case spec.ThenOffer:
					ids[b.Say], ids[b.Again] = true, true
				case spec.ThenChoose:
					ids[b.Option] = true
				}
			}
		}
	}
	delete(ids, "")
	return ids
}

func defines(object jsontext.Value, id string) bool {
	var all map[string]jsontext.Value
	_ = json.Unmarshal(object, &all) // assemble has checked the draft
	_, ok := all[id]
	return ok
}

func textOf(v jsontext.Value) string {
	var text string
	_ = json.Unmarshal(v, &text) // "" when it is something else or nothing
	return text
}

var value = regexp.MustCompile(`\{[^{}]*\}`)

// valuesIn are the {values} in the text of a line. Its other wordings are only said when they have the same ones.
func valuesIn(line jsontext.Value) []string {
	var l spec.Line
	_ = json.Unmarshal(line, &l) // assemble says what is wrong with it
	values := value.FindAllString(l.Text, -1)
	slices.Sort(values)
	return slices.Compact(values)
}
