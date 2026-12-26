package session_test

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fonoster/answr/session"
	"github.com/fonoster/answr/spec"
)

func TestConformance(t *testing.T) {
	files, err := filepath.Glob("../spec/conformance/ENG-*.json")
	if err != nil {
		t.Fatal(err)
	}
	ran := 0
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var c struct {
			ID     string          `json:"id"`
			Title  string          `json:"title"`
			Format string          `json:"format"`
			Tool   spec.Tool       `json:"tool"`
			Call   spec.Call       `json:"call"`
			Output string          `json:"output"`
			Result spec.ToolResult `json:"result"`
		}
		if err := json.Unmarshal(data, &struct {
			Format *string `json:"format"`
		}{&c.Format}); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		if c.Format != "tool_result" { // the others are for engine
			continue
		}
		ran++
		id := strings.TrimSuffix(filepath.Base(file), ".json")
		t.Run(id, func(t *testing.T) {
			if err := json.Unmarshal(data, &c, json.RejectUnknownMembers(true)); err != nil {
				t.Fatal(err)
			}
			if c.ID != id {
				t.Fatalf("id is %q in the file of %s", c.ID, id)
			}
			got, err := session.ReadResult(&spec.Graph{Tools: map[string]spec.Tool{c.Call.Tool: c.Tool}}, c.Call, c.Output)
			if !reflect.DeepEqual(got, c.Result) {
				t.Errorf("%s\n got %v (%v)\nwant %v", c.Title, got, err, c.Result)
			}
			if (err != nil) != (got.Outcome == spec.OutcomeError) {
				t.Errorf("the outcome is %q and err is %v", got.Outcome, err)
			}
		})
	}
	if ran == 0 {
		t.Fatal("no tool_result cases in spec/conformance")
	}
}
