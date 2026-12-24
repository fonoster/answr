package spec

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type conformanceCase struct {
	ID       string            `json:"id"`
	Title    string            `json:"title"`
	Format   string            `json:"format"`
	Base     string            `json:"base"`
	Change   []patch           `json:"change"`
	Text     *string           `json:"text"`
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
	if c.Problems == nil {
		t.Fatal("no problems key: a valid document says []")
	}

	got := []expectedProblem{}
	for _, p := range parseProblems(t, c.Format, document(t, file, c)) {
		got = append(got, expectedProblem{p.Code, p.Path})
	}
	if !slices.Equal(got, c.Problems) {
		t.Errorf("%s\n got %v\nwant %v", c.Title, got, c.Problems)
	}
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
	var err error
	switch format {
	case "agent":
		_, err = ParseAgent(data)
	case "graph":
		_, err = ParseGraph(data)
	case "manifest":
		_, err = ParseManifest(data)
	default:
		t.Fatalf("unknown format %q", format)
	}
	if err == nil {
		return nil
	}
	problems, ok := errors.AsType[Problems](err)
	if !ok {
		t.Fatalf("not Problems: %v", err)
	}
	return problems
}

// change applies JSON Patch operations to a YAML or JSON document.
func change(t *testing.T, data []byte, patches ...patch) []byte {
	t.Helper()
	data, err := toJSON(data)
	if err != nil {
		t.Fatal(err)
	}
	var doc any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	for _, p := range patches {
		if doc, err = p.apply(doc, slices.Collect(p.Path.Tokens())); err != nil {
			t.Fatalf("%s %s: %v", p.Op, p.Path, err)
		}
	}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (p patch) apply(at any, path []string) (any, error) {
	if len(path) == 0 {
		return nil, errors.New("can't patch the whole document")
	}
	key, last := path[0], len(path) == 1
	switch at := at.(type) {
	case map[string]any:
		child, exists := at[key]
		if !exists && (!last || p.Op != "add") {
			return nil, fmt.Errorf("no key %q", key)
		}
		if !last {
			child, err := p.apply(child, path[1:])
			at[key] = child
			return at, err
		}
		switch p.Op {
		case "add", "replace":
			at[key] = p.Value
		case "remove":
			delete(at, key)
		default:
			return nil, fmt.Errorf("unknown op %q", p.Op)
		}
		return at, nil
	case []any:
		if key == "-" && last && p.Op == "add" {
			return append(at, p.Value), nil
		}
		i, err := strconv.Atoi(key)
		if err != nil || i < 0 || i > len(at) || i == len(at) && (!last || p.Op != "add") {
			return nil, fmt.Errorf("no index %q", key)
		}
		if !last {
			at[i], err = p.apply(at[i], path[1:])
			return at, err
		}
		switch p.Op {
		case "add":
			return slices.Insert(at, i, p.Value), nil
		case "replace":
			at[i] = p.Value
			return at, nil
		case "remove":
			return slices.Delete(at, i, i+1), nil
		}
		return nil, fmt.Errorf("unknown op %q", p.Op)
	}
	return nil, fmt.Errorf("nothing under %q", key)
}
