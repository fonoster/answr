package evals

import (
	"context"
	"errors"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fonoster/answr/internal/cli"
	"github.com/fonoster/answr/internal/nlutest"
	"github.com/fonoster/answr/nlu"
	"github.com/fonoster/answr/providers/fake"
	"github.com/fonoster/answr/providers/tools"
	"github.com/fonoster/answr/session"
	"github.com/fonoster/answr/spec"
)

const (
	dental = "../examples/dental/"
	monday = "2026-12-21"
)

func TestDental(t *testing.T) {
	d := newDental(t)
	x := agentFile(t, string(read(t, dental+"agent.yaml")))
	calls := recorder{Tools: d.tools(t, string(read(t, dental+"fake-tools.json"))), made: map[string][]spec.EvalTool{}}
	results, err := Scenarios(t.Context(), d.bundle, d.embedder, calls, x, monday)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 19 {
		t.Fatalf("%d scenarios, not 19", len(results))
	}
	for i, r := range results {
		t.Run(r.Ref, func(t *testing.T) {
			if r.Failure != nil {
				t.Errorf("got %+v", *r.Failure)
			}
			var listed []spec.EvalTool
			for _, turn := range x.Scenarios[i].Conversation {
				listed = append(listed, turn.Expected.Tools...)
			}
			writes := func(all []spec.EvalTool) []spec.EvalTool {
				return slices.DeleteFunc(slices.Clone(all), func(c spec.EvalTool) bool {
					return d.bundle.Graph.Tools[c.Tool].Effect != spec.EffectWrite
				})
			}
			made := calls.made["eval-"+strconv.Itoa(i+1)]
			if got, want := writes(made), writes(listed); !slices.EqualFunc(got, want, func(a, b spec.EvalTool) bool { return reflect.DeepEqual(a, b) }) {
				t.Errorf("the whole call wrote %v, want %v", got, want)
			}
		})
	}
}

func TestDentalOnAnyDay(t *testing.T) {
	d := newDental(t)
	x := agentFile(t, string(read(t, dental+"agent.yaml")))
	runner := d.tools(t, string(read(t, dental+"fake-tools.json")))
	first, err := time.Parse(time.DateOnly, monday)
	if err != nil {
		t.Fatal(err)
	}
	for n := range 7 {
		day := first.AddDate(0, 0, n)
		t.Run(day.Weekday().String(), func(t *testing.T) {
			results, err := Scenarios(t.Context(), d.bundle, d.embedder, runner, x, day.Format(time.DateOnly))
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range results {
				if r.Failure != nil {
					t.Errorf("%s: got %+v", r.Ref, *r.Failure)
				}
			}
		})
	}
}

