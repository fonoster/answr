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
			got := runTyping(t, c.typed, open, "run", bundle, dentalAgent)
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
		got := runTyping(t, "I'd like to book a cleaning\nnever mind, forget it\nno\nbye\n", open, "run", dir, dentalAgent)
		if got.code != 0 || !strings.HasSuffix(got.out, "Is there anything else I can help you with?\nYou: ") ||
			!strings.HasSuffix(got.err, "\n  handed off to a person\n") {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("a tool that fails", func(t *testing.T) {
		const friday = `"parameters": {"day": "friday", "time": "09:00"}, "result": {"outcome": `
		agent := changed(t, friday+`"taken", "fields": {"offer_day": "friday", "offer_time": "10:30"}}`, friday+`"error"}`)
		got := runTyping(t, "I want a checkup on Friday at nine\nbye\n", open, "run", bundle, agent)
		if got.code != 0 || !strings.Contains(got.err, `-> error: tool "check_availability": the client says that it failed`) ||
			!strings.Contains(got.out, "Agent: Sorry, I can't reach our system right now.") {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("before the call", func(t *testing.T) {
		const first = `{"tool": "check_availability", "result": {"outcome": "open"}}`
		for _, c := range []struct {
			args []string
			want string
		}{
			{[]string{bundle}, "this agent has tools. Name its agent file too: what they answer is in its evals.toolResults\n"},
			{[]string{bundle, changed(t, first, strings.Replace(first, "check", "chek", 1))},
				`agent.yaml: evals.toolResults, number 8: the agent has no tool "chek_availability"` + "\n"},
			{[]string{bundle, changed(t, first, strings.Replace(first, "open", "opne", 1))},
				`agent.yaml: evals.toolResults, number 8: tool "check_availability": no outcome fits the result` + "\n"},
			{[]string{bundle, changed(t, "name: Bright Smile Dental", "name: Another Clinic")}, `agent.yaml is for the agent "Another Clinic"`},
			{[]string{bundle, "nothing.yaml"}, "nothing.yaml"},
			{[]string{"nothing.answr", dentalAgent}, "nothing.answr"},
			{[]string{dentalAgent, dentalAgent}, "agent.yaml: "},
			{[]string{bundle, dentalAgent}, "the model was opened"},
		} {
			wantFailure(t, run(t, unused, append([]string{"run"}, c.args...)...), c.want)
		}
	})

	t.Run("misuse", func(t *testing.T) {
		for want, args := range map[string][]string{
			"-fast": {"run", bundle, "-fast"},
			"run takes one bundle and its agent file, not 0": {"run"},
			"run takes one bundle and its agent file, not 3": {"run", bundle, dentalAgent, dentalAgent},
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
	path := modelBundle(t, "dental")
	got := runTyping(t, strings.Join([]string{
		"Hi, I'd like to book a cleaning", "Tuesday at ten", "Ana Perez", "yes please", "no that's all, thanks",
	}, "\n"), cli.OpenModel, "run", unpack(t, path), dentalAgent)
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
		path := modelBundle(t, agent.name)
		for want, calls := range agent.calls {
			for _, says := range calls {
				t.Run(agent.name+"/"+says, func(t *testing.T) {
					got := runTyping(t, agent.hello+"\n"+says, cli.OpenModel, "run", path, filepath.Join(dir, "agent.yaml"))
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
