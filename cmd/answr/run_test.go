package main

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/fonoster/answr/compiler"
	"github.com/fonoster/answr/internal/cli"
	"github.com/fonoster/answr/internal/jsonpatch"
	"github.com/fonoster/answr/internal/nlutest"
	"github.com/fonoster/answr/spec"
)

const dentalRules = "../../examples/dental/fake-tools.json"

var confidence = regexp.MustCompile(`\b[01]\.\d\d\b`)

func TestRun(t *testing.T) {
	embedder := nlutest.Embedder(t)
	open := func() (cli.Model, error) { return testModel{embedder}, nil }
	unused := func() (cli.Model, error) { return nil, errors.New("the model was opened") }
	bundle := pack(t, open)

	for _, c := range []struct {
		name, typed, out, err string
	}{
		{
			name:  "a call",
			typed: "I want a checkup on Friday at nine\nbye\n",
			out: "Agent: Thanks for calling Bright Smile Dental. How can I help you?\n" +
				"You: Agent: Sorry, that time is taken. The closest I have is Friday at ten thirty. Would that work?\n" +
				"You: Agent: Thanks for calling. Have a great day!\n",
			err: "  heard: book_visit #, service=checkup, time=09:00, weekday=friday\n" +
				`  check_availability {"day":"friday","time":"09:00"} -> taken {"offer_day":"friday","offer_time":"10:30"}` + "\n" +
				"  heard: goodbye #\n",
		},
		{
			name:  "the input ends in the middle, with no line break",
			typed: "\nI'd like to book a cleaning",
			out: "Agent: Thanks for calling Bright Smile Dental. How can I help you?\n" +
				"You: You: Agent: What day works for you?\n" +
				"You: \n",
			err: "  heard: book_visit #, service=cleaning\n",
		},
		{
			name:  "off the map",
			typed: "can I bring my parrot?\nI'd like to book a cleaning\n",
			out: "Agent: Thanks for calling Bright Smile Dental. How can I help you?\n" +
				"You: Agent: Sorry, I didn't catch that. How can I help you?\n" +
				"You: Agent: What day works for you?\n" +
				"You: \n",
			err: "  heard: off_map #\n" +
				"  heard: book_visit #, service=cleaning\n",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := runTyping(t, c.typed, open, "run", bundle, "--tools", dentalRules)
			got.err = confidence.ReplaceAllString(got.err, "#")
			if want := (result{0, c.out, c.err}); got != want {
				t.Errorf("got %+v\nwant %+v", got, want)
			}
		})
	}

	t.Run("a bundle in a directory, and a handoff", func(t *testing.T) {
		dir := unpack(t, bundle, jsonpatch.Patch{
			Op: "replace", Path: "/completed/on/deny", Value: map[string]any{"then": "handoff"},
		})
		got := runTyping(t, "I'd like to book a cleaning\nnever mind, forget it\nno\nbye\n", open, "run", dir, "--tools", dentalRules)
		if got.code != 0 || !strings.HasSuffix(got.out, "Is there anything else I can help you with?\nYou: ") ||
			!strings.HasSuffix(got.err, "\n  handed off to a person\n") {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("a tool that fails", func(t *testing.T) {
		rules := filepath.Join(t.TempDir(), "rules.json")
		write(t, rules, []byte(`[{"tool": "check_availability", "status": 500}]`))
		got := runTyping(t, "I want a checkup on Friday at nine\nbye\n", open, "run", bundle, "--tools", rules)
		if got.code != 0 || !strings.Contains(got.err, `-> error: tool "check_availability": HTTP 500`) ||
			!strings.Contains(got.out, "Agent: Sorry, I can't reach our system right now.") {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("before the call", func(t *testing.T) {
		rules := func(text string) string {
			path := filepath.Join(t.TempDir(), "fake-tools.json")
			write(t, path, []byte(text))
			return path
		}
		for _, c := range []struct {
			args []string
			want string
		}{
			{[]string{bundle}, "this agent has tools. Say what they answer with --tools <file>\n"},
			{[]string{bundle, "--tools", rules(`[{"tool": "chek_availability", "outcome": "open"}]`)},
				`fake-tools.json: the agent has no tool "chek_availability"` + "\n"},
			{[]string{bundle, "--tools", rules(`[{"tool": "check_availability", "outcome": "opne"}]`)},
				`fake-tools.json: the tool "check_availability" has no outcome "opne"` + "\n"},
			{[]string{bundle, "--tools", rules(`{}`)}, "fake-tools.json: "},
			{[]string{"nothing.answr", "--tools", dentalRules}, "nothing.answr"},
			{[]string{dentalRules, "--tools", dentalRules}, "fake-tools.json: "},
			{[]string{bundle, "--tools", dentalRules}, "the model was opened"},
		} {
			wantFailure(t, run(t, unused, append([]string{"run"}, c.args...)...), c.want)
		}
	})

	t.Run("misuse", func(t *testing.T) {
		for want, args := range map[string][]string{
			"-fast":                       {"run", bundle, "-fast"},
			"run takes one bundle, not 0": {"run", "--tools", dentalRules},
			"run takes one bundle, not 2": {"run", bundle, bundle},
		} {
			got := run(t, unused, args...)
			reason, usage, _ := strings.Cut(got.err, "\n\n")
			if got.code != 2 || got.out != "" || !strings.Contains(reason, want) || usage != runUsage {
				t.Errorf("%v: got %+v", args, got)
			}
		}
		if got := run(t, unused, "run", "-h"); got != (result{0, runUsage, ""}) {
			t.Errorf("-h: got %+v", got)
		}
	})
}

func TestModelRun(t *testing.T) {
	if os.Getenv("ANSWR_MODEL_TESTS") != "1" {
		t.Skip("set ANSWR_MODEL_TESTS=1 to run it with the real model")
	}
	path := filepath.Join(t.TempDir(), "dental.answr")
	if got := run(t, cli.OpenModel, "retrain", "../../examples/dental", "-o", path); got.code != 0 {
		t.Fatalf("got %+v", got)
	}
	got := runTyping(t, strings.Join([]string{
		"Hi, I'd like to book a cleaning", "Tuesday at ten", "Ana Perez", "yes please", "no that's all, thanks",
	}, "\n"), cli.OpenModel, "run", unpack(t, path), "--tools", dentalRules)
	want := "Agent: Thanks for calling Bright Smile Dental. How can I help you?\n" +
		"You: Agent: What day works for you?\n" +
		"You: Agent: Good news, ten is open. What's your first and last name?\n" +
		"You: Agent: So that's a cleaning on Tuesday at ten. Shall I book it?\n" +
		"You: Agent: You're all set for Tuesday at ten. If you're new here, please come ten minutes early to fill in a form. " +
		"Is there anything else I can help you with?\n" +
		"You: Agent: Thanks for calling. Have a great day!\n"
	if got.code != 0 || got.out != want {
		t.Errorf("got %+v\nwant %s", got, want)
	}
}

// TestModelWhoseVisit cancels after the caller gave their own name. The visit of somebody else must never be looked up with it.
func TestModelWhoseVisit(t *testing.T) {
	if os.Getenv("ANSWR_MODEL_TESTS") != "1" {
		t.Skip("set ANSWR_MODEL_TESTS=1 to run it with the real model")
	}
	lookup := regexp.MustCompile(`(?m)^ *find_\w+ \{"name":"([^"]*)"\}`)
	for _, agent := range []struct {
		name, hello string
		calls       map[string][]string // the name that is looked up, and what the caller says
	}{
		{"dental", "Hi, this is Mia Baker", map[string][]string{
			"Mia Baker":   {"I want to cancel my visit"}, // so the name was kept
			"Maria Lopez": {"cancel the visit of Maria Lopez", "cancel Maria's visit\nLopez"},
			"John Carter": {"cancel my husband's visit\nJohn Carter"},
		}},
		{"hotel", "Hola, soy Elena Duarte", map[string][]string{
			"Elena Duarte":  {"quiero cancelar mi reservación"},
			"Lucía Herrera": {"quiero cancelar la reservación de Lucía Herrera", "quiero cancelar la reservación de Lucía\nHerrera"},
			"Tomás Aguirre": {"quiero cancelar la reservación de mi esposo\nTomás Aguirre"},
		}},
	} {
		dir := filepath.Join(repo, "examples", agent.name)
		path := filepath.Join(t.TempDir(), agent.name+".answr")
		if got := run(t, cli.OpenModel, "retrain", dir, "-o", path); got.code != 0 {
			t.Fatalf("got %+v", got)
		}
		for want, calls := range agent.calls {
			for _, says := range calls {
				t.Run(agent.name+"/"+says, func(t *testing.T) {
					got := runTyping(t, agent.hello+"\n"+says, cli.OpenModel, "run", path, "--tools", filepath.Join(dir, "fake-tools.json"))
					var names []string
					for _, m := range lookup.FindAllStringSubmatch(got.err, -1) {
						names = append(names, m[1])
					}
					if got.code != 0 || !slices.Equal(names, []string{want}) {
						t.Errorf("looked up %q, want %q\n%s%s", names, want, got.out, got.err)
					}
				})
			}
		}
	}
}

// oneWording makes the agent say each line in the same words in every call.
var oneWording = jsonpatch.Patch{Op: "replace", Path: "/policy/variety", Value: 0}

// pack is the bundle of the dental agent with the phrasings of nlutest.
func pack(t *testing.T, open func() (cli.Model, error)) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "dental.answr")
	if got := run(t, open, "retrain", source(t), "-o", path); got.code != 0 {
		t.Fatalf("got %+v", got)
	}
	return path
}

// unpack is a directory with the files of a bundle, whose graph has one wording for each line, and some changes.
func unpack(t *testing.T, path string, changes ...jsonpatch.Patch) string {
	t.Helper()
	return unpackWith(t, path, nil, changes...)
}

// unpackLive is unpack for a bundle that asks for a live LLM, unless llm is "".
func unpackLive(t *testing.T, path, llm string, changes ...jsonpatch.Patch) string {
	t.Helper()
	live := fmt.Appendf(nil, `{"llm": %q, "systemPrompt": "You are a clinic."}`, llm)
	return unpackWith(t, path, map[string][]byte{compiler.LivePath: live}, changes...)
}

// unpackWith adds files to the bundle.
func unpackWith(t *testing.T, path string, more map[string][]byte, changes ...jsonpatch.Patch) string {
	t.Helper()
	_, b := readBundle(t, path)
	graph, err := os.ReadFile(filepath.Join(repo, "examples/dental/graph.json"))
	if err != nil {
		t.Fatal(err)
	}
	if graph, err = jsonpatch.Apply(graph, append([]jsonpatch.Patch{oneWording}, changes...)...); err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{compiler.GraphPath: graph, compiler.ExamplesPath: b.Examples, "nlu/head.safetensors": b.Head}
	maps.Copy(files, more)
	data, err := spec.WriteBundle(files, b.Manifest.NLU.Model)
	if err != nil {
		t.Fatal(err)
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.CopyFS(dir, archive); err != nil {
		t.Fatal(err)
	}
	return dir
}
