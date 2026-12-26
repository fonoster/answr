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
	"github.com/fonoster/answr/providers/fake"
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
	llm    *fake.Providers
	draft  string // the graph
	open   func() (cli.Model, error)
	out    string // the bundle
	config string // the file with the keys
	voices *fakeVoices
	clips  string // the directory with the recordings
	run    func(args ...string) result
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
	for range 9 {
		script = append(script, fake.Reply{Content: string(phrasings)}) // the compiler takes the intents that it asked for
	}
	p.LLM.Set(fake.Behavior[fake.Reply]{Script: script})
	t.Setenv("ANSWR_TEST_KEY", serverKey)
	t.Setenv("ANSWR_TEST_DEEPGRAM", deepgramKey)
	t.Setenv("ANSWR_TEST_ELEVENLABS", elevenLabsKey)
	config := writeConfig(t, `agents: { none: none.answr }
providers:
  anthropic: { apiKey: "${ANSWR_TEST_KEY}" }
  openai: { apiKey: "${ANSWR_TEST_KEY}" }
  groq: { apiKey: "${ANSWR_TEST_KEY}" }
  deepgram: { apiKey: "${ANSWR_TEST_DEEPGRAM}" }
  elevenlabs: { apiKey: "${ANSWR_TEST_ELEVENLABS}" }
`)
	voices := startVoices(t)
	addresses := map[string]string{"anthropic": p.LLM.URL(), "openai": p.LLM.URL() + "/v1", "groq": p.LLM.URL() + "/v1",
		"deepgram": voices.url, "elevenlabs": voices.url}

	dir := t.TempDir()
	agent, out := filepath.Join(dir, "agent.yaml"), filepath.Join(dir, "dental.answr")
	write(t, agent, source)
	run := func(args ...string) result {
		var stdout, stderr strings.Builder
		c := command{out: &stdout, err: &stderr, open: open, addresses: addresses}
		code := c.run(t.Context(), append([]string{"compile", agent, "-o", out}, args...))
		for _, key := range []string{serverKey, deepgramKey, elevenLabsKey} {
			if strings.Contains(stdout.String()+stderr.String(), key) {
				t.Errorf("%q: the key is in the output:\n%s%s", args, stdout.String(), stderr.String())
			}
		}
		return result{code, stdout.String(), stderr.String()}
	}
	return compiling{p, string(draft.Answer), open, out, config, voices, filepath.Join(dir, "recorded", "clips"), run}
}

// paid asks the fake LLM as if it was a real one.
func (c compiling) paid(llm, limit string) result {
	return c.run("--llm", llm, "--paid", "--max-cost", limit, "--config", c.config)
}

// size is the size of the bundle, in the first line of the summary.
func size(r result) string {
	_, rest, _ := strings.Cut(r.out, "(")
	size, _, _ := strings.Cut(rest, ",")
	return size
}

