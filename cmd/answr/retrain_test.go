package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/fonoster/answr/compiler"
	"github.com/fonoster/answr/internal/cli"
	"github.com/fonoster/answr/internal/nlutest"
	"github.com/fonoster/answr/nlu"
	"github.com/fonoster/answr/spec"
)

type testModel struct{ *nlu.Memory }

func (testModel) Close() error { return nil }

// seconds are how long a run took, in its summary.
var seconds = regexp.MustCompile(`, \d+ s\)`)

type result struct {
	code     int
	out, err string
}

func run(t *testing.T, open func() (cli.Model, error), args ...string) result {
	t.Helper()
	return runTyping(t, "", open, args...)
}

// runTyping is run with something on stdin.
func runTyping(t *testing.T, typed string, open func() (cli.Model, error), args ...string) result {
	t.Helper()
	var out, errOut bytes.Buffer
	code := command{in: strings.NewReader(typed), out: &out, err: &errOut, open: open}.run(t.Context(), args)
	return result{code, out.String(), errOut.String()}
}

// source is the dental agent with the phrasings of nlutest.
func source(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	graph, err := os.ReadFile("../../examples/dental/graph.json")
	if err != nil {
		t.Fatal(err)
	}
	graph = bytes.Replace(graph, []byte(`"variety": 0.7`), []byte(`"variety": 0`), 1) // as oneWording, and it keeps the line breaks
	write(t, filepath.Join(dir, compiler.GraphPath), graph)
	write(t, filepath.Join(dir, compiler.ExamplesPath), nlutest.Examples(t))
	return dir
}

func write(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func readBundle(t *testing.T, path string) ([]byte, *spec.Bundle) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := spec.ReadBundle(data)
	if err != nil {
		t.Fatal(err)
	}
	return data, b
}

func TestRetrain(t *testing.T) {
	embedder := nlutest.Embedder(t)
	open := func() (cli.Model, error) { return testModel{embedder}, nil }
	dir := source(t)
	write(t, filepath.Join(dir, "agent.yaml"), []byte("not: an agent"))
	path := filepath.Join(t.TempDir(), "dental.answr")

	got := run(t, open, "retrain", dir, "-o", path)
	if got.code != 0 || got.err != "" {
		t.Fatalf("got %+v", got)
	}
	data, b := readBundle(t, path)
	const summary = ` is ready (0.7 MB, * s)

  Understands   34 intents, from 170 phrases
                5 more for what it should not act on
  Does          5 tasks, with 6 tools
  Says          107 lines, in 591 wordings
`
	if want := path + summary; seconds.ReplaceAllString(got.out, ", * s)") != want {
		t.Errorf("got %q, want %q", got.out, want)
	}

	head, err := nlu.ReadHead(b.Head)
	if err != nil {
		t.Fatal(err)
	}
	matcher, err := nlu.NewMatcher(head, embedder)
	if err != nil {
		t.Fatal(err)
	}
	// The first is recorded as goodbye too, but under the confidence that the graph asks for.
	for text, want := range map[string]string{"I think that's everything for today.": spec.OffMap, "Bye!": "goodbye"} {
		if m, err := matcher.Match(t.Context(), text); err != nil || m.Intent != want || m.Confidence < 0.85 {
			t.Errorf("%q: got %+v and %v, want %s", text, m, err, want)
		}
	}
	if _, err := matcher.Match(t.Context(), "a sentence nobody recorded"); err == nil {
		t.Error("the embedder guessed")
	}

	for _, args := range [][]string{{"-o", path, dir}, {"--o", path, dir}, {dir, "--o=" + path}} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if got := run(t, open, append([]string{"retrain"}, args...)...); got.code != 0 {
			t.Fatalf("%v: got %+v", args, got)
		}
		if again, _ := readBundle(t, path); !bytes.Equal(again, data) {
			t.Errorf("%v: the bytes differ", args)
		}
	}

	live := filepath.Join(dir, compiler.LivePath)
	write(t, live, []byte(`{"llm": "groq/openai/gpt-oss-20b", "systemPrompt": "Be brief."}`))
	if got := run(t, open, "retrain", dir, "-o", path); got.code != 0 {
		t.Fatalf("got %+v", got)
	}
	if _, b := readBundle(t, path); b.Live == nil || *b.Live != (spec.Live{LLM: "groq/openai/gpt-oss-20b", SystemPrompt: "Be brief."}) {
		t.Errorf("got %+v", b.Live)
	}
	if err := os.Remove(live); err != nil {
		t.Fatal(err)
	}
	speech := filepath.Join(dir, compiler.SpeechPath)
	write(t, speech, []byte(`{"stt": "deepgram/flux-general-en-v1.5", "voice": "deepgram/aura-2-thalia-en"}`))
	if got := run(t, open, "retrain", dir, "-o", path); got.code != 0 {
		t.Fatalf("got %+v", got)
	}
	if _, b := readBundle(t, path); b.Speech == nil || b.Speech.Voice != "deepgram/aura-2-thalia-en" {
		t.Errorf("got %+v", b.Speech)
	}
	if err := os.Remove(speech); err != nil {
		t.Fatal(err)
	}
	if got := run(t, open, "retrain", dir, "-o", path); got.code != 0 {
		t.Fatalf("got %+v", got)
	}
	if again, b := readBundle(t, path); !bytes.Equal(again, data) || b.Live != nil || len(b.Manifest.Files) != 3 {
		t.Errorf("without a live.json the bundle has %v", b.Manifest.Files)
	}
}

