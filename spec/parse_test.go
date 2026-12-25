package spec

import (
	"encoding/json/v2"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const everyAgentKey = `
answr: "0.1"
name: Clinic
language: en-US
timezone: America/New_York
systemPrompt: Be brief.
firstMessage: Hello.
goodbyeMessage: Bye.
context: { caller_name: { type: string } }
tools:
  - name: find
    description: Find a visit.
    effect: read
    parameters: { type: object, properties: { day: { type: string, enum: [2026-12-24] } }, required: [day] }
    outcomes:
      zulu: { description: Found., fields: { day: { type: string } }, when: { status: [200], match: { /ok: true } } }
      alpha: {}
      mike: {}
    http: { method: POST, url: https://clinic.example, headers: { Authorization: secret://clinic }, timeoutMs: 100 }
build: { llm: a/b, judge: a/b }
call: { llm: a/b/c, stt: a/b, voice: a/b }
policy: { variety: 0 }
evals:
  toolResults: { find: { outcome: zulu, fields: { day: 2026-12-24 } } }
  scenarios:
    - ref: one
      description: d
      context: { caller_name: Ana }
      conversation:
        - userInput: hi
          expected:
            text: { type: CONTAINS, response: Hello }
            tools: [{ tool: find, parameters: { day: 2026-12-24 }, result: { outcome: zulu } }]
            offMap: false
  simulations:
    - { ref: two, caller: A student, goal: Book, expected: { tools: [{ tool: find }] } }
`

func TestParseAgentKeepsEveryKey(t *testing.T) {
	agent, err := ParseAgent([]byte(everyAgentKey))
	if err != nil {
		t.Fatal(err)
	}
	source, err := toJSON([]byte(everyAgentKey))
	if err != nil {
		t.Fatal(err)
	}
	assertSameJSON(t, agent, source)

	if got := agent.Evals.ToolResults["find"].Fields["day"]; got != "2026-12-24" {
		t.Errorf("an unquoted date became %#v", got)
	}
	var order []string
	for _, outcome := range agent.Tools[0].Outcomes {
		order = append(order, outcome.Name)
	}
	if want := []string{"zulu", "alpha", "mike"}; !slices.Equal(order, want) {
		t.Errorf("outcomes in order %v, want %v", order, want)
	}
}

func TestDentalLive(t *testing.T) {
	source, err := os.ReadFile("../examples/dental/agent.yaml")
	if err != nil {
		t.Fatal(err)
	}
	agent, err := ParseAgent(source)
	if err != nil {
		t.Fatal(err)
	}
	live, err := ParseLive(dentalLive(t))
	if err != nil {
		t.Fatal(err)
	}
	if want := (Live{LLM: agent.Call.LLM, SystemPrompt: agent.SystemPrompt}); *live != want {
		t.Errorf("live.json isn't what agent.yaml says\n got %+v\nwant %+v", *live, want)
	}
	data, err := os.ReadFile("../examples/dental/speech.json")
	if err != nil {
		t.Fatal(err)
	}
	if speech, err := ParseSpeech(data); err != nil || *speech != (Speech{agent.Call.STT, agent.Call.Voice}) {
		t.Errorf("speech.json isn't what agent.yaml says: %+v, %v", speech, err)
	}
}

func TestParseGraphKeepsEveryKey(t *testing.T) {
	data := change(t, dental(t),
		patch{"add", "/entities/guests", map[string]any{"type": "integer", "minimum": 0.0, "maximum": 9.0, "minWords": 1.0, "pattern": "x"}},
		patch{"add", "/slots/day", map[string]any{"entity": "weekday", "description": "d", "cues": []any{"on"}, "filledBy": "caller", "sensitive": false}},
		patch{"add", "/tools/find_visit/http", map[string]any{"method": "GET", "url": "u", "headers": map[string]any{"a": "b"}, "timeoutMs": 1.0}},
		patch{"add", "/tools/find_visit/outcomes/found/when", map[string]any{"status": []any{200.0}, "match": map[string]any{"/a": nil}}},
		patch{"add", "/tools/find_visit/outcomes/found/fields/list", map[string]any{"each": map[string]any{"a": "day"}}},
		patch{"add", "/lines/greeting/closing", []any{map[string]any{"text": "x", "weight": 1.0}}},
	)
	graph, err := ParseGraph(data)
	if err != nil {
		t.Fatal(err)
	}
	// The dental graph leaves out the defaults of its slots.
	var want map[string]any
	if err := json.Unmarshal(data, &want); err != nil {
		t.Fatal(err)
	}
	for _, slot := range want["slots"].(map[string]any) {
		slot := slot.(map[string]any)
		if _, ok := slot["filledBy"]; !ok {
			slot["filledBy"] = "caller"
		}
		if _, ok := slot["sensitive"]; !ok {
			slot["sensitive"] = false
		}
	}
	source, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	assertSameJSON(t, graph, source)
}

func TestDefaults(t *testing.T) {
	agent, err := ParseAgent([]byte(`{"answr": "0.1", "name": "n", "language": "en", "systemPrompt": "p", "firstMessage": "f", "goodbyeMessage": "g"}`))
	if err != nil {
		t.Fatal(err)
	}
	if agent.Policy.Variety != 0.7 {
		t.Errorf("no policy: variety %v", agent.Policy.Variety)
	}

	choose := map[string]any{"then": "choose", "from": "openings", "say": "greeting", "option": "greeting", "set": map[string]any{"day": "offer_day"}}
	graph, err := ParseGraph(change(t, dental(t),
		patch{"replace", "/policy", map[string]any{}},
		patch{"add", "/tools/check_availability/outcomes/full/fields", map[string]any{"openings": map[string]any{"each": map[string]any{"day": "offer_day"}}}},
		patch{"add", "/tools/check_availability/http", map[string]any{"method": "GET", "url": "u"}},
		patch{"replace", "/flows/book_visit/steps/3/on/full", choose},
	))
	if err != nil {
		t.Fatal(err)
	}
	on := graph.Flows["book_visit"].Steps[3].On
	for name, got := range map[string][2]any{
		"variety":               {graph.Policy.Variety, 0.7},
		"filledBy":              {graph.Slots["day"].FilledBy, "caller"},
		"timeoutMs":             {graph.Tools["check_availability"].HTTP.TimeoutMs, 5000},
		"max of a choose":       {on["full"].Max, 3},
		"max of another":        {on["open"].Max, 0},
		"sensitive set by hand": {graph.Slots["name"].Sensitive, true},
	} {
		if got[0] != got[1] {
			t.Errorf("%s: got %v, want %v", name, got[0], got[1])
		}
	}
}

func TestSyntax(t *testing.T) {
	for name, c := range map[string]struct {
		format, text, code string
	}{
		"two YAML documents":              {"agent", "answr: '0.1'\n---\nanswr: '0.1'\n", CodeSyntax},
		"broken YAML":                     {"agent", "answr: [", CodeSyntax},
		"a key repeated through an alias": {"agent", "{x: &k foo, *k : 1, foo: 2}", CodeSyntax},
		"a list as a key":                 {"agent", "{x: &k [1], *k : 1}", CodeSyntax},
		"an alias as a key":               {"agent", "{x: &k foo, *k : 1, k: [1, 2]}", CodeSchema},
		"not a number in JSON":            {"agent", "policy: { variety: .nan }", CodeSyntax},
		"an empty agent":                  {"agent", "", CodeSchema},
		"only a comment":                  {"agent", "# nothing\n", CodeSchema},
		"YAML as a graph":                 {"graph", "answr: '0.1'", CodeSyntax},
		"a repeated key in JSON":          {"graph", `{"answr": "0.1", "answr": "0.1"}`, CodeSyntax},
		"an empty graph":                  {"graph", "", CodeSyntax},
	} {
		t.Run(name, func(t *testing.T) {
			got := parseProblems(t, c.format, []byte(c.text))
			if len(got) != 1 || got[0].Code != c.code || got[0].Path != "" {
				t.Errorf("got %v", got)
			}
		})
	}
}

func TestYAMLMergeAndAlias(t *testing.T) {
	for name, c := range map[string]struct{ yaml, want string }{
		"an alias, a date and a number as a key": {
			"base: &b { z: 1, a: 2026-12-24 }\nalias: *b\n1: x\n",
			`{"base":{"z":1,"a":"2026-12-24"},"alias":{"z":1,"a":"2026-12-24"},"1":"x"}`,
		},
		"merged keys go where the merge is, with explicit values": {
			"base: &b { z: 1, y: 1, x: 1 }\nmerged: { x: 2, <<: *b, y: 2, c: 2 }\n",
			`{"base":{"z":1,"y":1,"x":1},"merged":{"x":2,"z":1,"y":2,"c":2}}`,
		},
		"the first of several merges wins, nested ones too": {
			"a: &a { z: 1, y: 1 }\nb: &b { <<: *a, x: 2, y: 2 }\nm: { <<: [*b, { w: 3, z: 3 }] }\n",
			`{"a":{"z":1,"y":1},"b":{"z":1,"y":2,"x":2},"m":{"z":1,"y":2,"x":2,"w":3}}`,
		},
		"an alias as a key": {
			"{x: &k foo, *k : 1, k: [1, 2]}",
			`{"x":"foo","foo":1,"k":[1,2]}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := toJSON([]byte(c.yaml))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != c.want {
				t.Errorf("got  %s\nwant %s", got, c.want)
			}
		})
	}
}

func TestMergedToolKeepsTheOrderOfItsOutcomes(t *testing.T) {
	file := []byte(`
answr: "0.1"
name: Clinic
language: en-US
systemPrompt: Be brief.
firstMessage: Hello.
goodbyeMessage: Bye.
tools:
  - &tool
    name: find
    description: Find a visit.
    effect: read
    parameters: { type: object, properties: {} }
    outcomes: { zulu: {}, alpha: {}, mike: {}, bravo: {}, yankee: {} }
  - { <<: *tool, name: find_again }
`)
	want := []string{"zulu", "alpha", "mike", "bravo", "yankee"}
	// Go maps have a random order, so once proves little.
	for range 50 {
		agent, err := ParseAgent(file)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, outcome := range agent.Tools[1].Outcomes {
			got = append(got, outcome.Name)
		}
		if agent.Tools[1].Name != "find_again" || !slices.Equal(got, want) {
			t.Fatalf("%s has outcomes %v, want %v", agent.Tools[1].Name, got, want)
		}
	}
}

func TestIntegers(t *testing.T) {
	data := string(dental(t))
	const path = "/flows/book_visit/steps/3/on/open"
	branch := func(max string) []byte {
		out := change(t, []byte(data), patch{"add", path + "/max", "MAX"})
		return []byte(replaceOnce(t, string(out), `"MAX"`, max))
	}
	if got := parseProblems(t, "graph", branch("3.0")); got != nil {
		t.Errorf("3.0 is an integer in JSON Schema, got %v", got)
	}
	got := parseProblems(t, "graph", branch("99999999999999999999"))
	if len(got) != 1 || got[0].Code != CodeSchema || got[0].Path != path+"/max" {
		t.Errorf("got %v", got)
	}
}

func dental(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("../examples/dental/graph.json")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func dentalLive(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("../examples/dental/live.json")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func assertSameJSON(t *testing.T, v any, want []byte) {
	t.Helper()
	got, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var a, b any
	if err := json.Unmarshal(got, &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(want, &b); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestVoiceAdvice(t *testing.T) {
	_, err := ParseAgent([]byte("answr: '0.1'\nname: A\nlanguage: en-US\nfirstMessage: Hi\nsystemPrompt: Hi\ncall: { voice: elevenlabs/abc123 }"))
	if err == nil || !strings.Contains(err.Error(), "elevenlabs/<model>/<voice id>") {
		t.Errorf("got %v", err)
	}
}