func TestCMP005_Compile(t *testing.T) {
	c := compileAgent(t, readFile(t, dentalAgent))
	p, out, compile, paid := c.llm, c.out, c.run, c.paid
	const opus, astra = "anthropic/claude-opus-5-6", "openai/gpt-6.2-astra" // the first is the one of the agent file
	behaves := func(script ...fake.Reply) {
		p.LLM.Set(fake.Behavior[fake.Reply]{Script: script})
	}
	if got := compile(); got.code != 1 || !strings.Contains(got.err, "--paid") || len(p.LLM.Requests()) != 0 {
		t.Errorf("without --paid: got %+v and %d requests", got, len(p.LLM.Requests()))
	}
	if got := paid("openai/gpt-6.2", "5"); got.code != 1 || len(p.LLM.Requests()) != 0 ||
		!strings.Contains(got.err, "there is no price for openai/gpt-6.2,") {
		t.Errorf("without a price: got %+v and %d requests", got, len(p.LLM.Requests()))
	}
	if got := paid(opus, "1.28"); got.code != 1 || got.out != "" || len(p.LLM.Requests()) != 0 || !strings.Contains(got.err, "draft could cost up to $1.") {
		t.Errorf("the first request could go over the limit: got %+v and %d requests", got, len(p.LLM.Requests()))
	}
	got := compile("--paid", "--max-cost", "5", "--config", c.config)
	if got.code != 0 || !strings.HasPrefix(got.err, "asked anthropic/claude-opus-5-6 10 times: ") || !strings.Contains(got.err, "It cost at most $0.") || !strings.HasPrefix(got.out, out+" is ready (") ||
		!strings.Contains(got.out, "33 intents, from 132 phrases") || !strings.Contains(got.out, "LLM           10 questions, ") {
		t.Fatalf("got %+v", got)
	}
	_, b := readBundle(t, out)
	if b.Live == nil || b.Live.LLM != "groq/openai/gpt-oss-20b" || !strings.Contains(b.Live.SystemPrompt, "Bright Smile") {
		t.Errorf("live.json: got %+v", b.Live)
	}
	if want := (spec.Speech{STT: "deepgram/flux-general-en-v1.5", Voice: "deepgram/aura-2-thalia-en"}); b.Speech == nil || *b.Speech != want {
		t.Errorf("speech.json: got %+v", b.Speech)
	}
	// A real user would now talk to it: its scripted calls pass, but for the one whose way out isn't in the recorded answers yet.
	if got := run(t, c.open, "eval", out, dentalAgent, "--tools", dentalRules); !strings.Contains(got.out, "FAIL  nothing-to-change\n") ||
		!strings.Contains(got.out, "44 of 45 passed") {
		t.Errorf("got %+v", got)
	}
	for _, r := range p.LLM.Requests() {
		if r.Headers.Get("Authorization") != "Bearer "+serverKey {
			t.Errorf("a request with %q", r.Headers.Get("Authorization"))
		}
	}
	if again := compile(); again.code != 0 || again.err != "" || size(again) != size(got) || !strings.Contains(again.out, "LLM           saved answers") || len(p.LLM.Requests()) != 10 {
		t.Errorf("the second time: got %+v and %d requests", again, len(p.LLM.Requests()))
	}
	if other := compile("--llm", astra); other.code != 1 || !strings.Contains(other.err, "has changed since") {
		t.Errorf("another LLM: got %+v", other)
	}

	// An LLM that never answers right leaves the bundle that is there alone, and so does one that fails.
	before := readFile(t, out)
	broken := strings.Replace(c.draft, `"common.give_up"`, `"common.gave_up"`, 1)
	behaves(slices.Repeat([]fake.Reply{{Content: broken}}, 5)...)
	got = paid(astra, "50")
	if got.code != 1 || got.out != "" || !strings.Contains(got.err, `still wrong after 4 repairs`) || !strings.Contains(got.err, `there is no line "common.give_up"`) {
		t.Errorf("an LLM that is always wrong: got %+v", got)
	}
	if got = compile("--llm", astra); got.code != 1 || !strings.Contains(got.err, "draft.repair.4.json") || !strings.Contains(got.err, "--paid") {
		t.Errorf("all that is recorded is wrong: got %+v", got)
	}
	behaves(fake.Reply{Content: broken, Stop: fake.StopLength})
	if got = paid("groq/openai/gpt-oss-20b", "50"); got.code != 1 || got.out != "" || !strings.Contains(got.err, "ran out of tokens") ||
		!strings.Contains(got.err, "asked groq/openai/gpt-oss-20b 1 times: ") {
		t.Errorf("an answer that is cut: got %+v", got)
	}
	p.LLM.Set(fake.Behavior[fake.Reply]{RejectKey: true})
	if got = paid("groq/openai/gpt-oss-20b", "50"); got.code != 1 || !strings.Contains(got.err, "It cost at most $0.0000") || !strings.Contains(got.err, "auth") {
		t.Errorf("a wrong key: got %+v", got)
	}
	if !bytes.Equal(before, readFile(t, out)) {
		t.Error("the bundle was replaced")
	}
}

// What can be wrong before anything is asked.
func TestCMP022_NothingIsAskedForNothing(t *testing.T) {
	const url = "http://127.0.0.1:8099/check_availability"
	source := readFile(t, dentalAgent)
	login := bytes.Replace(source, []byte(url), []byte("http://ana:hush@127.0.0.1:8099/check_availability"), 1)
	if bytes.Equal(login, source) {
		t.Fatal("nothing to replace")
	}
	c := compileAgent(t, login)
	got := c.paid("openai/gpt-6.2-astra", "50")
	if got.code != 1 || len(c.llm.LLM.Requests()) != 0 || !strings.Contains(got.err, "/tools/0/http/url: a url can't have a user or a password") ||
		strings.Contains(got.err, "hush") {
		t.Errorf("a password in a url: got %+v and %d requests", got, len(c.llm.LLM.Requests()))
	}

	c = compileAgent(t, source)
	if err := os.Mkdir(filepath.Dir(c.clips), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, c.clips, []byte("a file, where the directory should be"))
	got = c.paid("openai/gpt-6.2-astra", "50")
	if got.code != 1 || len(c.llm.LLM.Requests()) != 0 || !strings.Contains(got.err, "couldn't be kept, so nothing was asked") {
		t.Errorf("nowhere to keep the recordings: got %+v and %d requests", got, len(c.llm.LLM.Requests()))
	}
}