func TestRetrainMisuse(t *testing.T) {
	open := func() (cli.Model, error) { return nil, errors.New("the model was opened") }
	for _, c := range []struct {
		args          []string
		reason, usage string
	}{
		{nil, "a command is needed", usage},
		{[]string{"train"}, `unknown command "train"`, usage},
		{[]string{"retrain", "agent"}, "-o is needed", retrainUsage},
		{[]string{"retrain", "-o", "x"}, "one directory, not 0", retrainUsage},
		{[]string{"retrain", "a", "b", "-o", "x"}, "one directory, not 2", retrainUsage},
		{[]string{"retrain", "a", "-o", "x", "-fast"}, "-fast", retrainUsage},
	} {
		got := run(t, open, c.args...)
		reason, usage, _ := strings.Cut(got.err, "\n\n")
		if got.code != 2 || got.out != "" || !strings.Contains(reason, c.reason) || usage != c.usage {
			t.Errorf("%v: got %+v", c.args, got)
		}
	}
	for want, args := range map[string][]string{usage: {"-h"}, retrainUsage: {"retrain", "-h"}} {
		if got := run(t, open, args...); got != (result{0, want, ""}) {
			t.Errorf("%v: got %+v", args, got)
		}
	}
}

func TestRetrainFails(t *testing.T) {
	embedder := nlutest.Embedder(t)
	works := func() (cli.Model, error) { return testModel{embedder}, nil }
	unused := func() (cli.Model, error) { return nil, errors.New("the model was opened") }
	longIntent := strings.Repeat("i", 100)
	replace := func(path, from, to string) func(t *testing.T, dir string) {
		return func(t *testing.T, dir string) {
			path := filepath.Join(dir, path)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(data, []byte(from)) {
				t.Fatalf("no %s", from)
			}
			write(t, path, bytes.Replace(data, []byte(from), []byte(to), 1))
		}
	}
	for _, c := range []struct {
		name   string
		change func(t *testing.T, dir string)
		open   func() (cli.Model, error)
		want   string
	}{
		{"no graph", func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, compiler.GraphPath)); err != nil {
				t.Fatal(err)
			}
		}, unused, "graph.json"},
		{"a graph with a problem", replace(compiler.GraphPath, `"answr"`, `"answer"`), unused, "graph.json: "},
		{"bad phrasings", replace(compiler.ExamplesPath, `"train"`, `"trains"`), unused, "nlu/examples.json: "},
		{"an intent with no phrasings", replace(compiler.ExamplesPath, `"hours"`, `"jokes"`), unused,
			`nlu/examples.json: no phrasings for the intent "hours"`},
		{"phrasings of an intent the graph lacks", replace(compiler.ExamplesPath, `{`,
			`{"jokes": {"train": ["tell me a joke"], "check": []}, `), unused,
			`nlu/examples.json: the intent "jokes" isn't in graph.json`},
		{"a long intent with no phrasings", replace(compiler.GraphPath, `"intents": {`,
			`"intents": {"`+longIntent+`": {"kind": "control", "description": "x"}, `), unused,
			`nlu/examples.json: no phrasings for the intent "` + longIntent[:80] + `…"`},
		{"phrasings of a long intent the graph lacks", replace(compiler.ExamplesPath, `{`,
			`{"`+longIntent+`": {"train": ["tell me a joke"], "check": []}, `), unused,
			`nlu/examples.json: the intent "` + longIntent[:80] + `…" isn't in graph.json`},
		{"a graph over the limit", replace(compiler.GraphPath, `{`, `{`+strings.Repeat(" ", 4<<20)), unused,
			"graph.json is over the limit of 4 MiB"},
		{"phrasings over the limit", replace(compiler.ExamplesPath, `{`, `{`+strings.Repeat(" ", 4<<20)), unused,
			"nlu/examples.json is over the limit of 4 MiB"},
		{"a bad live.json", func(t *testing.T, dir string) {
			write(t, filepath.Join(dir, compiler.LivePath), []byte(`{"llm": "gpt-oss-20b", "systemPrompt": "Be brief."}`))
		}, unused, "live.json: /llm"},
		{"a live.json over the limit", func(t *testing.T, dir string) {
			write(t, filepath.Join(dir, compiler.LivePath), bytes.Repeat([]byte(" "), 4<<20+1))
		}, unused, "live.json is over the limit of 4 MiB"},
		{"no model", nil, func() (cli.Model, error) { return nil, errors.New("the matching model isn't there") },
			"the matching model isn't there"},
		{"training fails", replace(compiler.ExamplesPath, "invented phrasing 1 of hours", "are you open late"), works, "are you open late"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := source(t)
			if c.change != nil {
				c.change(t, dir)
			}
			out := filepath.Join(t.TempDir(), "dental.answr")
			write(t, out, []byte("the old one"))
			wantFailure(t, run(t, c.open, "retrain", dir, "-o", out), c.want)
			if data, err := os.ReadFile(out); err != nil || string(data) != "the old one" {
				t.Errorf("the old file has %d bytes now, and the error %v", len(data), err)
			}
			wantAlone(t, out)
		})
	}
	t.Run("it can't replace the file", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "dental.answr")
		if err := os.Mkdir(out, 0o755); err != nil {
			t.Fatal(err)
		}
		wantFailure(t, run(t, works, "retrain", source(t), "-o", out), "dental.answr")
		wantAlone(t, out)
	})
}

