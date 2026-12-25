package evals

import (
	"maps"
	"path/filepath"
	"slices"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/fonoster/answr/providers/fake"
	"github.com/fonoster/answr/spec"
)

// Every agent in examples/ parses, and its fake tools answer what its scripted calls ask them. No model is needed for that.
func TestExamples(t *testing.T) {
	files, err := filepath.Glob("../examples/*/agent.yaml")
	if err != nil || len(files) == 0 {
		t.Fatalf("got %q and %v", files, err)
	}
	for _, file := range files {
		dir := filepath.Dir(file)
		t.Run(filepath.Base(dir), func(t *testing.T) {
			a, err := spec.ParseAgent(read(t, file))
			if err != nil {
				t.Fatal(err)
			}
			if err := Check(a.Evals); err != nil {
				t.Fatal(err)
			}
			rules, err := fake.LoadRules(read(t, filepath.Join(dir, "fake-tools.json")))
			if err != nil {
				t.Fatal(err)
			}
			tools := map[string]spec.AgentTool{}
			for _, tool := range a.Tools {
				tools[tool.Name] = tool
				if !slices.ContainsFunc(rules, func(r fake.Rule) bool { return r.Tool == tool.Name && r.Arguments == nil }) {
					t.Errorf("%s has no answer for the arguments that no rule names", tool.Name)
				}
			}
			for _, r := range rules {
				outcome, ok := tools[r.Tool].Outcomes.Get(r.Outcome)
				if !ok || !slices.Equal(slices.Sorted(maps.Keys(r.Fields)), slices.Sorted(maps.Keys(outcome.Fields))) {
					t.Errorf("%s doesn't declare %s with the fields %v", r.Tool, r.Outcome, r.Fields)
				}
				for field, value := range r.Fields {
					fits(t, r.Tool+" "+field, outcome.Fields[field], value)
				}
			}
			refs := map[string]bool{}
			for _, s := range a.Evals.Scenarios {
				if refs[s.Ref] {
					t.Errorf("two calls are %s", s.Ref)
				}
				refs[s.Ref] = true
				for _, turn := range s.Conversation {
					for _, call := range turn.Expected.Tools {
						fits(t, s.Ref+" "+call.Tool, tools[call.Tool].Parameters, call.Parameters)
						if call.Result == nil {
							continue
						}
						if _, ok := tools[call.Tool].Outcomes.Get(call.Result.Outcome); !ok {
							t.Errorf("%s: %s doesn't declare %s", s.Ref, call.Tool, call.Result.Outcome)
						}
					}
				}
			}
		})
	}
}

// fits checks a value against a JSON Schema of the agent file.
func fits(t *testing.T, what string, schema spec.Schema, value any) {
	t.Helper()
	c := jsonschema.NewCompiler()
	if err := c.AddResource("schema.json", map[string]any(schema)); err != nil {
		t.Fatal(err)
	}
	compiled, err := c.Compile("schema.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := compiled.Validate(value); err != nil {
		t.Errorf("%s: %v doesn't fit: %v", what, value, err)
	}
}
