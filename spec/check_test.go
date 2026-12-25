package spec

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func replaceOnce(t *testing.T, text, from, to string) string {
	t.Helper()
	if strings.Count(text, from) != 1 {
		t.Fatalf("%q isn't there exactly once", from)
	}
	return strings.Replace(text, from, to, 1)
}

func TestSchemaProblem(t *testing.T) {
	const step = "/flows/book_visit/steps/0"
	for _, c := range []struct {
		name          string
		change        patch
		path, message string
	}{
		{"an unknown key names the key", patch{"add", step + "/prompt", "x"}, step, "additional properties 'prompt' not allowed"},
		{"a missing key names the key", patch{"remove", step + "/invalid", nil}, step, "missing property 'invalid'"},
		{"a bad name deep in the document", patch{"add", "/tools/find_visit/outcomes/Lost", map[string]any{}}, "/tools/find_visit/outcomes", `bad name "Lost"`},
	} {
		t.Run(c.name, func(t *testing.T) {
			data := change(t, dental(t), c.change)
			// The library walks maps in random order, so once proves little.
			for range 30 {
				got := parseProblems(t, "graph", data)
				if want := (Problem{CodeSchema, c.path, c.message}); len(got) != 1 || got[0] != want {
					t.Fatalf("got %v, want %v", got, want)
				}
			}
		})
	}
}

