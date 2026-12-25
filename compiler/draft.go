package compiler

import (
	"context"
	_ "embed"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"maps"
	"slices"

	"github.com/fonoster/answr/internal/limit"
	"github.com/fonoster/answr/spec"
)

//go:embed prompts/draft.md
var draftPrompt string

// drafted is what the LLM writes of a graph, with the names of graph.json. Code adds what it can't choose.
type drafted struct {
	Entities  jsontext.Value                              `json:"entities,omitzero"`
	Slots     jsontext.Value                              `json:"slots,omitzero"`
	Fields    map[string]map[string]map[string]spec.Field `json:"fields,omitzero"` // tool, outcome, field
	Intents   map[string]jsontext.Value                   `json:"intents,omitzero"`
	Flows     map[string]jsontext.Value                   `json:"flows,omitzero"`
	Lines     map[string]jsontext.Value                   `json:"lines,omitzero"`
	Handlers  map[string]jsontext.Value                   `json:"handlers,omitzero"`
	Completed jsontext.Value                              `json:"completed,omitzero"`
}

type graphFile struct {
	Answr     string                    `json:"answr"`
	Agent     spec.GraphAgent           `json:"agent"`
	Entities  jsontext.Value            `json:"entities"`
	Slots     jsontext.Value            `json:"slots"`
	Tools     spec.Ordered[spec.Tool]   `json:"tools"`
	Intents   map[string]jsontext.Value `json:"intents"`
	Flows     map[string]jsontext.Value `json:"flows"`
	Handlers  map[string]jsontext.Value `json:"handlers"`
	Completed jsontext.Value            `json:"completed"`
	Lines     map[string]jsontext.Value `json:"lines"`
	Policy    spec.Policy               `json:"policy"`
}

// The intents that steer any call. The runtime knows them by name.
var controls = map[string]jsontext.Value{
	"affirm":    jsontext.Value(`{"kind":"control","description":"the caller says yes or agrees with what was just asked","confidence":0.8}`),
	"deny":      jsontext.Value(`{"kind":"control","description":"the caller says no or disagrees with what was just asked","confidence":0.8}`),
	"goodbye":   jsontext.Value(`{"kind":"control","description":"the caller is finished and wants to end the call","confidence":0.8}`),
	"thanks":    jsontext.Value(`{"kind":"control","description":"the caller only says thank you"}`),
	"repeat":    jsontext.Value(`{"kind":"control","description":"the caller did not hear and wants the last line again","confidence":0.8}`),
	"stop_task": jsontext.Value(`{"kind":"control","description":"the caller changes their mind and wants to drop what they were doing","confidence":0.8}`),
	"greet":     jsontext.Value(`{"kind":"control","description":"the caller only says hello, with no request yet"}`),
	"inform":    jsontext.Value(`{"kind":"control","description":"the caller only gives a detail that was asked for, such as a day, a time, a name or a choice"}`),
}

// The standard behavior where the prompt asks for nothing else, as in answr.md. draft.md shows both to the LLM.
var (
	standardHandlers = map[string]jsontext.Value{
		"tool_error": jsontext.Value(`[{"then":"retry","say":"common.one_moment"},{"then":"finish","say":"common.tool_error"}]`),
		"no":         jsontext.Value(`[{"then":"ask","say":"common.what_change"}]`),
		"off_map": jsontext.Value(`[{"then":"live","say":"common.not_understood"},{"then":"live","say":"common.not_understood"},
			{"then":"end","say":"common.give_up"}]`),
		"silence": jsontext.Value(`[{"then":"stay","say":"common.still_there"},{"then":"end","say":"goodbye"}]`),
	}
	standardCompleted = jsontext.Value(`{"say":"common.anything_else","after":{"answer":0,"task":50,"silence":100},"times":1,
		"on":{"deny":{"then":"end","say":"goodbye"},"thanks":{"then":"end","say":"goodbye"},"affirm":{"then":"stay","say":"common.how_help"}},
		"unasked":{"deny":{"then":"live","say":"common.all_right"},"thanks":{"then":"stay","say":"common.welcome"},
		"affirm":{"then":"live","say":"common.all_right"}}}`)
	// For a draft from before common.all_right.
	olderCompleted = jsontext.Value(`{"say":"common.anything_else","on":{"deny":{"then":"end","say":"goodbye"},
		"thanks":{"then":"end","say":"goodbye"},"affirm":{"then":"stay","say":"common.how_help"}}}`)
)

func draft(ctx context.Context, a *spec.Agent, l *LLM) (graph []byte, written jsontext.Value, err error) {
	question, err := about(a)
	if err != nil {
		return nil, nil, err
	}
	err = l.answer(ctx, "draft", draftPrompt, question, func(answer jsontext.Value) (err error) {
		written = answer
		graph, err = assemble(a, answer)
		return err
	})
	return graph, written, err
}

