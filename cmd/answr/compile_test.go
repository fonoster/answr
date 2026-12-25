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
)

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestCMP005_Compile(t *testing.T) {
	embedder := nlutest.Embedder(t)
	p, err := fake.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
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
	write(t, agent, readFile(t, dentalAgent))
	compile := func(args ...string) result {
		var stdout, stderr strings.Builder
		c := command{out: &stdout, err: &stderr, open: func() (cli.Model, error) { return testModel{embedder}, nil }}
		c.llm = func(name string) (providers.LLM, error) {
			return openai.New(openai.Config{Provider: "fake", Model: name, BaseURL: p.LLM.URL() + "/v1"})
		}
		code := c.run(t.Context(), append([]string{"compile", agent, "-o", out}, args...))
		return result{code, stdout.String(), stderr.String()}
	}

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
	// A real user would now talk to it: its 21 scripted calls pass.
	if got := run(t, func() (cli.Model, error) { return testModel{embedder}, nil }, "eval", out, dentalAgent, "--tools", dentalRules); got.code != 0 ||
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
	broken := strings.Replace(string(draft.Answer), `"common.give_up"`, `"common.gave_up"`, 1)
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
