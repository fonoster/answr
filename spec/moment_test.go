package spec

import (
	"encoding/json/jsontext"
	"os"
	"strings"
	"testing"

	"github.com/fonoster/answr/internal/jsonpatch"
)

func TestSPC087_RepliesForAMoment(t *testing.T) {
	data, err := os.ReadFile("../examples/dental/graph.json")
	if err != nil {
		t.Fatal(err)
	}
	add := func(path jsontext.Pointer, value any) jsonpatch.Patch {
		return jsonpatch.Patch{Op: "add", Path: path, Value: value}
	}
	list := func(names ...any) []any { return names }
	for _, c := range []struct {
		name string
		p    jsonpatch.Patch
		want string // "" is a valid graph
	}{
		{"replies", add("/intents/parking", map[string]any{"kind": "answer", "description": "x", "replies": list(
			map[string]any{"at": list("book_visit", "hours", "book_visit.booked", "slot:name", "goodbye"), "line": "common.welcome", "next": "hold", "offer": map[string]any{"service": "checkup"}},
			map[string]any{"line": "common.welcome", "asks": map[string]any{"line": "common.how_help", "yes": "book_visit"}})}), ""},
		{"a last reply that may not fit", add("/intents/parking", map[string]any{"kind": "answer", "description": "x", "replies": list(
			map[string]any{"at": list("hours"), "line": "common.welcome"})}), "has to fit always"},
		{"an unknown moment", add("/lines/goodbye/cases", list(map[string]any{"at": list("book_visit.nothing"), "line": "common.welcome"})), "no outcome"},
		{"an unknown value", add("/intents/hours", map[string]any{"kind": "answer", "description": "x", "replies": list(map[string]any{"line": "common.welcome", "offer": map[string]any{"service": "braces"}})}), "no value"},
		{"a line and replies", add("/intents/hours/replies", list(map[string]any{"line": "common.welcome", "offer": map[string]any{"service": "braces"}})), "schema"},
		{"another confirm", add("/lines/book_visit.confirm/cases", list(map[string]any{"at": list("hours"), "line": "common.welcome"})), "the same slots"},
		{"replies of a no", add("/intents/deny", map[string]any{"kind": "control", "description": "x", "replies": list(map[string]any{"line": "common.welcome"})}), "nothing says"},
		{"a value from itself", add("/slots/name/from", "name"), "another slot"},
	} {
		t.Run(c.name, func(t *testing.T) {
			graph, err := jsonpatch.Apply(data, c.p)
			if err != nil {
				t.Fatal(err)
			}
			_, err = ParseGraph(graph)
			if (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
				t.Errorf("got %v, want %q", err, c.want)
			}
		})
	}
}