// assemble makes a graph.json out of what the LLM wrote, and checks it.
func assemble(a *spec.Agent, answer jsontext.Value) ([]byte, error) {
	var d drafted
	if err := json.Unmarshal(answer, &d, json.RejectUnknownMembers(true)); err != nil {
		return nil, spec.Problems{{Code: spec.CodeSchema, Message: err.Error()}}
	}
	tools, problems := toolsOf(a, d.Fields)
	taken := func(at string, names map[string]jsontext.Value, ours ...string) {
		for _, name := range ours {
			if _, ok := names[name]; ok {
				problems = append(problems, spec.Problem{Code: spec.CodeDuplicateID, Path: at + "/" + name,
					Message: "the program has its own " + name + ". Leave this one out"})
			}
		}
	}
	taken("/intents", d.Intents, append(slices.Sorted(maps.Keys(controls)), spec.OffMap)...)
	taken("/lines", d.Lines, spec.LineGreeting, spec.LineGoodbye)
	if len(problems) > 0 {
		return nil, problems
	}

	lines := map[string]jsontext.Value{}
	for name, text := range map[string]string{spec.LineGreeting: a.FirstMessage, spec.LineGoodbye: a.GoodbyeMessage} {
		line, err := json.Marshal(spec.Line{Text: text})
		if err != nil {
			return nil, err
		}
		lines[name] = line
	}
	g := graphFile{
		Answr: a.Answr, Agent: spec.GraphAgent{Name: a.Name, Language: a.Language, Timezone: a.Timezone},
		Entities: d.Entities, Slots: d.Slots, Tools: tools, Flows: d.Flows, Policy: a.Policy,
		Intents: merged(d.Intents, controls), Lines: merged(d.Lines, lines),
		Handlers: merged(standardHandlers, d.Handlers), Completed: d.Completed,
	}
	if g.Completed == nil {
		g.Completed = standardCompleted
		if _, ok := d.Lines["common.all_right"]; !ok {
			g.Completed = olderCompleted
		}
	}
	data, err := write(g)
	if err != nil {
		return nil, err
	}
	graph, err := spec.ParseGraph(data)
	if err != nil {
		return nil, err
	}
	if err := check(a, graph); err != nil {
		return nil, err
	}
	return data, nil
}

func merged(base, over map[string]jsontext.Value) map[string]jsontext.Value {
	out := maps.Clone(base)
	if out == nil {
		out = map[string]jsontext.Value{}
	}
	maps.Copy(out, over)
	return out
}

// toolsOf are the tools of the graph. Each field goes to the slot with its name, unless the LLM names another.
func toolsOf(a *spec.Agent, fields map[string]map[string]map[string]spec.Field) (spec.Ordered[spec.Tool], spec.Problems) {
	out, declared := spec.Ordered[spec.Tool]{}, map[[3]string]bool{}
	for _, t := range a.Tools {
		tool := spec.Tool{Description: t.Description, Effect: t.Effect, Parameters: t.Parameters, HTTP: t.HTTP, Outcomes: spec.Ordered[spec.Outcome]{}}
		for _, o := range t.Outcomes {
			outcome := spec.Outcome{Description: o.Value.Description, When: o.Value.When}
			for name, schema := range o.Value.Fields {
				if outcome.Fields == nil {
					outcome.Fields = map[string]spec.Field{}
				}
				declared[[3]string{t.Name, o.Name, name}] = true
				field, ok := fields[t.Name][o.Name][name]
				if !ok {
					field = sameName(name, schema)
				}
				outcome.Fields[name] = withEnums(field, schema)
			}
			tool.Outcomes = append(tool.Outcomes, spec.Entry[spec.Outcome]{Name: o.Name, Value: outcome})
		}
		out = append(out, spec.Entry[spec.Tool]{Name: t.Name, Value: tool})
	}

	var problems spec.Problems
	for _, tool := range slices.Sorted(maps.Keys(fields)) {
		for _, outcome := range slices.Sorted(maps.Keys(fields[tool])) {
			for _, field := range slices.Sorted(maps.Keys(fields[tool][outcome])) {
				if !declared[[3]string{tool, outcome, field}] {
					problems = append(problems, spec.Problem{Code: spec.CodeUnknownRef,
						Path:    fmt.Sprintf("/fields/%s/%s/%s", limit.Short(tool), limit.Short(outcome), limit.Short(field)),
						Message: "no tool gives this field"})
				}
			}
		}
	}
	return out, problems
}

func sameName(name string, schema spec.Schema) spec.Field {
	properties := itemsOf(schema)
	if properties == nil {
		return spec.Field{Slot: name}
	}
	f := spec.Field{Each: map[string]spec.Field{}}
	for item := range properties {
		f.Each[item] = spec.Field{Slot: item}
	}
	return f
}

// withEnums adds the values that the agent file allows, whatever the LLM wrote.
func withEnums(f spec.Field, schema spec.Schema) spec.Field {
	f.Enum = nil
	if f.Each == nil {
		f.Enum = allowed(schema)
		return f
	}
	each, properties := map[string]spec.Field{}, itemsOf(schema)
	for item, field := range f.Each {
		of, _ := properties[item].(map[string]any)
		each[item] = withEnums(field, of)
	}
	f.Each = each
	return f
}

// allowed is the enum of a schema. A null or an object in it is left out: no answer can have one.
func allowed(schema spec.Schema) []any {
	list, _ := schema["enum"].([]any)
	var out []any
	for _, value := range list {
		switch value.(type) {
		case string, float64, bool:
			out = append(out, value)
		}
	}
	return out
}

// ToolsOf has only the tools of an agent file, for who needs to know them before there is a graph.
func ToolsOf(a *spec.Agent) *spec.Graph {
	tools, _ := toolsOf(a, nil)
	g := &spec.Graph{Tools: map[string]spec.Tool{}}
	for _, t := range tools {
		g.Tools[t.Name] = t.Value
	}
	return g
}