func TestCheck(t *testing.T) {
	const check = "/flows/book_visit/steps/3"
	set := func(path string, v any) patch { return patch{"add", jsontext.Pointer(path), v} }
	line := func(id, text string) patch { return set("/lines/"+id, map[string]any{"text": text}) }

	for _, c := range []struct {
		name   string
		change []patch
		want   []string // code, path
	}{
		{"entity of a slot", []patch{set("/slots/day/entity", "nope")}, []string{"unknown_ref /slots/day/entity"}},
		{"line of an answer", []patch{set("/intents/hours/line", "nope")}, []string{"unknown_ref /intents/hours/line"}},
		{"flow of an intent", []patch{set("/intents/refund", map[string]any{"kind": "flow", "description": "d"})}, []string{"unknown_ref /intents/refund"}},
		{"slot of a field", []patch{set("/tools/first_opening/outcomes/full/fields", map[string]any{"a/b": "nope", "list": map[string]any{"each": map[string]any{"x": "nope"}}})},
			[]string{"unknown_ref /tools/first_opening/outcomes/full/fields/a~1b", "unknown_ref /tools/first_opening/outcomes/full/fields/list/each/x"}},
		{"a name in a line, once for all wordings", []patch{set("/lines/greeting", map[string]any{"text": "{nope}", "ways": []any{map[string]any{"text": "{nope} {day}", "weight": 1.0}}})},
			[]string{"unknown_ref /lines/greeting", "value_not_known /lines/greeting"}},
		{"closing counts", []patch{set("/lines/greeting", map[string]any{"text": "Hi", "closing": []any{map[string]any{"text": "{day}", "weight": 1.0}}})},
			[]string{"value_not_known /lines/greeting"}},
		{"with: a parameter and a slot", []patch{set(check+"/with/nope", "nope")}, []string{"unknown_ref " + check + "/with/nope", "unknown_ref " + check + "/with/nope"}},
		{"clear and both sides of set", []patch{
			set(check+"/on/full/clear", []any{"day", "nope"}),
			set(check+"/on/taken/set", map[string]any{"nope": "nope2"}),
		}, []string{"unknown_ref " + check + "/on/full/clear/1", "unknown_ref " + check + "/on/taken/set/nope", "unknown_ref " + check + "/on/taken/set/nope"}},
		{"from must be a list field", []patch{set(check+"/on/taken/from", "offer_day")}, []string{"unknown_ref " + check + "/on/taken/from"}},
		{"an unknown tool skips with and outcomes, not the lines of its branches", []patch{
			set("/flows/find_opening/steps/1/call", "nope"),
			set("/flows/find_opening/steps/1/with", map[string]any{"nope": "nope"}),
			set("/flows/find_opening/steps/1/on/full/again", "nope"),
		}, []string{
			"unknown_ref /flows/find_opening/steps/1/call",
			"value_not_known /flows/find_opening/steps/1/on/found/say", // {first_time} came from the tool
			"unknown_ref /flows/find_opening/steps/1/on/full/again",
		}},
		{"an unknown slot leaves later lines without the value", []patch{set("/flows/find_opening/steps/0/collect", "nope")}, []string{
			"unknown_ref /flows/find_opening/steps/0/collect",
			"value_not_known /flows/find_opening/steps/1/on/found/say",
			"not_collected /flows/find_opening/steps/1/on/full/clear/0",
			"value_not_known /flows/find_opening/steps/1/on/full/say",
			"value_not_known /flows/find_opening/steps/1/with/day",
		}},
		{"invalid and partial can't use the slot being collected, ask can't either", []patch{line("find_opening.day.invalid", "{day}?"), line("find_opening.day", "{day}?")}, []string{
			"value_not_known /flows/find_opening/steps/0/ask",
			"value_not_known /flows/find_opening/steps/0/invalid",
		}},
		{"fields are known after a branch that goes on, not after others", []patch{line("move_visit.day", "{current_day}"), line("book_visit.name", "{offer_day}")},
			[]string{"value_not_known /flows/book_visit/steps/4/ask"}},
		{"only option can use the slots of each", []patch{
			set("/tools/check_availability/outcomes/full/fields", map[string]any{"openings": map[string]any{"each": map[string]any{"day": "offer_day"}}}),
			line("x.option", "{offer_day}"),
			set(check+"/on/full", map[string]any{"then": "choose", "from": "openings", "say": "x.option", "option": "x.option", "more": "x.option", "set": map[string]any{"day": "offer_day"}}),
		}, []string{"value_not_known " + check + "/on/full/more", "value_not_known " + check + "/on/full/say"}},
		{"a step's handlers use what is known there, the agent's only context", []patch{
			line("x", "{service} {time}"),
			set("/flows/book_visit/steps/2/handlers", map[string]any{"silence": []any{map[string]any{"then": "stay", "say": "x"}}}),
			set("/handlers/silence/0/say", "book_visit.confirm"),
		}, []string{
			"value_not_known /flows/book_visit/steps/2/handlers/silence/0/say", // {time}
			"value_not_known /handlers/silence/0/say", "value_not_known /handlers/silence/0/say",
			"value_not_known /handlers/silence/0/say", "value_not_known /handlers/silence/0/say",
		}},
		{"a call with no branch that goes on makes nothing known", []patch{set(check+"/on/open/then", "finish"), set(check+"/on/taken/then", "finish"), line("book_visit.name", "{offer_day}")},
			[]string{"value_not_known /flows/book_visit/steps/4/ask"}},
		{"no line for anything else, when nothing names it", []patch{
			{"remove", "/lines/common.anything_else", nil},
			{"replace", "/completed/say", "common.how_help"},
		}, nil},
		{"completed can't say a line that doesn't exist", []patch{set("/completed/say", "nope")}, []string{"unknown_ref /completed/say"}},
		{"completed uses only context", []patch{set("/completed/on/thanks/say", "find_opening.first_opening.full")},
			[]string{"value_not_known /completed/on/thanks/say"}},
		{"the agent's handlers can clear what any flow collects, a step only what its own does", []patch{
			set("/handlers/no/0/clear", []any{"service", "offer_day"}),
			set("/flows/find_opening/steps/1/on/full/clear", []any{"day", "service"}),
		}, []string{
			"not_collected /flows/find_opening/steps/1/on/full/clear/1",
			"not_collected /handlers/no/0/clear/1",
		}},
		{"an intent of another kind doesn't start a flow", []patch{set("/intents/find_opening/kind", "control")}, []string{"missing_intent /flows/find_opening"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var got []string
			for _, p := range parseProblems(t, "graph", change(t, dental(t), c.change...)) {
				got = append(got, p.Code+" "+p.Path)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("\n got %s\nwant %s", strings.Join(got, "\n     "), strings.Join(c.want, "\n     "))
			}
		})
	}
}

func TestProblemsAreSortedAndPrintOnePerLine(t *testing.T) {
	got := parseProblems(t, "graph", change(t, dental(t),
		patch{"remove", "/flows/book_visit/steps/3/with/day", nil},
		patch{"remove", "/flows/book_visit/steps/3/with/time", nil},
	)).Error()
	want := `/flows/book_visit/steps/3/with: check_availability needs the parameter "day" (missing_argument)
/flows/book_visit/steps/3/with: check_availability needs the parameter "time" (missing_argument)`
	if got != want {
		t.Errorf("got\n%s", got)
	}
}

