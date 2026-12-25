package main

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fonoster/answr/internal/cli"
	"github.com/fonoster/answr/internal/nlutest"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/fake"
	"github.com/fonoster/answr/providers/openai"
	"github.com/fonoster/answr/spec"
)

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// compiling is an agent file next to a fake LLM that answers as the recorded one did.
type compiling struct {
	llm   *fake.Providers
	draft string // the graph
	open  func() (cli.Model, error)
	out   string // the bundle
	run   func(args ...string) result
}

func compileAgent(t *testing.T, source []byte) compiling {
	t.Helper()
	embedder := nlutest.Embedder(t)
	open := func() (cli.Model, error) { return testModel{embedder}, nil }
	p, err := fake.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	var draft struct {
		Answer jsontext.Value `json:"answer"`
	}
	if err := json.Unmarshal(readFile(t, "../../examples/dental/recorded/draft.json"), &draft); err != nil {
		t.Fatal(err)
	}
	var known map[string]struct {
		Train []string `json:"train"`
	}
	if err := json.Unmarshal(nlutest.Examples(t), &known); err != nil {
		t.Fatal(err)
	}
	said := map[string][]string{}
	for intent, p := range known {
		said[intent] = p.Train
	}
	phrasings, err := json.Marshal(said)
	if err != nil {
		t.Fatal(err)
	}
	script := []fake.Reply{{Content: "Here it is:\n```json\n" + string(draft.Answer) + "\n```"}}
	for range 8 {
		script = append(script, fake.Reply{Content: string(phrasings)}) // the compiler takes the intents that it asked for
	}
	p.LLM.Set(fake.Behavior[fake.Reply]{Script: script})

	dir := t.TempDir()
	agent, out := filepath.Join(dir, "agent.yaml"), filepath.Join(dir, "dental.answr")
	write(t, agent, source)
	run := func(args ...string) result {
		var stdout, stderr strings.Builder
		c := command{out: &stdout, err: &stderr, open: open}
		c.llm = func(name string) (providers.LLM, error) {
			return openai.New(openai.Config{Provider: "fake", Model: name, BaseURL: p.LLM.URL() + "/v1"})
		}
		code := c.run(t.Context(), append([]string{"compile", agent, "-o", out}, args...))
		return result{code, stdout.String(), stderr.String()}
	}
	return compiling{p, string(draft.Answer), open, out, run}
}

func TestCMP005_Compile(t *testing.T) {
	c := compileAgent(t, readFile(t, dentalAgent))
	p, out, compile := c.llm, c.out, c.run
	if got := compile(); got.code != 1 || !strings.Contains(got.err, "--paid") || len(p.LLM.Requests()) != 0 {
		t.Errorf("without --paid: got %+v and %d requests", got, len(p.LLM.Requests()))
	}
	got := compile("--paid")
	if got.code != 0 || !strings.HasPrefix(got.err, "asked anthropic/claude-opus-5-6 9 times: ") || !strings.HasPrefix(got.out, out+": 34 intents, 170 phrasings, ") {
		t.Fatalf("got %+v", got)
	}
	_, b := readBundle(t, out)
	if b.Live == nil || b.Live.LLM != "groq/openai/gpt-oss-20b" || !strings.Contains(b.Live.SystemPrompt, "Bright Smile") {
		t.Errorf("live.json: got %+v", b.Live)
	}
	if want := (spec.Speech{STT: "deepgram/flux-general-en-v1.5", Voice: "deepgram/aura-2-thalia-en"}); b.Speech == nil || *b.Speech != want {
		t.Errorf("speech.json: got %+v", b.Speech)
	}
	// A real user would now talk to it: its 21 scripted calls pass.
	if got := run(t, c.open, "eval", out, dentalAgent, "--tools", dentalRules); got.code != 0 ||
		!strings.Contains(got.out, "21 of 21 passed") {
		t.Errorf("got %+v", got)
	}
	if again := compile(); again.code != 0 || again.err != "" || again.out != got.out || len(p.LLM.Requests()) != 9 {
		t.Errorf("the second time: got %+v and %d requests", again, len(p.LLM.Requests()))
	}
	if other := compile("--llm", "test/other"); other.code != 1 || !strings.Contains(other.err, "has changed since") {
		t.Errorf("another LLM: got %+v", other)
	}

	// An LLM that never answers right leaves the bundle that is there alone, and so does one that fails.
	before := readFile(t, out)
	broken := strings.Replace(c.draft, `"common.give_up"`, `"common.gave_up"`, 1)
	p.LLM.Set(fake.Behavior[fake.Reply]{Script: slices.Repeat([]fake.Reply{{Content: broken}}, 5)})
	got = compile("--paid", "--llm", "test/bad")
	if got.code != 1 || got.out != "" || !strings.Contains(got.err, `still wrong after 4 repairs`) || !strings.Contains(got.err, `there is no line "common.give_up"`) {
		t.Errorf("an LLM that is always wrong: got %+v", got)
	}
	p.LLM.Set(fake.Behavior[fake.Reply]{Script: []fake.Reply{{Content: broken, Stop: fake.StopLength}}})
	if got = compile("--paid", "--llm", "test/short"); got.code != 1 || got.out != "" || !strings.Contains(got.err, "ran out of tokens") {
		t.Errorf("an answer that is cut: got %+v", got)
	}
	if !bytes.Equal(before, readFile(t, out)) {
		t.Error("the bundle was replaced")
	}
}

func TestCompileMisuse(t *testing.T) {
	for _, args := range [][]string{{}, {"agent.yaml"}, {"-o", "x"}, {"a.yaml", "b.yaml", "-o", "x"}, {"--fast", "a.yaml", "-o", "x"}} {
		if got := run(t, nil, append([]string{"compile"}, args...)...); got.code != 2 || !strings.Contains(got.err, "Usage: answr compile") {
			t.Errorf("%q: got %+v", args, got)
		}
	}
}

// The recorded answers make a bundle that passes the scripted calls, with the real model.
func TestModelCompile(t *testing.T) {
	if os.Getenv("ANSWR_MODEL_TESTS") != "1" {
		t.Skip("set ANSWR_MODEL_TESTS=1 to run it with the real model")
	}
	agents, err := filepath.Glob("../../examples/*/recorded")
	if err != nil || len(agents) == 0 {
		t.Fatalf("no agents: %v", err)
	}
	for _, recorded := range agents {
		dir := filepath.Dir(recorded)
		t.Run(filepath.Base(dir), func(t *testing.T) {
			agent, out := filepath.Join(dir, "agent.yaml"), filepath.Join(t.TempDir(), "agent.answr")
			if got := run(t, cli.OpenModel, "compile", agent, "-o", out); got.code != 0 {
				t.Fatalf("got %+v", got)
			}
			if got := run(t, cli.OpenModel, "eval", out, agent, "--tools", filepath.Join(dir, "fake-tools.json")); got.code != 0 {
				t.Errorf("got %+v", got)
			}
		})
	}
}
