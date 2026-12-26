package evals

import (
	"context"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fonoster/answr/internal/jsonpatch"
	"github.com/fonoster/answr/internal/nlutest"
	"github.com/fonoster/answr/nlu"
	"github.com/fonoster/answr/spec"
)

const (
	dental = "../examples/dental/"
	monday = "2026-12-21"
)

func TestDental(t *testing.T) {
	d := newDental(t)
	x := agentFile(t, string(read(t, dental+"agent.yaml")))
	results, err := Scenarios(t.Context(), d.bundle, d.embedder, x, monday)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 45 {
		t.Fatalf("%d scenarios, not 45", len(results))
	}
	for _, r := range results {
		t.Run(r.Ref, func(t *testing.T) {
			if r.Failure != nil {
				t.Errorf("got %+v", *r.Failure)
			}
		})
	}
}

// An agent that books badly must not pass.
func TestDentalBroken(t *testing.T) {
	d := newDental(t)
	x := agentFile(t, string(read(t, dental+"agent.yaml")))
	booked := func(change func(*spec.EvalTool)) spec.Evals {
		y := x
		y.ToolResults = slices.Clone(x.ToolResults)
		i := slices.IndexFunc(y.ToolResults, func(r spec.EvalTool) bool { return r.Tool == "book_visit" })
		change(&y.ToolResults[i])
		return y
	}
	early := newDental(t, jsonpatch.Patch{Op: "add", Path: "/flows/book_visit/steps/5", Value: map[string]any{
		"id": "too_early", "call": "book_visit",
		"with": map[string]any{"service": "service", "day": "day", "time": "time", "name": "name"},
		"on":   map[string]any{"booked": map[string]any{"then": "next"}},
	}})
	const book = `book_visit {"day":"tuesday","name":"Ana Perez","service":"cleaning","time":"10:00"}`
	for _, c := range []struct {
		name  string
		evals spec.Evals
		agent dentalAgent
		want  Failure // of the scenario book
	}{
		{"no result for the booking", booked(func(r *spec.EvalTool) { r.Parameters = map[string]any{"name": "Nobody"} }), d,
			Failure{"yes please", "every tool answers", `tool "book_visit": evals.toolResults has no result for these arguments`}},
		{"the booking fails", booked(func(r *spec.EvalTool) { r.Result = &spec.EvalResult{Outcome: spec.OutcomeError} }), d,
			Failure{"yes please", "every tool answers", `tool "book_visit": the client says that it failed`}},
		{"it books before the yes", x, early, Failure{"Ana Perez", "tools no write", "tools " + book}},
	} {
		t.Run(c.name, func(t *testing.T) {
			results, err := Scenarios(t.Context(), c.agent.bundle, c.agent.embedder, c.evals, monday)
			if err != nil {
				t.Fatal(err)
			}
			if got := results[0].Failure; got == nil || *got != c.want {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
			for i, r := range results {
				books := slices.ContainsFunc(x.Scenarios[i].Conversation, func(turn spec.EvalTurn) bool {
					return slices.ContainsFunc(turn.Expected.Tools, func(tool spec.EvalTool) bool { return tool.Tool == "book_visit" })
				})
				if books && r.Failure == nil {
					t.Errorf("%s passed", r.Ref)
				}
			}
		})
	}
}

func TestDentalOnAnyDay(t *testing.T) {
	d := newDental(t)
	x := agentFile(t, string(read(t, dental+"agent.yaml")))
	first, err := time.Parse(time.DateOnly, monday)
	if err != nil {
		t.Fatal(err)
	}
	for n := range 7 {
		day := first.AddDate(0, 0, n)
		t.Run(day.Weekday().String(), func(t *testing.T) {
			results, err := Scenarios(t.Context(), d.bundle, d.embedder, x, day.Format(time.DateOnly))
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range results {
				if r.Failure != nil {
					t.Errorf("%s: got %+v", r.Ref, *r.Failure)
				}
			}

			// Another answer each day proves that the calls really are on that day.
			expected := "{text: {type: CONTAINS, response: Monday to Friday}}" // the clinic is closed
			if tomorrow := day.AddDate(0, 0, 1).Weekday(); tomorrow != time.Saturday && tomorrow != time.Sunday {
				expected = "{tools: [{tool: check_availability, parameters: {day: " + strings.ToLower(tomorrow.String()) + ", time: '16:00'}}]}"
			}
			relative := pretending(t, small+"evals: {scenarios: [{ref: one, conversation: ["+
				"{userInput: I want a whitening tomorrow at 4, expected: "+expected+"}]}]}")
			results, err = Scenarios(t.Context(), d.bundle, tomorrowEmbedder{d.embedder}, relative, day.Format(time.DateOnly))
			if err != nil || results[0].Failure != nil {
				t.Errorf("tomorrow: got %+v and %v", results[0].Failure, err)
			}
		})
	}
}

func TestScenarios(t *testing.T) {
	d := newDental(t)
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
		{"a call with a result of its own", friday("{text: {type: CONTAINS, response: 'Friday at two'}, tools: [{tool: check_availability, " +
			"result: {outcome: taken, fields: {offer_day: friday, offer_time: '14:00'}}}]}"), nil},
		{"a result for other arguments", friday("{tools: [{tool: check_availability, parameters: {day: monday}, result: {outcome: open}}]}"),
			&Failure{"I want a checkup on Friday at nine", `tools check_availability {"day":"monday"}`, "tools " + check}},
		{"a write that isn't listed", yep("{tools: []}"), &Failure{"yep", "tools no write", "tools " + book}},
		{"a write in a turn with no tools", yep("{}"), &Failure{"yep", "tools no write", "tools " + book}},
		{"a read in a turn with no tools", friday("{}"), nil},
		{"on the map", friday("{offMap: true}"), &Failure{"I want a checkup on Friday at nine", "offMap true", "offMap false"}},
		{"off the map", "{userInput: 'can I bring my parrot?', expected: {offMap: false}}",
			&Failure{"can I bring my parrot?", "offMap false", "offMap true"}},
		{"both as expected", "{userInput: 'can I bring my parrot?', expected: {offMap: true}}, " + friday("{offMap: false}"), nil},
		{"the call ends", "{userInput: bye, expected: {ended: true}}", nil},
		{"the call ends, and shouldn't", "{userInput: bye, expected: {ended: false}}", &Failure{"bye", "ended false", "ended true"}},
		{"the call goes on", friday("{ended: false}"), nil},
		{"the call goes on, and shouldn't", friday("{ended: true}"),
			&Failure{"I want a checkup on Friday at nine", "ended true", "ended false"}},
		{"the call was over", "{userInput: bye, expected: {}}, {userInput: bye, expected: {}}", &Failure{"bye", "a reply", "the call was over"}},
		{"the session fails", "{userInput: nobody recorded this, expected: {}}", &Failure{"nobody recorded this", "a reply",
			`the sentence could not be read: the matching model failed: embedding "nobody recorded this": nlutest doesn't know the sentence "nobody recorded this"`}},
		{"the first turn that fails", friday("{offMap: true}") + ", {userInput: bye, expected: {offMap: true}}",
			&Failure{"I want a checkup on Friday at nine", "offMap true", "offMap false"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			x := pretending(t, small+"evals: {scenarios: [{ref: one, conversation: ["+c.turns+"]}, "+
				"{ref: two, conversation: [{userInput: bye, expected: {}}]}]}")
			got, err := Scenarios(t.Context(), d.bundle, d.embedder, x, monday)
			for i := range got {
				if call := got[i].Call; len(call) < 1 || !strings.HasPrefix(call[0], "Agent: ") {
					t.Errorf("the call has %q", call)
				}
				got[i].Call = nil
			}
			if want := []Result{{Ref: "one", Failure: c.want}, {Ref: "two"}}; err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("got %v, and in the first %+v, and %v", got, got[0].Failure, err)
			}
		})
	}

	t.Run("a write that is sent again counts once", func(t *testing.T) {
		x := pretending(t, small+"evals: {scenarios: [{ref: one, conversation: ["+yep("{tools: [{tool: book_visit, result: {outcome: error}}]}")+"]}]}")
		got, err := Scenarios(t.Context(), d.bundle, d.embedder, x, monday)
		want := Failure{"yep", "every tool answers", `tool "book_visit": the client says that it failed`} // and not that it booked twice
		if err != nil || got[0].Failure == nil || *got[0].Failure != want {
			t.Errorf("got %+v and %v", got[0].Failure, err)
		}
	})

	t.Run("a read that fails", func(t *testing.T) {
		x := agentFile(t, small+"evals: {scenarios: [{ref: one, conversation: ["+friday("{}")+"]}]}")
		got, err := Scenarios(t.Context(), d.bundle, d.embedder, x, monday)
		want := Failure{"I want a checkup on Friday at nine", "every tool answers", `tool "check_availability": evals.toolResults has no result for these arguments`}
		if err != nil || got[0].Failure == nil || *got[0].Failure != want {
			t.Errorf("got %+v and %v", got[0].Failure, err)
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
		scenario := func(expected string) string {
			return "evals: {scenarios: [{ref: one, conversation: [{userInput: bye, expected: {}}, " + friday(expected) + "]}]}"
		}
		for want, evals := range map[string]string{
			"no evals.scenarios": "evals: {simulations: [{ref: hurried, caller: A student, goal: Book a cleaning}]}",
			`toolResults, number 2: the agent has no tool "book"`: "evals: {toolResults: [{tool: book_visit, result: {outcome: booked}}, {tool: book, result: {outcome: booked}}], scenarios: [{ref: one, conversation: [{userInput: bye, expected: {}}]}]}",
			`tool "book_visit": no outcome fits`:                  "evals: {toolResults: [{tool: book_visit, result: {outcome: bokoed}}], scenarios: [{ref: one, conversation: [{userInput: bye, expected: {}}]}]}",
			`the scenario "one", turn 2: SIMILAR needs a judge`:   scenario("{text: {type: SIMILAR, response: taken}}"),
		} {
			got, err := Scenarios(t.Context(), d.bundle, d.embedder, agentFile(t, small+evals), monday)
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

// tomorrowEmbedder knows a sentence with "tomorrow" as the one with "Thursday". Only the date decides which day it is.
type tomorrowEmbedder struct{ nlu.Embedder }

func (e tomorrowEmbedder) Embed(ctx context.Context, clean string) ([]float32, error) {
	return e.Embedder.Embed(ctx, strings.Replace(clean, "tomorrow", "thursday", 1))
}

// pretending is an agent file whose tools pretend as the ones of the dental agent.
func pretending(t *testing.T, text string) spec.Evals {
	t.Helper()
	x := agentFile(t, text)
	x.ToolResults = agentFile(t, string(read(t, dental+"agent.yaml"))).ToolResults
	return x
}

// dentalAgent is the dental agent with the phrasings of nlutest.
type dentalAgent struct {
	embedder nlu.Embedder
	bundle   *spec.Bundle
}

func newDental(t *testing.T, changes ...jsonpatch.Patch) dentalAgent {
	t.Helper()
	e, phrasings := nlutest.Embedder(t), nlutest.Examples(t)
	head, err := nlutest.Head(t).Bytes()
	if err != nil {
		t.Fatal(err)
	}
	graph, err := jsonpatch.Apply(read(t, dental+"graph.json"), changes...)
	if err != nil {
		t.Fatal(err)
	}
	data, err := spec.WriteBundle(map[string][]byte{
		"graph.json": graph, "nlu/examples.json": phrasings, "nlu/head.safetensors": head,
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