func TestProblemsStopAtTheLimit(t *testing.T) {
	// Each intent says a line that doesn't exist.
	graph := func(problems int) []byte {
		var g map[string]any
		if err := json.Unmarshal(dental(t), &g); err != nil {
			t.Fatal(err)
		}
		for i := range problems {
			g["intents"].(map[string]any)[fmt.Sprintf("i%d", i)] = map[string]any{"kind": "answer", "description": "x", "line": "lost"}
		}
		data, err := json.Marshal(g)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	if problems, more := parseDocument(t, "graph", graph(100)); len(problems) != 100 || more {
		t.Errorf("got %d of 100 problems, and more is %v", len(problems), more)
	}
	many := graph(200)
	first, more := parseDocument(t, "graph", many)
	if len(first) != 100 || !more {
		t.Fatalf("got %d of 200 problems, and more is %v", len(first), more)
	}
	// Maps are walked in random order, so once proves little.
	for range 10 {
		if again := parseProblems(t, "graph", many); !slices.Equal(again, first) {
			t.Fatal("other problems the second time")
		}
	}
}

func TestComparePointers(t *testing.T) {
	names := []string{"", "a", "ab", "a!", "a/", "a~", "a0", "~", "/", "b"}
	for _, a := range names {
		for _, b := range names {
			for _, pair := range [][2][]string{{{a}, {b}}, {{a, "x"}, {b, "x"}}, {{"x", a, b}, {"x", b, a}}} {
				got, want := comparePointers(pair[0], pair[1]), strings.Compare(pointer(pair[0]...), pointer(pair[1]...))
				if got != want {
					t.Errorf("%q: got %d, want %d", pair, got, want)
				}
			}
		}
	}
}

func TestProblemsCutLongNames(t *testing.T) {
	whole, long := strings.Repeat("ñ", 80), strings.Repeat("ñ", 81)
	ascii, asciiCut := strings.Repeat("a", 81), strings.Repeat("a", 80)+"…"
	cut := whole + "…"
	intent := map[string]any{"kind": "answer", "description": "x", "line": ascii}
	replace := func(path jsontext.Pointer, value any) patch { return patch{"add", path, value} }
	for _, c := range []struct {
		name   string
		format string
		data   []byte
		want   Problem
	}{
		{"a name that fits", "graph", change(t, dental(t), replace("/slots/day/"+jsontext.Pointer(whole), 1)),
			Problem{CodeSchema, "/slots/day", "additional properties '" + whole + "' not allowed"}},
		{"an unknown key", "graph", change(t, dental(t), replace("/slots/day/"+jsontext.Pointer(long), 1)),
			Problem{CodeSchema, "/slots/day", "additional properties '" + cut + "' not allowed"}},
		{"a bad name", "graph", change(t, dental(t), replace("/tools/find_visit/outcomes/"+jsontext.Pointer(long), map[string]any{})),
			Problem{CodeSchema, "/tools/find_visit/outcomes", `bad name "` + cut + `"`}},
		{"a bad value", "graph", change(t, dental(t), replace("/flows/book_visit/steps/0/id", long)),
			Problem{CodeSchema, "/flows/book_visit/steps/0/id", "'" + cut + "' does not match pattern '^[a-z][a-z0-9_]*$'"}},
		{"a line that isn't there", "graph", change(t, dental(t), replace("/intents/"+jsontext.Pointer(ascii), intent)),
			Problem{CodeUnknownRef, "/intents/" + asciiCut + "/line", `there is no line "` + asciiCut + `"`}},
		{"a repeated key", "graph", []byte(`{"` + long + `": 1, "` + long + `": 2}`),
			Problem{CodeSyntax, "", `jsontext: duplicate object member name "` + cut + `"`}},
		{"a newer format", "manifest", []byte(`{"answr": "1.` + strings.Repeat("0", 80) + `"}`),
			Problem{CodeNewerFormat, "/answr", "this bundle is format 1." + strings.Repeat("0", 78) + "…, and this runtime reads up to 0.1"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := parseProblems(t, c.format, c.data); len(got) != 1 || got[0] != c.want {
				t.Errorf("got\n%v\nwant\n%v", got, Problems{c.want})
			}
		})
	}
}
