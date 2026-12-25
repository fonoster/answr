package spec

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fonoster/answr/internal/jsonpatch"
)

type conformanceCase struct {
	ID       string            `json:"id"`
	Title    string            `json:"title"`
	Format   string            `json:"format"`
	Base     string            `json:"base"`
	Change   []patch           `json:"change"`
	Text     *string           `json:"text"`
	Problems []expectedProblem `json:"problems"`
	More     bool              `json:"more"`
	Rows     jsontext.Value    `json:"rows"`
}

// changeRow is one of several changes of the same base.
type changeRow struct {
	Change   []patch           `json:"change"`
	Problems []expectedProblem `json:"problems"`
}

// serverRow is one answr.yaml.
type serverRow struct {
	Env      map[string]string `json:"env"`
	Text     string            `json:"text"`
	Value    jsontext.Value    `json:"value"`
	Problems []expectedProblem `json:"problems"`
}

type expectedProblem struct {
	Code string `json:"code"`
	Path string `json:"path"`
}

type patch struct {
	Op    string           `json:"op"`
	Path  jsontext.Pointer `json:"path"`
	Value any              `json:"value"`
}

func TestConformance(t *testing.T) {
	files, err := filepath.Glob("conformance/SPC-*.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no cases in spec/conformance")
	}
	for _, file := range files {
		t.Run(strings.TrimSuffix(filepath.Base(file), ".json"), func(t *testing.T) { runCase(t, file) })
	}
}

func runCase(t *testing.T, file string) {
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var c conformanceCase
	if err := json.Unmarshal(data, &c, json.RejectUnknownMembers(true)); err != nil {
		t.Fatal(err)
	}
	if want := strings.TrimSuffix(filepath.Base(file), ".json"); c.ID != want {
		t.Fatalf("id is %q in the file of %s", c.ID, want)
	}
	if c.Format == "bundle" {
		runSizes(t, readRows[sizeRow](t, c.Rows))
		return
	}
	if c.Format == "server" {
		runServer(t, readRows[serverRow](t, c.Rows))
		return
	}
	if c.Rows != nil {
		if c.Change != nil || c.Problems != nil {
			t.Fatal("with rows, change and problems go in each one")
		}
		for _, row := range readRows[changeRow](t, c.Rows) {
			c.Change, c.Problems = row.Change, row.Problems
			runDocument(t, file, c)
		}
		return
	}
	runDocument(t, file, c)
}

func readRows[T any](t *testing.T, data jsontext.Value) []T {
	t.Helper()
	var rows []T
	if err := json.Unmarshal(data, &rows, json.RejectUnknownMembers(true)); err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 {
		t.Fatal("no rows")
	}
	return rows
}

func runDocument(t *testing.T, file string, c conformanceCase) {
	t.Helper()
	if c.Problems == nil {
		t.Fatal("no problems key: a valid document says []")
	}

	got := []expectedProblem{}
	problems, more := parseDocument(t, c.Format, document(t, file, c))
	for _, p := range problems {
		got = append(got, expectedProblem{p.Code, p.Path})
	}
	if !slices.Equal(got, c.Problems) {
		t.Errorf("%s, with %v\n got %v\nwant %v", c.Title, c.Change, got, c.Problems)
	}
	if more != c.More {
		t.Errorf("%s: more is %v", c.Title, more)
	}
}

func runServer(t *testing.T, rows []serverRow) {
	for i, row := range rows {
		server, err := ParseServer([]byte(row.Text), lookup(row.Env))
		got := []expectedProblem{}
		if err != nil {
			problems, ok := errors.AsType[Problems](err)
			if !ok {
				t.Fatalf("row %d: not Problems: %v", i+1, err)
			}
			for _, p := range problems {
				got = append(got, expectedProblem{p.Code, p.Path})
			}
		}
		if row.Problems == nil || !slices.Equal(got, row.Problems) {
			t.Errorf("row %d\n got %v\nwant %v", i+1, got, row.Problems)
		} else if row.Value != nil {
			assertSameJSON(t, server, row.Value)
		}
	}
}

func lookup(env map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) { value, ok := env[name]; return value, ok }
}

func document(t *testing.T, file string, c conformanceCase) []byte {
	t.Helper()
	if (c.Text == nil) == (c.Base == "") {
		t.Fatal("a case has either text or base")
	}
	if c.Text != nil {
		if c.Change != nil {
			t.Fatal("change needs a base")
		}
		return []byte(*c.Text)
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(file), c.Base))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Change) == 0 {
		return data
	}
	return change(t, data, c.Change...)
}

func parseProblems(t *testing.T, format string, data []byte) Problems {
	t.Helper()
	problems, _ := parseDocument(t, format, data)
	return problems
}

func parseDocument(t *testing.T, format string, data []byte) (_ Problems, more bool) {
	t.Helper()
	var err error
	switch format {
	case "agent":
		_, err = ParseAgent(data)
	case "graph":
		_, err = ParseGraph(data)
	case "manifest":
		_, err = ParseManifest(data)
	case "live":
		_, err = ParseLive(data)
	case "speech":
		_, err = ParseSpeech(data)
	case "recordings":
		_, err = ParseRecordings(data)
	default:
		t.Fatalf("unknown format %q", format)
	}
	if err == nil {
		return nil, false
	}
	problems, ok := errors.AsType[Problems](err)
	if !ok {
		t.Fatalf("not Problems: %v", err)
	}
	return problems, strings.Contains(err.Error(), "There are more problems. Only the first 100 are shown")
}

// change applies JSON Patch operations to a YAML or JSON document.
func change(t *testing.T, data []byte, patches ...patch) []byte {
	t.Helper()
	data, err := toJSON(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range patches {
		if data, err = jsonpatch.Apply(data, jsonpatch.Patch(p)); err != nil {
			t.Fatal(err)
		}
	}
	return data
}