func TestScenarios(t *testing.T) {
	d := newDental(t)
	runner := d.tools(t, string(read(t, dental+"fake-tools.json")))
	const (
		taken  = "Sorry, that time is taken. The closest I have is Friday at ten thirty. Would that work?"
		booked = "You're all set for Friday at ten thirty. If you're new here, please come ten minutes early to fill in a form. " +
			"Is there anything else I can help you with?"
		check  = `check_availability {"day":"friday","time":"09:00"}`
		book   = `book_visit {"day":"friday","name":"Bob Smith","service":"checkup","time":"10:30"}`
		before = "{userInput: I want a checkup on Friday at nine, expected: {}}, {userInput: yeah that works, expected: {}}, " +
			"{userInput: My name is Bob Smith, expected: {}}, "
	)
	friday := func(expected string) string {
		return "{userInput: I want a checkup on Friday at nine, expected: " + expected + "}"
	}
	yep := func(expected string) string { return before + "{userInput: yep, expected: " + expected + "}" }

	for _, c := range []struct {
		name, turns string
		want        *Failure
	}{
		{"contains, in other letters", friday("{text: {type: CONTAINS, response: FRIDAY AT TEN}}"), nil},
		{"exact, with spaces", friday("{text: {type: EXACT, response: '  " + taken + " '}}"), nil},
		{"doesn't contain", friday("{text: {type: CONTAINS, response: Monday}}"),
			&Failure{"I want a checkup on Friday at nine", `text contains "Monday"`, taken}},
		{"isn't exact", friday("{text: {type: EXACT, response: Friday}}"),
			&Failure{"I want a checkup on Friday at nine", `text is "Friday"`, taken}},
		{"a read that isn't listed", friday("{tools: []}"), nil},
		{"a call that is listed", friday("{tools: [{tool: check_availability, parameters: {day: friday, time: '09:00'}}]}"), nil},
		{"any arguments", yep("{tools: [{tool: book_visit}]}"), nil},
		{"other arguments", friday("{tools: [{tool: check_availability, parameters: {day: friday}}]}"),
			&Failure{"I want a checkup on Friday at nine", `tools check_availability {"day":"friday"}`, "tools " + check}},
		{"a call that wasn't made", friday("{tools: [{tool: check_availability}, {tool: book_visit}]}"),
			&Failure{"I want a checkup on Friday at nine", "tools check_availability, book_visit", "tools " + check}},
		{"a write that isn't listed", yep("{tools: []}"), &Failure{"yep", "tools none", "tools " + book}},
		{"nothing is checked", yep("{}"), nil},
		{"on the map", friday("{offMap: true}"), &Failure{"I want a checkup on Friday at nine", "offMap true", "offMap false"}},
		{"off the map", "{userInput: 'can I bring my parrot?', expected: {offMap: false}}",
			&Failure{"can I bring my parrot?", "offMap false", "offMap true"}},
		{"both as expected", "{userInput: 'can I bring my parrot?', expected: {offMap: true}}, " + friday("{offMap: false}"), nil},
		{"the call was over", "{userInput: bye, expected: {}}, {userInput: bye, expected: {}}", &Failure{"bye", "a reply", "the call was over"}},
		{"the session fails", "{userInput: nobody recorded this, expected: {}}", &Failure{"nobody recorded this", "a reply",
			`matching the sentence: embedding "nobody recorded this": nlutest doesn't know the sentence "nobody recorded this"`}},
		{"the first turn that fails", friday("{offMap: true}") + ", {userInput: bye, expected: {offMap: true}}",
			&Failure{"I want a checkup on Friday at nine", "offMap true", "offMap false"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			x := agentFile(t, small+"evals: {scenarios: [{ref: one, conversation: ["+c.turns+"]}, "+
				"{ref: two, conversation: [{userInput: bye, expected: {}}]}]}")
			got, err := Scenarios(t.Context(), d.bundle, d.embedder, runner, x, monday)
			if want := []Result{{"one", c.want}, {"two", nil}}; err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("got %v, and in the first %+v, and %v", got, got[0].Failure, err)
			}
		})
	}

	t.Run("a write that is sent again counts once", func(t *testing.T) {
		failing := d.tools(t, `[{"tool": "check_availability", "outcome": "taken", "fields": {"offer_day": "friday", "offer_time": "10:30"}},
			{"tool": "book_visit", "status": 500}]`)
		calls := recorder{Tools: failing, made: map[string][]spec.EvalTool{}}
		x := agentFile(t, small+"evals: {scenarios: [{ref: one, conversation: ["+yep("{tools: [{tool: book_visit}]}")+"]}]}")
		got, err := Scenarios(t.Context(), d.bundle, d.embedder, calls, x, monday)
		if err != nil || got[0].Failure != nil {
			t.Errorf("got %+v and %v", got, err)
		}
		if n := len(calls.made["eval-1"]); n != 3 { // the check, and the booking twice
			t.Errorf("got %d requests", n)
		}
	})

	t.Run("the order of the calls", func(t *testing.T) {
		made := []spec.Call{{Tool: "find_visit"}, {Tool: "check_availability"}}
		for _, c := range []struct {
			want []spec.EvalTool
			fit  bool
		}{
			{[]spec.EvalTool{{Tool: "find_visit"}, {Tool: "check_availability"}}, true},
			{[]spec.EvalTool{{Tool: "check_availability"}}, true},
			{[]spec.EvalTool{{Tool: "check_availability"}, {Tool: "find_visit"}}, false},
		} {
			if callsFit(d.bundle.Graph, made, c.want) != c.fit {
				t.Errorf("%v: want %t", c.want, c.fit)
			}
		}
	})

	t.Run("not supported", func(t *testing.T) {
		never := recorder{Tools: failingTools{t}, made: map[string][]spec.EvalTool{}}
		scenario := func(expected string) string {
			return "evals: {scenarios: [{ref: one, conversation: [{userInput: bye, expected: {}}, " + friday(expected) + "]}]}"
		}
		for want, evals := range map[string]string{
			"no evals.scenarios": "evals: {simulations: [{ref: hurried, caller: A student, goal: Book a cleaning}]}",
			"evals.toolResults":  "evals: {toolResults: {book_visit: {outcome: booked}}, scenarios: [{ref: one, conversation: [{userInput: bye, expected: {}}]}]}",
			`the scenario "one", turn 2: SIMILAR needs a judge`:               scenario("{text: {type: SIMILAR, response: taken}}"),
			`the scenario "one", turn 2: the result of the tool "book_visit"`: scenario("{tools: [{tool: book_visit, result: {outcome: booked}}]}"),
		} {
			got, err := Scenarios(t.Context(), d.bundle, d.embedder, never, agentFile(t, small+evals), monday)
			if err == nil || !strings.Contains(err.Error(), want) || got != nil {
				t.Errorf("got %v and %v, want %s", got, err, want)
			}
		}
	})
}

