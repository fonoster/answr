package lang_test

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fonoster/answr/nlu/lang"
	"github.com/fonoster/answr/nlu/lang/en"
	"github.com/fonoster/answr/nlu/lang/es"
	"github.com/fonoster/answr/spec"
)

const conformance = "../../spec/conformance"

func languages() map[string]lang.Language {
	return map[string]lang.Language{"en": en.New(), "es": es.New()}
}

type valueCase struct {
	ID        string           `json:"id"`
	Title     string           `json:"title"`
	Format    string           `json:"format"`
	Entities  string           `json:"entities"`
	Entity    string           `json:"entity"`
	Date      string           `json:"date,omitzero"`
	Sentences map[string][]row `json:"sentences"`
}

type row struct {
	Entity   string         `json:"entity"`
	Text     string         `json:"text"`
	Value    jsontext.Value `json:"value"` // nil when the row has none, and null when nothing is heard
	Problem  string         `json:"problem"`
	Expected bool           `json:"expected"`
	Before   string         `json:"before"`
	Say      string         `json:"say"`
}

// The keys of each format besides those that every case has, and the keys of its rows.
var formats = map[string]struct{ file, row []string }{
	"hear":    {[]string{"entities", "entity", "date"}, []string{"entity", "text", "value", "problem", "expected"}},
	"say":     {[]string{"entities", "entity"}, []string{"entity", "value", "say"}},
	"correct": {nil, []string{"text", "value", "problem", "before", "expected"}},
}

// These belong to other parts of nlu, which have their own runners.
var otherFormats = []string{"clean", "words", "match", "train", "thresholds", "reading"}

var errOther = errors.New("a format of another runner")

func TestConformance(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(conformance, "NLU-*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no cases in spec/conformance")
	}
	for _, file := range files {
		id := strings.TrimSuffix(filepath.Base(file), ".json")
		t.Run(id, func(t *testing.T) {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			c, err := parseCase(id, data)
			if errors.Is(err, errOther) {
				t.Skip(err)
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, language := range slices.Sorted(maps.Keys(c.Sentences)) {
				t.Run(language, func(t *testing.T) { runRows(t, c, language) })
			}
		})
	}
}

func parseCase(id string, data []byte) (valueCase, error) {
	var c valueCase
	var keys map[string]jsontext.Value
	if err := json.Unmarshal(data, &keys); err != nil {
		return c, err
	}
	var head struct {
		ID     string `json:"id"`
		Format string `json:"format"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return c, err
	}
	if head.ID != id {
		return c, fmt.Errorf("id is %q in the file of %s", head.ID, id)
	}
	if slices.Contains(otherFormats, head.Format) {
		return c, fmt.Errorf("%w: %s", errOther, head.Format)
	}
	format, ok := formats[head.Format]
	if !ok {
		return c, fmt.Errorf("unknown format %q", head.Format)
	}
	if err := json.Unmarshal(data, &c, json.RejectUnknownMembers(true)); err != nil {
		return c, err
	}
	want := append([]string{"id", "title", "format", "sentences"}, format.file...)
	if got := slices.Sorted(maps.Keys(keys)); !slices.Equal(got, slices.Sorted(slices.Values(want))) {
		return c, fmt.Errorf("a %s case has the keys %v, not %v", head.Format, want, got)
	}
	if len(c.Sentences) == 0 {
		return c, errors.New("no sentences")
	}
	var raw struct {
		Sentences map[string][]map[string]jsontext.Value `json:"sentences"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return c, err
	}
	for language, rows := range c.Sentences {
		if _, ok := languages()[language]; !ok {
			return c, fmt.Errorf("no package for the language %q", language)
		}
		if len(rows) == 0 {
			return c, fmt.Errorf("no sentences in %q", language)
		}
		for i, r := range rows {
			for key := range raw.Sentences[language][i] {
				if !slices.Contains(format.row, key) {
					return c, fmt.Errorf("%s row %d: a %s row has no %q", language, i, head.Format, key)
				}
			}
			if err := r.valid(head.Format); err != nil {
				return c, fmt.Errorf("%s row %d: %w", language, i, err)
			}
		}
	}
	return c, nil
}

func (r row) valid(format string) error {
	switch {
	case format == "say" && (r.Say == "" || r.Value == nil || r.Value.Kind() == 'n'):
		return errors.New("needs a value and say")
	case format == "say":
		return nil
	case r.Text == "":
		return errors.New("needs a text")
	case r.Value == nil && r.Problem == "":
		return errors.New("needs a value or a problem")
	case format == "correct" && r.Problem == spec.ProblemPartial:
		return errors.New("a corrected name is never partial")
	case r.Problem == "", r.Problem == spec.ProblemInvalid && r.Value == nil,
		r.Problem == spec.ProblemPartial && (r.Value == nil || r.Value.Kind() != 'n'):
		return nil
	}
	return errors.New("the problem is invalid or partial, and only partial can have a value too")
}

