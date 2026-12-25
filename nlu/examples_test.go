package nlu

import (
	"encoding/json/v2"
	"os"
	"testing"

	"github.com/fonoster/answr/spec"
)

func TestReadExamplesRefuses(t *testing.T) {
	const offMap = `"off_map": {"train": ["do you like jazz"], "check": []}`
	if _, err := ReadExamples([]byte(`{` + offMap + `}`)); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, file, want string }{
		{"an unknown key", `{"a": {"train": ["x"], "check": [], "extra": []}, ` + offMap + `}`, "extra"},
		{"no train", `{"a": {"check": []}, ` + offMap + `}`, `no list "train"`},
		{"no check", `{"a": {"train": ["x"]}, ` + offMap + `}`, `no list "check"`},
		{"a repeated intent", `{` + offMap + `, ` + offMap + `}`, "duplicate"},
		{"nothing to train on", `{"a": {"train": [], "check": ["x"]}, ` + offMap + `}`, "no phrasings"},
		{"no off_map", `{"a": {"train": ["x"], "check": []}}`, "off_map"},
		{"a phrasing with no words", `{"a": {"train": ["x", "?!"], "check": []}, ` + offMap + `}`, "no words"},
		{"a phrasing twice in one intent", `{"a": {"train": ["x"], "check": ["X!"]}, ` + offMap + `}`, "again"},
		{"a phrasing in two intents", `{"a": {"train": ["Do you like jazz?"], "check": []}, ` + offMap + `}`, "again"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := ReadExamples([]byte(c.file))
			wantError(t, err, c.want)
		})
	}
}

func dentalExamples(t *testing.T) Examples {
	return readExamples(t, "../examples/dental/nlu/examples.json")
}

// referenceExamples are the phrasings that the reference was made with. The dental agent has learned more since.
func referenceExamples(t *testing.T) Examples {
	return readExamples(t, "testdata/reference-examples.json")
}

func readExamples(t *testing.T, file string) Examples {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	x, err := ReadExamples(data)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func TestDentalExamples(t *testing.T) {
	for _, c := range []struct {
		name      string
		x         Examples
		phrasings int
	}{{"dental", dentalExamples(t), 2667}, {"reference", referenceExamples(t), 2313}} {
		phrasings, check := 0, 0
		for _, p := range c.x {
			phrasings += len(p.Train) + len(p.Check)
			check += len(p.Check)
		}
		if len(c.x) != 34 || phrasings != c.phrasings || check != 460 {
			t.Errorf("%s: got %d intents and %d phrasings, %d of them to check", c.name, len(c.x), phrasings, check)
		}
	}
}

type reference struct {
	MinConfidence float64 `json:"minConfidence"`
	MinSimilarity float64 `json:"minSimilarity"`
	Rows          []struct {
		Language   string  `json:"language"`
		Text       string  `json:"text"`
		Clean      string  `json:"clean"`
		IDs        []int   `json:"ids"`
		Intent     string  `json:"intent"`
		Confidence float64 `json:"confidence"`
		Similarity float64 `json:"similarity"`
	} `json:"rows"`
}

func readReference(t *testing.T) reference {
	t.Helper()
	data, err := os.ReadFile("testdata/reference.json")
	if err != nil {
		t.Fatal(err)
	}
	var r reference
	if err := json.Unmarshal(data, &r, json.RejectUnknownMembers(true)); err != nil {
		t.Fatal(err)
	}
	if len(r.Rows) != 526 {
		t.Fatalf("the reference has %d rows", len(r.Rows))
	}
	return r
}

func TestCleanMatchesTheReference(t *testing.T) {
	for _, row := range readReference(t).Rows {
		if got := Clean(row.Text); got != row.Clean {
			t.Errorf("Clean(%q)\n got %q\nwant %q", row.Text, got, row.Clean)
		}
	}
}

// referenceChecks are the phrasings that set the thresholds, with the numbers of the reference.
func referenceChecks(t *testing.T) []checked {
	t.Helper()
	want := map[string]string{}
	for intent, p := range referenceExamples(t) {
		for _, text := range p.Check {
			want[Clean(text)] = intent
		}
	}
	var rows []checked
	for _, row := range readReference(t).Rows {
		if intent, ok := want[row.Clean]; ok {
			rows = append(rows, checked{intent, best{row.Intent, row.Confidence, row.Similarity}})
		}
	}
	if len(rows) != 460 {
		t.Fatalf("the reference has %d check phrasings", len(rows))
	}
	return rows
}

func TestThresholdsMatchTheReference(t *testing.T) {
	r, rows := readReference(t), referenceChecks(t)
	confidence, similarity := thresholds(rows)
	if confidence != 0.45 || similarity != 0.55 || confidence != r.MinConfidence || similarity != r.MinSimilarity {
		t.Errorf("got %v and %v", confidence, similarity)
	}
}

func TestTrainChecksTheExamples(t *testing.T) {
	_, err := Train(t.Context(), newFake(), Examples{spec.OffMap: {}})
	wantError(t, err, "no phrasings")
}
