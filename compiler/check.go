package compiler

import (
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/fonoster/answr/internal/limit"
	"github.com/fonoster/answr/nlu"
	"github.com/fonoster/answr/spec"
)

// check finds what spec can't: what only matters next to the agent file. Like spec, it never judges style or behavior.
func check(a *spec.Agent, g *spec.Graph) error {
	problems := checkFields(a, g)
	add := func(code, path, format string, args ...any) {
		problems = append(problems, spec.Problem{Code: code, Path: path, Message: fmt.Sprintf(format, args...)})
	}
	called := map[string]bool{}
	for _, id := range slices.Sorted(maps.Keys(g.Flows)) {
		for i, step := range g.Flows[id].Steps {
			if step.Call == "" {
				continue
			}
			called[step.Call] = true
			properties, _ := g.Tools[step.Call].Parameters["properties"].(map[string]any)
			for _, parameter := range slices.Sorted(maps.Keys(step.With)) {
				schema, _ := properties[parameter].(map[string]any)
				path := "/flows/" + id + "/steps/" + strconv.Itoa(i) + "/with/" + parameter
				allowed := enum(schema)
				if allowed == nil {
					continue
				}
				slot := step.With[parameter]
				values := g.Entities[g.Slots[slot].Entity].Values
				for _, value := range allowed {
					if _, ok := values[value]; !ok {
						add(spec.CodeUnknownRef, path, "%s takes %q, and the entity of the slot %q doesn't have it", step.Call, limit.Short(value), slot)
					}
				}
				for _, value := range slices.Sorted(maps.Keys(values)) {
					if !slices.Contains(allowed, value) {
						add(spec.CodeUnknownRef, path, "the slot %q can be %q, and %s doesn't take it", slot, limit.Short(value), step.Call)
					}
				}
			}
		}
	}
	for _, tool := range slices.Sorted(maps.Keys(g.Tools)) {
		if !called[tool] {
			add(spec.CodeUnknownRef, "/flows", "no flow calls the tool %q", tool)
		}
	}
	if len(problems) > 0 {
		return problems
	}
	_, err := nlu.NewReader(g, nil) // what the runtime can't hear yet
	return err
}

// checkFields says which values of a tool's answer its slot can't hold, so the agent couldn't say them.
func checkFields(a *spec.Agent, g *spec.Graph) spec.Problems {
	var problems spec.Problems
	for _, t := range a.Tools {
		for _, o := range t.Outcomes {
			outcome, _ := g.Tools[t.Name].Outcomes.Get(o.Name)
			for _, name := range slices.Sorted(maps.Keys(o.Value.Fields)) {
				slots := map[string]spec.Schema{outcome.Fields[name].Slot: o.Value.Fields[name]}
				if each := outcome.Fields[name].Each; each != nil {
					slots = map[string]spec.Schema{}
					for item, schema := range itemsOf(o.Value.Fields[name]) {
						if field, ok := each[item]; ok {
							slots[field.Slot], _ = schema.(map[string]any)
						}
					}
				}
				for _, slot := range slices.Sorted(maps.Keys(slots)) {
					values := g.Entities[g.Slots[slot].Entity].Values
					for _, value := range enum(slots[slot]) {
						if _, ok := values[value]; !ok {
							problems = append(problems, spec.Problem{Code: spec.CodeUnknownRef, Path: "/slots/" + slot,
								Message: fmt.Sprintf("%s can give it %q, and its entity doesn't have that value", t.Name, limit.Short(value))})
						}
					}
				}
			}
		}
	}
	return problems
}

// enum lists the texts that a schema allows, nil when it has no closed list.
func enum(schema map[string]any) []string {
	list, _ := schema["enum"].([]any)
	var out []string
	for _, v := range list {
		if text, ok := v.(string); ok {
			out = append(out, text)
		}
	}
	return out
}

func itemsOf(schema spec.Schema) map[string]any {
	items, _ := schema["items"].(map[string]any)
	properties, _ := items["properties"].(map[string]any)
	return properties
}