func wantFailure(t *testing.T, got result, reason string) {
	t.Helper()
	if got.code != 1 || got.out != "" || !strings.HasPrefix(got.err, "answr: ") || !strings.Contains(got.err, reason) {
		t.Errorf("got %+v, want %q", got, reason)
	}
}

// wantAlone checks that nothing is left next to a file.
func wantAlone(t *testing.T, path string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("got %v", entries)
	}
}

func TestModelRetrain(t *testing.T) {
	if os.Getenv("ANSWR_MODEL_TESTS") != "1" {
		t.Skip("set ANSWR_MODEL_TESTS=1 to run it with the real model")
	}
	out := filepath.Join(t.TempDir(), "dental.answr")
	got := run(t, cli.OpenModel, "retrain", "../../examples/dental", "-o", out)
	if got.code != 0 || !strings.Contains(got.out, " 34 intents, from 1,672 phrases\n") || !strings.Contains(got.out, " 472 other phrases: ") {
		t.Fatalf("got %+v", got)
	}
	data, b := readBundle(t, out)
	if _, err := nlu.ReadHead(b.Head); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, readFile(t, modelBundle(t, "dental"))) {
		t.Error("the bytes differ the second time")
	}
}

// modelBundles are the bundles of examples with the real model. Training one takes most of a minute on a slow machine.
var modelBundles = map[string][]byte{}

// modelBundle is a copy of the bundle of an example with the real model, which is trained once for all tests.
func modelBundle(t *testing.T, example string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), filepath.Base(example)+".answr")
	if modelBundles[example] == nil {
		if got := run(t, cli.OpenModel, "retrain", filepath.Join(repo, "examples", example), "-o", path); got.code != 0 {
			t.Fatalf("got %+v", got)
		}
		modelBundles[example] = readFile(t, path)
	}
	write(t, path, modelBundles[example])
	return path
}