// The scripted calls are played while compiling, the LLM mends what fails, and the bundle has it.
func TestCMP025_MendsWithTheScriptedCalls(t *testing.T) {
	source, _, _ := bytes.Cut(readFile(t, dentalAgent), []byte("\nevals:"))
	c := compileAgent(t, append(source, []byte(`
evals:
  scenarios:
  - ref: parrot
    conversation: [{ userInput: "can I bring my parrot?", expected: { text: { type: CONTAINS, response: pardon } } }]
  - ref: bye
    conversation: [{ userInput: bye, expected: {} }]
`)...))
	const opus = "anthropic/claude-opus-5-6"
	if got := c.paid(opus, "5"); got.code != 0 || strings.Contains(got.out, "scripted call") {
		t.Fatalf("without --tools: got %+v", got)
	}
	before := readFile(t, c.out)
	if got := c.run("--tools", dentalRules); got.code != 0 || !strings.Contains(got.out, "FAIL  parrot") ||
		!strings.Contains(got.out, "Calls         1 of 2 scripted calls passed\n") || !strings.Contains(got.err, "--paid") {
		t.Errorf("without --paid: got %+v", got)
	}
	if !bytes.Equal(before, readFile(t, c.out)) {
		t.Error("the bundle changed, and nothing was mended")
	}
	c.llm.LLM.Set(fake.Behavior[fake.Reply]{Script: []fake.Reply{
		{Content: `{"why": "It never says so.", "graph": {"lines": {"common.not_understood": {"text": "I beg your pardon?"}}}}`},
	}})
	got := c.run("--paid", "--max-cost", "5", "--config", c.config, "--tools", dentalRules)
	const passed = "Calls         2 of 2 scripted calls passed\n                1 before the LLM mended the agent\n"
	if got.code != 0 || !strings.Contains(got.out, passed) || strings.Contains(got.out, "FAIL") || !strings.HasPrefix(got.err, "asked "+opus+" 1 times: ") {
		t.Errorf("with --paid: got %+v", got)
	}
	if _, b := readBundle(t, c.out); b.Graph.Lines["common.not_understood"].Text != "I beg your pardon?" {
		t.Error("the bundle isn't the mended one")
	}
	if again := c.run("--tools", dentalRules); again.code != 0 || !strings.Contains(again.out, passed) || again.err != "" {
		t.Errorf("from what is recorded: got %+v", again)
	}
	requests := len(c.llm.LLM.Requests())
	if got := c.run("--tools", "none.json"); got.code != 1 || len(c.llm.LLM.Requests()) != requests {
		t.Errorf("no file: got %+v", got)
	}
}

func TestCompileMisuse(t *testing.T) {
	for _, args := range [][]string{{}, {"agent.yaml"}, {"-o", "x"}, {"a.yaml", "b.yaml", "-o", "x"}, {"--fast", "a.yaml", "-o", "x"},
		{"a.yaml", "-o", "x", "--paid"}, {"a.yaml", "-o", "x", "--paid", "--max-cost", "0"}, {"a.yaml", "-o", "x", "--paid", "--max-cost", "-1"},
		{"a.yaml", "-o", "x", "--paid", "--max-cost", "NaN"}, {"a.yaml", "-o", "x", "--paid", "--max-cost", "Inf"},
		{"a.yaml", "-o", "x", "--paid", "--max-cost", "$5"}, {"a.yaml", "-o", "x", "--max-cost", "5"}, {"a.yaml", "-o", "x", "--config", "c.yaml"}} {
		if got := run(t, nil, append([]string{"compile"}, args...)...); got.code != 2 || !strings.Contains(got.err, "Usage: answr compile") {
			t.Errorf("%q: got %+v", args, got)
		}
	}
}

