package fake

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/fonoster/answr/spec"
)

func TestTools(t *testing.T) {
	p := start(t)
	p.Tools.Set(Behavior[Rule]{Script: []Rule{
		{Tool: "find", Arguments: map[string]any{"day": "friday", "seats": 3}, Outcome: "both"},
		{Tool: "find", Arguments: map[string]any{"day": "friday"}, Outcome: "day", Fields: map[string]any{"first_time": "10:30"}},
		{Tool: "find", Arguments: map[string]any{"vip": true}, Outcome: "vip"},
		{Tool: "json", Status: 201, Body: jsontext.Value(`{"id": 7}`), Headers: map[string]string{"X-Shard": "2"}},
		{Tool: "null", Status: 200, Body: jsontext.Value(`null`)},
		{Tool: "text", Status: 502, Text: "<h1>Bad gateway</h1>", Headers: map[string]string{"Content-Type": "text/html"}},
		{Tool: "any", Outcome: "ok"},
	}})
	for _, c := range []struct {
		name, method, path, body string
		status                   int
		want                     string
	}{
		{"the first rule that fits", "POST", "find", `{"day": "friday", "seats": 3.0}`, 200, `{"outcome": "both", "fields": {}}`},
		{"a rule is never used up", "POST", "find", `{"day": "friday", "seats": 3}`, 200, `{"outcome": "both", "fields": {}}`},
		{"other arguments don't matter", "POST", "find", `{"day": "friday", "seats": 4}`, 200, `{"outcome": "day", "fields": {"first_time": "10:30"}}`},
		{"in a body, a type matters", "PUT", "find", `{"day": "friday", "seats": "3"}`, 200, `{"outcome": "day", "fields": {"first_time": "10:30"}}`},
		{"in a query, only the text does", "GET", "find?day=friday&seats=3&x=y", "", 200, `{"outcome": "both", "fields": {}}`},
		{"DELETE has a query too", "DELETE", "find?vip=true", "", 200, `{"outcome": "vip", "fields": {}}`},
		{"no arguments", "POST", "any", "", 200, `{"outcome": "ok", "fields": {}}`},
		{"status and body", "POST", "json", `{}`, 201, `{"id": 7}`},
		{"a body of null", "POST", "null", `{}`, 200, `null`},
		{"no rule for the arguments", "POST", "find", `{"day": "monday"}`, 404, `{"error": {"code": "no_rule", "message": "no rule of \"find\" fits these arguments"}}`},
		{"no rule for the tool", "POST", "other", `{}`, 404, `{"error": {"code": "no_rule", "message": "no rule of \"other\" fits these arguments"}}`},
		{"not an object", "POST", "any", `[1]`, 400, `{"error": {"code": "bad_request", "message": "the body is not a JSON object"}}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := do(t, c.method, p.Tools.URL()+"/tools/"+c.path, c.body)
			wantStatus(t, a, c.status)
			wantJSON(t, a.body, c.want)
		})
	}

	a := do(t, http.MethodPost, p.Tools.URL()+"/tools/text", `{}`)
	wantStatus(t, a, 502)
	if a.body != "<h1>Bad gateway</h1>" || a.headers.Get("Content-Type") != "text/html" {
		t.Errorf("got %q as %s", a.body, a.headers.Get("Content-Type"))
	}
	if got := do(t, http.MethodPost, p.Tools.URL()+"/tools/json", `{}`).headers.Get("X-Shard"); got != "2" {
		t.Errorf("X-Shard is %q", got)
	}
	if got, want := *p.Tools.HTTP("find"), (spec.HTTP{Method: "POST", URL: p.Tools.URL() + "/tools/find", TimeoutMs: 5000}); got.Method != want.Method || got.URL != want.URL || got.TimeoutMs != want.TimeoutMs {
		t.Errorf("got %+v, want %+v", got, want)
	}

	for _, c := range []struct{ rule, want string }{
		{`{"tool": "a", "outcome": "x", "status": 200}`, "either outcome or status"},
		{`{"tool": "a"}`, "either outcome or status"},
		{`{"outcome": "x"}`, "needs a tool"},
		{`{"tool": "a", "outcome": "x", "text": "y"}`, "go with status"},
		{`{"tool": "a", "status": 200, "fields": {}}`, "go with outcome"},
		{`{"tool": "a", "status": 200, "body": 1, "text": "y"}`, "either body or text"},
		{`{"tool": "a", "status": 20}`, "status can't be 20"},
		{`{"tool": "a", "outcom": "x"}`, `unknown key "outcom" in /0`},
	} {
		if _, err := LoadRules([]byte("[" + c.rule + "]")); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want %q", c.rule, err, c.want)
		}
	}
}

func TestDentalRules(t *testing.T) {
	read := func(name string) []byte {
		data, err := os.ReadFile("../../examples/dental/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	graph, err := spec.ParseGraph(read("graph.json"))
	if err != nil {
		t.Fatal(err)
	}
	rules, err := LoadRules(read("fake-tools.json"))
	if err != nil {
		t.Fatal(err)
	}
	p := start(t)
	p.Tools.Set(Behavior[Rule]{Script: rules})

	call := func(tool string, arguments map[string]string) string {
		t.Helper()
		body, err := json.Marshal(arguments)
		if err != nil {
			t.Fatal(err)
		}
		a := do(t, http.MethodPost, p.Tools.HTTP(tool).URL, string(body))
		wantStatus(t, a, http.StatusOK)
		return a.body
	}
	taken := map[string]string{
		"friday 09:00": "10:30", "friday 09:30": "10:30", "friday 10:00": "10:30",
		"monday 11:30": "11:00", "tuesday 14:00": "13:30", "thursday 10:00": "09:30",
	}
	days, times := graph.Entities["weekday"].Values, graph.Entities["time"].Values
	if len(days) != 5 || len(times) != 16 {
		t.Fatalf("the graph has %d days and %d times, want 5 and 16", len(days), len(times))
	}
	for day := range days {
		for time := range times {
			want := `{"outcome": "open", "fields": {}}`
			if offer, ok := taken[day+" "+time]; ok {
				want = fmt.Sprintf(`{"outcome": "taken", "fields": {"offer_day": %q, "offer_time": %q}}`, day, offer)
			} else if day == "wednesday" {
				want = `{"outcome": "full", "fields": {}}`
			}
			wantJSON(t, call("check_availability", map[string]string{"day": day, "time": time}), want)
		}
		want := `{"outcome": "found", "fields": {"first_time": "09:00"}}`
		switch day {
		case "wednesday":
			want = `{"outcome": "full", "fields": {}}`
		case "friday":
			want = `{"outcome": "found", "fields": {"first_time": "10:30"}}`
		}
		wantJSON(t, call("first_opening", map[string]string{"day": day}), want)
	}
	for name, visit := range map[string][3]string{
		"Maria Lopez": {"cleaning", "thursday", "10:00"},
		"John Carter": {"checkup", "tuesday", "14:00"},
		"Emily Stone": {"whitening", "monday", "11:30"},
	} {
		wantJSON(t, call("find_visit", map[string]string{"name": name}), fmt.Sprintf(
			`{"outcome": "found", "fields": {"current_service": %q, "current_day": %q, "current_time": %q}}`, visit[0], visit[1], visit[2]))
	}

	for tool, outcome := range map[string]string{
		"find_visit": "not_found", "book_visit": "booked", "move_visit": "moved", "cancel_visit": "canceled",
	} {
		wantJSON(t, call(tool, map[string]string{"name": "Nobody Known"}), fmt.Sprintf(`{"outcome": %q, "fields": {}}`, outcome))
	}
	for tool := range graph.Tools {
		call(tool, nil)
	}
	for _, rule := range rules {
		outcome, ok := graph.Tools[rule.Tool].Outcomes.Get(rule.Outcome)
		if !ok {
			t.Errorf("the graph has no outcome %q of %q", rule.Outcome, rule.Tool)
		}
		if len(rule.Fields) != len(outcome.Fields) {
			t.Errorf("%s %s has %d fields, the graph %d", rule.Tool, rule.Outcome, len(rule.Fields), len(outcome.Fields))
		}
		for field := range rule.Fields {
			if _, ok := outcome.Fields[field]; !ok {
				t.Errorf("the graph has no field %q of %s %s", field, rule.Tool, rule.Outcome)
			}
		}
	}
}