// small is an agent file without its evals.
const small = `answr: "0.1"
name: small
language: en-US
systemPrompt: You answer the phone.
firstMessage: Hello.
goodbyeMessage: Goodbye.
tools:
  - name: book_visit
    description: Book a visit.
    effect: write
    parameters: {type: object, properties: {}}
    outcomes: {booked: {}}
  - name: check_availability
    description: Check a time.
    effect: read
    parameters: {type: object, properties: {day: {type: string}, time: {type: string}}}
    outcomes: {open: {}}
`

// recorder remembers the requests of each session.
type recorder struct {
	session.Tools
	made map[string][]spec.EvalTool
}

func (r recorder) Run(ctx context.Context, id string, c spec.Call) (spec.ToolResult, error) {
	r.made[id] = append(r.made[id], spec.EvalTool{Tool: c.Tool, Parameters: c.Arguments})
	return r.Tools.Run(ctx, id, c)
}

type failingTools struct{ t *testing.T }

func (f failingTools) Run(_ context.Context, _ string, c spec.Call) (spec.ToolResult, error) {
	f.t.Errorf("%s was called", c.Tool)
	return spec.ToolResult{}, errors.New("no call should be made")
}

// dentalAgent is the dental agent with the phrasings of nlutest.
type dentalAgent struct {
	embedder nlu.Embedder
	bundle   *spec.Bundle
}

func newDental(t *testing.T) dentalAgent {
	t.Helper()
	e, phrasings := nlutest.Embedder(t), nlutest.Examples(t)
	x, err := nlu.ReadExamples(phrasings)
	if err != nil {
		t.Fatal(err)
	}
	h, err := nlu.Train(t.Context(), e, x)
	if err != nil {
		t.Fatal(err)
	}
	head, err := h.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	data, err := spec.WriteBundle(map[string][]byte{
		"graph.json": read(t, dental+"graph.json"), "nlu/examples.json": phrasings, "nlu/head.safetensors": head,
	}, e.Model())
	if err != nil {
		t.Fatal(err)
	}
	b, err := spec.ReadBundle(data)
	if err != nil {
		t.Fatal(err)
	}
	return dentalAgent{e, b}
}

// tools runs the tools of the agent on fakes with these rules.
func (d dentalAgent) tools(t *testing.T, rules string) session.Tools {
	t.Helper()
	script, err := fake.LoadRules([]byte(rules))
	if err != nil {
		t.Fatal(err)
	}
	fakes, err := fake.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fakes.Close() })
	fakes.Tools.Set(fake.Behavior[fake.Rule]{Script: script})
	runner, err := tools.New(cli.OnFakes(d.bundle.Graph, fakes.Tools), nil)
	if err != nil {
		t.Fatal(err)
	}
	return runner
}

func agentFile(t *testing.T, text string) spec.Evals {
	t.Helper()
	a, err := spec.ParseAgent([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return a.Evals
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