// The key is found as serve finds it. No client here makes a request.
func TestCMP009_WhereTheKeyComesFrom(t *testing.T) {
	const model = "groq/openai/gpt-oss-20b"
	for _, name := range []string{"OPENAI_API_KEY", "GEMINI_API_KEY", "GROQ_API_KEY", "ANSWR_TEST_UNSET"} {
		t.Setenv(name, "")
	}
	t.Setenv("ANSWR_TEST_KEY", serverKey)
	file := func(providers string) string {
		return writeConfig(t, "agents: { none: none.answr }\napiKey: \"${ANSWR_TEST_UNSET}\"\nproviders: { "+providers+" }\n")
	}
	good, unset := file(`groq: { apiKey: "${ANSWR_TEST_KEY}" }`), file(`groq: { apiKey: "${ANSWR_TEST_UNSET}" }`)
	for _, c := range []struct{ name, here, config, variable, want string }{
		{"nothing", "", "", "", "agent.yaml wants " + model + ": set GROQ_API_KEY to use it"},
		{"the variable", "", "", serverKey, ""},
		{"answr.yaml", good, "", "", ""},
		{"--config", unset, good, "", ""},
		{"answr.yaml goes before the variable", unset, "", serverKey, "/providers/groq/apiKey: ${ANSWR_TEST_UNSET}: unset or empty"},
		{"a file without the provider", file(`openai: { apiKey: "${ANSWR_TEST_KEY}" }`), "", serverKey, `has no provider "groq". Add providers.groq with its apiKey`},
		{"a file that is wrong", file(`groq: { key: 1 }`), "", serverKey, "/providers/groq"},
		{"a --config that isn't there", good, "nowhere.yaml", serverKey, "nowhere.yaml"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			if c.here != "" {
				dir = filepath.Dir(c.here)
			}
			t.Chdir(dir)
			t.Setenv("GROQ_API_KEY", c.variable)
			llm, err := command{}.compilerLLM(c.config, "agent.yaml", model)
			switch {
			case c.want == "" && (err != nil || llm == nil):
				t.Errorf("got %v", err)
			case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), serverKey)):
				t.Errorf("got %v\nwant %s", err, c.want)
			}
		})
	}
}

func TestCMP012_TheKeyOfAnthropic(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("ANTHROPIC_API_KEY", "")
	const opus = "anthropic/claude-opus-5-6"
	if _, err := (command{}).compilerLLM("", "agent.yaml", opus); err == nil || err.Error() != "agent.yaml wants "+opus+": set ANTHROPIC_API_KEY to use it" {
		t.Errorf("without a key: got %v", err)
	}
	unset := writeConfig(t, "agents: { none: none.answr }\nproviders: { anthropic: { apiKey: \"${ANTHROPIC_API_KEY}\" } }\n")
	if _, err := (command{}).compilerLLM(unset, "agent.yaml", opus); err == nil || !strings.Contains(err.Error(), "/providers/anthropic/apiKey: ${ANTHROPIC_API_KEY}: unset or empty") {
		t.Errorf("a file with an unset key: got %v", err)
	}
	t.Setenv("ANTHROPIC_API_KEY", serverKey)
	for _, config := range []string{"", unset} {
		if llm, err := (command{}).compilerLLM(config, "agent.yaml", opus); err != nil || llm == nil {
			t.Errorf("with a key and %q: got %v", config, err)
		}
	}

	live := strings.Replace(string(readFile(t, filepath.Join(repo, "examples/dental/agent.yaml"))), "llm: groq/openai/gpt-oss-20b", "llm: "+opus, 1)
	write(t, "agent.yaml", []byte(live))
	if got := run(t, nil, "compile", "agent.yaml", "-o", "x.answr"); got.code != 1 || !strings.Contains(got.err, "/call/llm") ||
		!strings.Contains(got.err, "Anthropic only compiles: it can't answer during a call") {
		t.Errorf("as the live LLM: got %+v", got)
	}
}

// The recorded answers make a bundle that passes the scripted calls, with the real model.
// notRecorded are the scripted calls that need what the recorded answers of the LLM don't have: phrasings, or a way out after
// two noes. The files of the repo have them. A new recording, which is a paid run, should empty it.
var notRecorded = map[string][]string{"dental": {"nothing-to-change", "off-map", "take-the-first-opening"}}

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
			got := run(t, cli.OpenModel, "eval", out, agent, "--tools", filepath.Join(dir, "fake-tools.json"))
			var failed []string
			for line := range strings.Lines(got.out) {
				if name, ok := strings.CutPrefix(line, "FAIL  "); ok {
					failed = append(failed, strings.TrimSpace(name))
				}
			}
			if !strings.Contains(got.out, " passed") || !slices.Equal(failed, notRecorded[filepath.Base(dir)]) {
				t.Errorf("got %+v", got)
			}
		})
	}
}