func entities(t testing.TB, dir, language string) map[string]spec.Entity {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(conformance, dir, language+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var es map[string]spec.Entity
	if err := json.Unmarshal(data, &es, json.RejectUnknownMembers(true)); err != nil {
		t.Fatal(err)
	}
	return es
}

// things are the names of every choice.
func things(es map[string]spec.Entity) []string {
	var out []string
	for _, id := range slices.Sorted(maps.Keys(es)) {
		if es[id].Type != "choice" {
			continue
		}
		for _, key := range slices.Sorted(maps.Keys(es[id].Values)) {
			v := es[id].Values[key]
			out = append(out, key)
			if v.Say != "" {
				out = append(out, v.Say)
			}
			out = append(out, v.Synonyms...)
		}
	}
	return out
}

func runRows(t *testing.T, c valueCase, language string) {
	l := languages()[language]
	if c.Format == "correct" {
		for _, r := range c.Sentences[language] {
			got, heard := l.Correct(r.Text, lang.Correction{Before: r.Before, Expected: r.Expected})
			check(t, fmt.Sprintf("%q before", r.Before), r, got, heard)
		}
		return
	}
	all := entities(t, c.Entities, language)
	for _, r := range c.Sentences[language] {
		id := c.Entity
		if r.Entity != "" {
			id = r.Entity
		}
		e, ok := all[id]
		if !ok {
			t.Fatalf("no entity %q", id)
		}
		if c.Format == "say" {
			value := r.value(t)
			if got := l.Say(e, value); got != r.Say {
				t.Errorf("%s %v is said %q, want %q", id, value, got, r.Say)
			}
			continue
		}
		got, heard := l.Hear(r.Text, e, lang.Hint{Expected: r.Expected, Date: c.Date, Things: things(all)})
		check(t, id, r, got, heard)
	}
}

func check(t *testing.T, about string, r row, got lang.Value, heard bool) {
	t.Helper()
	want := lang.Value{Value: r.value(t), Problem: r.Problem}
	if got != want || heard != (want != lang.Value{}) {
		t.Errorf("%s in %q (expected: %t)\n got %+v %t\nwant %+v", about, r.Text, r.Expected, got, heard, want)
	}
}

func (r row) value(t *testing.T) any {
	t.Helper()
	var value any
	if r.Value != nil {
		if err := json.Unmarshal(r.Value, &value); err != nil {
			t.Fatal(err)
		}
	}
	return value
}

func TestConformanceRejects(t *testing.T) {
	const correct = `{"id":"NLU-900","title":"t","format":"correct","sentences":{"en":[{"text":"Ana","value":"Ana"}]}}`
	testRejects(t, correct, map[string][2]string{
		"correct with an entity":             {`"sentences"`, `"entity":"name","sentences"`},
		"correct, neither value nor problem": {`,"value":"Ana"`, ``},
		"correct, partial":                   {`"value":"Ana"`, `"value":"Ana","problem":"partial"`},
		"correct with an entity in a row":    {`"value":"Ana"`, `"value":"Ana","entity":"name"`},
	})
	const hear = `{"id":"NLU-900","title":"t","format":"hear","entities":"entities","entity":"day","date":"2026-12-23",` +
		`"sentences":{"en":[{"text":"Monday","value":"monday"}]}}`
	testRejects(t, hear, map[string][2]string{
		"unknown key":                   {`"title"`, `"tittle":"t","title"`},
		"unknown key in a row":          {`"text"`, `"txet":"t","text"`},
		"key of another format":         {`"format":"hear"`, `"format":"say"`},
		"key of another format, in row": {`"value":"monday"`, `"value":"monday","say":"Monday"`},
		"missing key":                   {`"date":"2026-12-23",`, ``},
		"unknown format":                {`"format":"hear"`, `"format":"listen"`},
		"file name that isn't its id":   {`NLU-900`, `NLU-901`},
		"neither value nor problem":     {`,"value":"monday"`, ``},
		"invalid with a value":          {`"value":"monday"`, `"value":"monday","problem":"invalid"`},
		"language with no package":      {`"en"`, `"fr"`},
		"before in a hear row":          {`"text"`, `"before":"Ana","text"`},
	})
}

func testRejects(t *testing.T, good string, changes map[string][2]string) {
	if _, err := parseCase("NLU-900", []byte(good)); err != nil {
		t.Fatalf("a good case fails: %v", err)
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			data := strings.Replace(good, change[0], change[1], 1)
			if data == good {
				t.Fatal("the change changes nothing")
			}
			if _, err := parseCase("NLU-900", []byte(data)); err == nil || errors.Is(err, errOther) {
				t.Errorf("accepted: %v", err)
			}
		})
	}
}
