package notes_test

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fonoster/answr/notes"
	"github.com/fonoster/answr/spec"
)

func TestConformance(t *testing.T) {
	files, err := filepath.Glob("../spec/conformance/TRN-*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("no cases: %v", err)
	}
	for _, file := range files {
		id := strings.TrimSuffix(filepath.Base(file), ".json")
		t.Run(id, func(t *testing.T) {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			var c struct {
				ID     string `json:"id"`
				Title  string `json:"title"`
				Format string `json:"format"`
				Steps  []struct {
					Note  *notes.Note `json:"note"`
					Now   int64       `json:"now"`
					Heard *spec.Heard `json:"heard"`
					Again int64       `json:"again"`
				} `json:"steps"`
			}
			if err := json.Unmarshal(data, &c, json.RejectUnknownMembers(true)); err != nil {
				t.Fatal(err)
			}
			if c.ID != id || c.Format != "turn" || len(c.Steps) == 0 {
				t.Fatalf("got the case %q with the format %q and %d steps", c.ID, c.Format, len(c.Steps))
			}
			var call notes.Call
			for i, step := range c.Steps {
				if step.Note != nil {
					call = call.With(*step.Note)
					continue
				}
				next, heard, again := notes.Next(call, step.Now)
				if !reflect.DeepEqual(heard, step.Heard) || again != step.Again {
					t.Errorf("step %d: got %+v and again at %d, want %+v and %d", i+1, heard, again, step.Heard, step.Again)
				}
				call = next
			}
		})
	}
}
