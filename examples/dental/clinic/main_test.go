package main

import (
	"fmt"
	"maps"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/fonoster/answr/providers/tools"
	"github.com/fonoster/answr/spec"
)

// TestClinic calls the tools as the engine does, from graph.json, with only their host changed.
func TestClinic(t *testing.T) {
	var out strings.Builder
	server := httptest.NewServer(newClinic(&out))
	defer server.Close()
	g := graph(t)
	source := agent(t)
	for name, tool := range g.Tools {
		want := "http://" + address + "/" + name
		if tool.HTTP == nil || tool.HTTP.URL != want || source[name] != want {
			t.Fatalf("%s: not %s in graph.json (%v) or in agent.yaml (%s)", name, want, tool.HTTP, source[name])
		}
		tool.HTTP.URL = strings.Replace(want, "http://"+address, server.URL, 1)
	}
	runner, err := tools.New(g, nil)
	if err != nil {
		t.Fatal(err)
	}

	visit := func(service, day, time, name string) spec.Values {
		return spec.Values{"service": service, "day": day, "time": time, "name": name}
	}
	at := func(day, time string) spec.Values { return spec.Values{"day": day, "time": time} }
	named := func(name string) spec.Values { return spec.Values{"name": name} }
	for i, c := range []struct {
		call, tool string // a call with the same id is the same request again
		arguments  spec.Values
		outcome    string
		fields     map[string]any
		line       string
	}{
		{"", "check_availability", at("friday", "09:00"), "taken", spec.Values{"offer_day": "friday", "offer_time": "10:30"}, ""},
		{"", "check_availability", at("monday", "09:00"), "open", nil, ""},
		{"", "check_availability", at("saturday", "09:00"), "full", nil, ""},
		{"", "first_opening", spec.Values{"day": "friday"}, "found", spec.Values{"first_time": "10:30"}, ""},
		{"", "find_visit", named("Ana Perez"), "not_found", nil, ""},
		{"", "cancel_visit", named("Ana Perez"), "error", nil, ""},
		{"", "book_visit", visit("checkup", "friday", "09:00", "Ana Perez"), "error", nil, ""},
		{"book", "book_visit", visit("checkup", "friday", "10:30", "Ana Perez"), "booked", nil, "booked: checkup, friday at 10:30, Ana Perez\n"},
		{"book", "book_visit", visit("checkup", "friday", "10:30", "Ana Perez"), "booked", nil, ""},
		{"", "book_visit", visit("checkup", "friday", "10:30", "Leo Marsh"), "error", nil, ""},
		{"", "book_visit", visit("cleaning", "friday", "16:30", "Leo Marsh"), "booked", nil, "booked: cleaning, friday at 16:30, Leo Marsh\n"},
		{"", "check_availability", at("friday", "16:30"), "taken", spec.Values{"offer_day": "friday", "offer_time": "11:00"}, ""},
		{"", "find_visit", named("ana perez"), "found", spec.Values{"current_service": "checkup", "current_day": "friday", "current_time": "10:30"}, ""},
		{"", "move_visit", spec.Values{"name": "ana perez", "day": "friday", "time": "09:00"}, "error", nil, ""},
		{"", "move_visit", spec.Values{"name": "ana perez", "day": "monday", "time": "14:00"}, "moved", nil, "moved: checkup, monday at 14:00, Ana Perez\n"},
		{"", "check_availability", at("friday", "10:30"), "open", nil, ""},
		{"", "cancel_visit", named("ANA PEREZ"), "canceled", nil, "canceled: checkup, monday at 14:00, Ana Perez\n"},
		{"", "find_visit", named("Ana Perez"), "not_found", nil, ""},
	} {
		if c.call == "" {
			c.call = fmt.Sprint("c", i)
		}
		out.Reset()
		got, err := runner.Run(t.Context(), "s1", spec.Call{Call: c.call, Tool: c.tool, Arguments: c.arguments})
		if got.Outcome != c.outcome || !maps.Equal(got.Fields, c.fields) || out.String() != c.line || (err != nil) != (c.outcome == "error") {
			t.Errorf("%d, %s: got %v (%v) and the line %q", i, c.tool, got, err, out.String())
		}
	}

	// Two requests with no key are two requests.
	for _, want := range []int{200, 409} {
		resp, err := server.Client().Post(server.URL+"/book_visit", "application/json",
			strings.NewReader(`{"service":"checkup","day":"tuesday","time":"09:00","name":"Ana Perez"}`))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("without a key: got %d, want %d", resp.StatusCode, want)
		}
	}
}

func graph(t *testing.T) *spec.Graph {
	t.Helper()
	data, err := os.ReadFile("../graph.json")
	if err != nil {
		t.Fatal(err)
	}
	g, err := spec.ParseGraph(data)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// agent gives the url of each tool in agent.yaml.
func agent(t *testing.T) map[string]string {
	t.Helper()
	data, err := os.ReadFile("../agent.yaml")
	if err != nil {
		t.Fatal(err)
	}
	a, err := spec.ParseAgent(data)
	if err != nil {
		t.Fatal(err)
	}
	urls := map[string]string{}
	for _, tool := range a.Tools {
		if tool.HTTP != nil {
			urls[tool.Name] = tool.HTTP.URL
		}
	}
	return urls
}
