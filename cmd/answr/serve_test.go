package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/fonoster/answr/compiler"
	"github.com/fonoster/answr/evals"
	"github.com/fonoster/answr/internal/cli"
	"github.com/fonoster/answr/internal/jsonpatch"
	"github.com/fonoster/answr/internal/nlutest"
	"github.com/fonoster/answr/providers/fake"
	"github.com/fonoster/answr/spec"
)

const (
	serverKey  = "not-a-real-key"
	checkup    = "I want a checkup on Friday at nine"
	tenThirty  = "The closest I have is Friday at ten thirty."
	toolFailed = "Sorry, I can't reach our system right now."
	modeOn     = "llm: { enabled: true }\n"
	chatOff    = "llm: { enabled: false }\n"
	anyPort    = "listen: 127.0.0.1:0\n"
)

func TestServe(t *testing.T) {
	open, bundle := dentalBundle(t)
	t.Setenv("ANSWR_TEST_KEY", serverKey)

	t.Run("with a file", func(t *testing.T) {
		clinic := clinicTools(t)
		full := clinicTools(t, spec.EvalTool{Tool: "check_availability", Result: &spec.EvalResult{Outcome: "full"}})
		agent := unpack(t, bundle)
		s := startServe(t, serveCommand(open), "--config", writeConfig(t, anyPort+`
apiKey: "${ANSWR_TEST_KEY}"
agents: { front-desk: `+agent+`, billing: `+agent+` }
`))
		if got := s.send(t, request{messages: hello}); got.status != http.StatusUnauthorized {
			t.Errorf("without the key: got %+v", got)
		}

		call := &conversation{server: s, model: "front-desk", key: serverKey, tools: clinic}
		call.says(t, checkup, tenThirty)
		call.says(t, "yes please", "What's your first and last name?")
		call.says(t, "Ana Perez", "Shall I book it?")
		call.says(t, "yes", "Friday at ten thirty.")
		if want := []string{`{"day":"friday","name":"Ana Perez","service":"checkup","time":"10:30"}`}; !slices.Equal(clinic.got("book_visit"), want) {
			t.Errorf("booked %q", clinic.got("book_visit"))
		}
		second := &conversation{server: s, model: "billing", key: serverKey, session: "call-2", tools: full}
		second.says(t, checkup, "fully booked")
		third := &conversation{server: s, model: "billing", key: serverKey, session: "call-3"}
		third.says(t, checkup, toolFailed) // the app offers no tool

		if code := s.stop(); code != 0 || !strings.Contains(s.log.String(), `msg="stopped with 3 open calls"`) {
			t.Errorf("exit code %d: %s", code, s.log)
		}
		failed := `msg="a tool failed" agent=billing session=call-3 call=c1 reason="tool \"check_availability\": the client doesn't offer it in tools"`
		if log := s.log.String(); strings.Count(log, "a tool failed") != 2 || strings.Count(log, failed) != 2 { // the agent tries twice
			t.Errorf("got the log %s", log)
		}
		for _, hidden := range []string{serverKey, "checkup", "Ana"} {
			if strings.Contains(s.log.String(), hidden) {
				t.Errorf("the log has %q: %s", hidden, s.log)
			}
		}
	})

	t.Run("without a file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "front-desk")
		if err := os.Rename(unpack(t, bundle), path); err != nil {
			t.Fatal(err)
		}
		t.Chdir(filepath.Dir(writeConfig(t, "not: a server"))) // which isn't read
		var asked []string
		c := serveCommand(open)
		c.listen = func(network, address string) (net.Listener, error) {
			asked = append(asked, address)
			return net.Listen(network, "127.0.0.1:0")
		}
		s := startServe(t, c, path)
		if !slices.Equal(asked, []string{localAddress, localAddress}) {
			t.Errorf("it listens on %q", asked)
		}
		(&conversation{server: s, model: "front-desk", tools: clinicTools(t)}).says(t, checkup, tenThirty)
	})

}

func TestServeMistakes(t *testing.T) {
	_, bundle := dentalBundle(t)
	t.Setenv("ANSWR_TEST_KEY", serverKey)
	t.Setenv("ANSWR_TEST_LINES", serverKey+"\n\n")
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	busy := taken.Addr().String()
	_, busyPort, _ := net.SplitHostPort(busy)
	zone := unpack(t, bundle, jsonpatch.Patch{Op: "replace", Path: "/agent/timezone", Value: "America/Old_York"})
	notBundle := filepath.Join(repo, "examples/dental/agent.yaml")
	billing := func(path string) string { return "agents: { billing: " + path + " }\n" }
	good := billing(bundle)
	unset := func(place string) string {
		return "answr.yaml: " + place + ": the environment variable ANSWR_TEST_UNSET is unset or empty. " +
			"Set it, or write ${ANSWR_TEST_UNSET:-default} (unset_variable)\n"
	}

	for _, c := range []struct{ name, config, want string }{
		{"a mistake", "agent: {}\n", "answr.yaml: document: "},
		{"two mistakes", "listen: \"${ANSWR_TEST_UNSET}\"\nagents: { a: \"${ANSWR_TEST_UNSET}\" }\n", unset("/agents/a") + unset("/listen")},
		{"an empty key", good + "apiKey:\n", "answr.yaml: /apiKey: it's empty: "},
		{"an unset key", good + "apiKey: \"${ANSWR_TEST_UNSET}\"\n", "answr.yaml: /apiKey: ${ANSWR_TEST_UNSET}: unset or empty\n"},
		{"a key that nobody can send", good + "apiKey: \"${ANSWR_TEST_LINES}\"\n", "answr.yaml: /apiKey: the key has a line break inside"},
		{"an unset key for the records", good + "records: { url: \"https://example.com/\", key: \"${ANSWR_TEST_UNSET}\" }\n",
			"answr.yaml: /records/key: ${ANSWR_TEST_UNSET}: unset or empty\n"},
		{"records to another machine without TLS", good + "records: { url: \"http://example.com/?not-a-real-key\" }\n",
			"answr.yaml: /records/url: write an https address"},
		{"nothing to serve", good + chatOff, "answr.yaml: /llm: nothing would be available. Chat Completions are off, and no agent has a recognizer and a voice\n"},
		{"no key", good + "listen: 0.0.0.0:8080\n",
			"answr.yaml: /listen: other machines can reach 0.0.0.0:8080, so clients need a key. Add apiKey, or listen on 127.0.0.1:8080\n"},
		{"not a bundle", billing(notBundle), `agent "billing": ` + notBundle + ": "},
		{"the time zone of a bundle", billing(zone), `agent "billing": ` + zone + ": the time zone of the agent: "},
		{"no bundle", billing("nothing.answr"), `agent "billing": there is no bundle at the path that answr.yaml gives it` + "\n"},
		{"the key among the agents", "agents: { billing: " + bundle + ", apiKey: \"${ANSWR_TEST_KEY}\" }\n",
			`agent "apiKey": there is no bundle at the path that answr.yaml gives it` + "\n"},
		{"a taken address", good + "listen: " + busy + "\n", "listening on " + busy + ": another program uses port " + busyPort + ". Stop it first\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Chdir(filepath.Dir(writeConfig(t, c.config)))
			got := failServe(t, "serve")
			if got.code != 1 || got.out != "" || !strings.HasPrefix(got.err, "answr: ") || !strings.Contains(got.err, c.want) ||
				strings.Contains(got.err, serverKey) {
				t.Errorf("got %+v\nwant %s", got, c.want)
			}
		})
	}

	t.Run("no file", func(t *testing.T) {
		t.Chdir(t.TempDir())
		wantFailure(t, failServe(t, "serve"),
			"there is no answr.yaml here. Write one, name another with --config, or serve one agent with: answr serve <bundle>\n")
		wantFailure(t, failServe(t, "serve", "--config", "other.yaml"), "other.yaml")
		wantFailure(t, failServe(t, "serve", "nothing.answr"), "nothing.answr")
	})
	t.Run("misuse", func(t *testing.T) {
		for want, args := range map[string][]string{
			"-fast":                {"serve", "-fast"},
			"serve takes one":      {"serve", bundle, bundle},
			"a bundle or --config": {"serve", bundle, "--config", "answr.yaml"},
		} {
			got := failServe(t, args...)
			reason, usage, _ := strings.Cut(got.err, "\n\n")
			if got.code != 2 || got.out != "" || !strings.Contains(reason, want) || usage != serveUsage {
				t.Errorf("%v: got %+v", args, got)
			}
		}
		if got := failServe(t, "serve", "-h"); got != (result{0, serveUsage, ""}) {
			t.Errorf("-h: got %+v", got)
		}
	})
}

func TestServeAddress(t *testing.T) {
	_, bundle := dentalBundle(t)
	t.Setenv("ANSWR_TEST_KEY", serverKey)
	const refused = "so clients need a key"
	for _, c := range []struct{ listen, withoutKey, withKey string }{
		{"127.0.0.1:8080", "tcp4 127.0.0.1:8080", "tcp4 127.0.0.1:8080"},
		{"localhost:8080", "tcp4 127.0.0.1:8080", "tcp4 127.0.0.1:8080"},
		{`"[::1]:8080"`, "tcp [::1]:8080", "tcp [::1]:8080"},
		{`"[::ffff:127.0.0.1]:8080"`, "tcp4 127.0.0.1:8080", "tcp4 127.0.0.1:8080"},
		{"0.0.0.0:8080", refused, "tcp4 0.0.0.0:8080"},
		{`"[::]:8080"`, refused, "tcp [::]:8080"},
		{"192.0.2.1:8080", refused, "tcp4 192.0.2.1:8080"},
		{"nowhere.invalid:8080", "listening on nowhere.invalid:8080: ", "listening on nowhere.invalid:8080: "},
		{`":8080"`, "/listen: write host:port", "/listen: write host:port"},
	} {
		for key, want := range map[string]string{"": c.withoutKey, "apiKey: \"${ANSWR_TEST_KEY}\"\n": c.withKey} {
			cmd := serveCommand(unopened)
			cmd.listen = func(network, address string) (net.Listener, error) {
				return nil, errors.New("asked for " + network + " " + address) // so nothing listens
			}
			var out, errOut bytes.Buffer
			cmd.out, cmd.err = &out, &errOut
			config := writeConfig(t, "listen: "+c.listen+"\n"+key+"agents: { a: "+bundle+" }\n")
			if code := cmd.run(t.Context(), []string{"serve", "--config", config}); code != 1 || !strings.Contains(errOut.String(), want) {
				t.Errorf("%s, %q: exit code %d, %s\nwant %s", c.listen, key, code, errOut.String(), want)
			}
		}
	}
}

func TestServeWebPage(t *testing.T) {
	open, bundle := dentalBundle(t)
	t.Setenv("ANSWR_TEST_KEY", serverKey)
	agents := "agents: { front-desk: " + unpack(t, bundle) + " }\n"
	local := startServe(t, serveCommand(open), "--config", writeConfig(t, anyPort+agents))
	keyed := startServe(t, serveCommand(open), "--config", writeConfig(t, anyPort+agents+"apiKey: \"${ANSWR_TEST_KEY}\"\n"))
	port := local.url[strings.LastIndex(local.url, ":"):]
	reached := 0
	for i, c := range []struct {
		name, host string
		headers    map[string]string
		status     int
	}{
		{"a page of another site", "", map[string]string{"Origin": "https://site.example"}, 403},
		{"a page that hides its site", "", map[string]string{"Origin": "null"}, 403},
		{"a browser that says so", "", map[string]string{"Sec-Fetch-Site": "cross-site"}, 403},
		{"a site that points its name here", "site.example" + port,
			map[string]string{"Origin": "http://site.example" + port, "Sec-Fetch-Site": "same-origin"}, 403},
		{"another host", "192.0.2.1", nil, 403},
		{"localhost", "localhost" + port, nil, 200},
		{"IPv6", "[::1]" + port, nil, 200},
		{"no port", "127.0.0.1", nil, 200},
		{"an app", "", nil, 200},
	} {
		r := request{messages: hello, session: fmt.Sprint("call-", i), host: c.host, headers: c.headers}
		got := local.send(t, r)
		if got.status != c.status || c.status == 403 && got.Error.Code != "forbidden_origin" {
			t.Errorf("%s: got %+v", c.name, got)
		}
		if c.status == 200 {
			reached++
		}
		r.key = serverKey
		if got := keyed.send(t, r); got.status != 200 {
			t.Errorf("%s, with a key: got %+v", c.name, got)
		}
	}
	local.stop()
	if want := fmt.Sprintf("stopped with %d open calls", reached); !strings.Contains(local.log.String(), want) {
		t.Errorf("want %s: %s", want, local.log)
	}
}

func TestServeStop(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a process can't send itself a signal")
	}
	open, bundle := dentalBundle(t)
	for _, c := range []struct {
		name     string
		delayMs  int
		patience time.Duration
		code     int
		end      string // of what goes to stderr
	}{
		{"it waits", 500, 20 * time.Second, 0, "\"stopped with 1 open call\"\n"},
		{"it stops waiting", 4000, 50 * time.Millisecond, 1, "\"stopped with 1 open call\"\nanswr: cut 1 turn that didn't end in 50ms\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			fakes := startFakes(t)
			cmd := serveCommand(open)
			cmd.patience = c.patience
			s := startServe(t, cmd, "--config", writeConfig(t, anyPort+ownLLM(fakes)+"agents: { front-desk: "+unpackLive(t, bundle, ownModel)+" }\n"))
			fakes.LLM.Set(fake.Behavior[fake.Reply]{DelayMs: c.delayMs, Script: []fake.Reply{{Content: "Sure."}}})
			call := &conversation{server: s, model: "front-desk"}
			ctx, leave := context.WithCancel(t.Context())
			left := make(chan struct{})
			go func() {
				defer close(left)
				if resp, err := http.DefaultClient.Do(call.next("can I bring my parrot?").http(ctx, s.url)); err == nil {
					resp.Body.Close()
				}
			}()
			for len(fakes.LLM.Requests()) == 0 {
				time.Sleep(time.Millisecond)
			}
			leave()
			<-left
			if self, err := os.FindProcess(os.Getpid()); err != nil || self.Signal(syscall.SIGTERM) != nil {
				t.Fatal("no signal")
			}
			code := <-s.done
			s.done <- code // for stop, in the cleanup
			if log := s.log.String(); code != c.code || !strings.HasSuffix(log, c.end) || strings.Contains(log, "failed") {
				t.Errorf("exit code %d: %s", code, log)
			}
			if resp, err := http.Get(s.url + "/v1/models"); err == nil {
				resp.Body.Close()
				t.Error("it still answers")
			}
		})
	}
}

func TestModelServe(t *testing.T) {
	if os.Getenv("ANSWR_MODEL_TESTS") != "1" {
		t.Skip("set ANSWR_MODEL_TESTS=1 to run it with the real model")
	}
	bundle := modelBundle(t, "dental")
	clinic := clinicTools(t)
	s := startServe(t, serveCommand(cli.OpenModel), "--config",
		writeConfig(t, anyPort+"agents: { front-desk: "+unpack(t, bundle)+" }\n"))
	call := &conversation{server: s, model: "front-desk", tools: clinic}
	call.says(t, "Hi, I'd like to book a cleaning", "What day works for you?")
	call.says(t, "Tuesday at ten", "first and last name?")
	call.says(t, "Ana Perez", "Shall I book it?")
	call.says(t, "yes please", "Tuesday at ten.")
	if code := s.stop(); code != 0 || len(clinic.got("book_visit")) != 1 {
		t.Errorf("exit code %d, and the bookings %q", code, clinic.got("book_visit"))
	}
}

// repo is absolute, since some tests change the directory.
var repo, _ = filepath.Abs("../..")

// dentalBundle is the bundle of the dental agent, and the model that reads it.
func dentalBundle(t *testing.T) (func() (cli.Model, error), string) {
	t.Helper()
	embedder := nlutest.Embedder(t)
	open := func() (cli.Model, error) { return testModel{embedder}, nil }
	return open, pack(t, open)
}

var dentalTools = []string{"check_availability", "first_opening", "book_visit", "find_visit", "move_visit", "cancel_visit"}

// toolbox is what an app does with the tools of the dental agent.
type toolbox struct {
	pretend evals.Tools

	mu    sync.Mutex
	calls []spec.Call
}

// clinicTools answer as the agent file says, after some other results.
func clinicTools(t *testing.T, first ...spec.EvalTool) *toolbox {
	t.Helper()
	agent, err := spec.ParseAgent(readFile(t, filepath.Join(repo, "examples/dental/agent.yaml")))
	if err != nil {
		t.Fatal(err)
	}
	pretend, err := evals.Pretend(compiler.ToolsOf(agent), append(first, agent.Evals.ToolResults...))
	if err != nil {
		t.Fatal(err)
	}
	return &toolbox{pretend: pretend}
}

func (b *toolbox) run(name, arguments string) (output string) {
	call := spec.Call{Tool: name}
	if err := json.Unmarshal([]byte(arguments), &call.Arguments); err != nil {
		return err.Error()
	}
	b.mu.Lock()
	b.calls = append(b.calls, call)
	b.mu.Unlock()
	result, _ := b.pretend(context.Background(), call)
	data, _ := json.Marshal(map[string]any{"outcome": result.Outcome, "fields": result.Fields})
	return string(data)
}

// got is the arguments of each call of a tool.
func (b *toolbox) got(name string) (arguments []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, c := range b.calls {
		if c.Tool == name {
			data, _ := json.Marshal(c.Arguments, json.Deterministic(true))
			arguments = append(arguments, string(data))
		}
	}
	return arguments
}

func startFakes(t *testing.T) *fake.Providers {
	t.Helper()
	p, err := fake.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}

const ownModel = "our-llama/llama-3.3"

// ownLLM is the provider of ownModel, without a key.
func ownLLM(p *fake.Providers) string {
	return "providers: { our-llama: { type: openai, baseUrl: \"" + p.LLM.URL() + "/v1\" } }\n"
}

func writeConfig(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), serverFile)
	write(t, path, []byte(text))
	return path
}

func unopened() (cli.Model, error) { return nil, errors.New("the model was opened") }

func serveCommand(open func() (cli.Model, error)) command {
	return command{open: open, listen: net.Listen, patience: 20 * time.Second}
}

// failServe is for what must fail before the model loads.
func failServe(t *testing.T, args ...string) result {
	t.Helper()
	var out, errOut bytes.Buffer
	c := serveCommand(unopened)
	c.out, c.err = &out, &errOut
	return result{c.run(t.Context(), args), out.String(), errOut.String()}
}

// syncBuffer is a log that a turn can write while a test reads it.
type syncBuffer struct {
	mu   sync.Mutex
	text strings.Builder
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.String()
}

// server is a command that serves.
type server struct {
	url   string
	lines []string // of stdout
	log   *syncBuffer
	done  chan int // the exit code
	stop  func() int
}

func startServe(t *testing.T, c command, args ...string) *server {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	out, writer := io.Pipe()
	s := &server{log: &syncBuffer{}, done: make(chan int, 1)}
	c.out, c.err = writer, s.log
	go func() {
		code := c.run(ctx, append([]string{"serve"}, args...))
		writer.Close()
		s.done <- code
	}()
	s.stop = func() int {
		cancel()
		code := <-s.done
		s.done <- code
		return code
	}
	t.Cleanup(func() { s.stop() })
	start := make([]byte, 10_000)
	n, _ := out.Read(start) // it is written at once
	if n == 0 {
		t.Fatalf("it didn't start: %s", s.log)
	}
	s.lines = strings.Split(strings.TrimSuffix(string(start[:n]), "\n"), "\n")
	s.url, _, _ = strings.Cut(strings.TrimPrefix(s.lines[0], "Answr is running on "), ",")
	return s
}

// line is what the start says of something, for the first agent.
func (s *server) line(what string) string {
	for _, l := range s.lines {
		if is, ok := strings.CutPrefix(strings.TrimSpace(l), what+"  "); ok {
			return strings.TrimSpace(is)
		}
	}
	return ""
}

type said struct {
	Role    string `json:"role"`
	Content string `json:"content"`

	ToolCalls []toolCall `json:"tool_calls,omitzero"`
	AnswersTo string     `json:"tool_call_id,omitzero"`
}

type toolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

var hello = []said{{Role: "user", Content: checkup}}

type request struct {
	messages                  []said
	model, session, key, host string // each can be ""
	tools                     bool   // it offers those of the dental agent
	headers                   map[string]string
}

func (r request) http(ctx context.Context, url string) *http.Request {
	fields := map[string]any{"model": cmp.Or(r.model, "front-desk"), "messages": r.messages}
	if r.tools {
		var tools []any
		for _, name := range dentalTools {
			tools = append(tools, map[string]any{"type": "function", "function": map[string]any{"name": name}})
		}
		fields["tools"] = tools
	}
	body, err := json.Marshal(fields)
	if err != nil {
		panic(err)
	}
	out, err := http.NewRequestWithContext(ctx, http.MethodPost, url+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		panic(err)
	}
	out.Host = r.host // "" is the one of the url
	if r.session != "" {
		out.Header.Set("Answr-Session", r.session)
	}
	if r.key != "" {
		out.Header.Set("Authorization", "Bearer "+r.key)
	}
	for name, value := range r.headers {
		out.Header.Set(name, value)
	}
	return out
}

type answer struct {
	status  int
	Choices []struct {
		Message      said   `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Error struct {
		Code string `json:"code"`
	} `json:"error"`
}

func (s *server) send(t *testing.T, r request) answer {
	t.Helper()
	resp, err := http.DefaultClient.Do(r.http(t.Context(), s.url))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	a := answer{status: resp.StatusCode}
	if err := json.UnmarshalRead(resp.Body, &a); err != nil {
		t.Fatal(err)
	}
	return a
}

// conversation is a call, which an app sends whole each time. It runs the tools, or offers none.
type conversation struct {
	*server
	model, session, key string
	tools               *toolbox
	messages            []said
}

func (c *conversation) next(text string) request {
	return request{messages: append(slices.Clone(c.messages), said{Role: "user", Content: text}),
		model: c.model, session: c.session, key: c.key, tools: c.tools != nil}
}

// says sends what the caller says next, and checks a part of the answer.
func (c *conversation) says(t *testing.T, text, want string) {
	t.Helper()
	r := c.next(text)
	heard := ""
	for {
		got := c.send(t, r)
		if got.status != 200 || len(got.Choices) != 1 {
			t.Fatalf("%q: got %+v, want %s\n%s", text, got, want, c.log)
		}
		m := got.Choices[0].Message
		heard += m.Content
		r.messages = append(r.messages, m)
		if len(m.ToolCalls) == 0 {
			break
		}
		if got.Choices[0].FinishReason != "tool_calls" || len(m.ToolCalls) != 1 || !r.tools {
			t.Fatalf("%q: got %+v", text, got)
		}
		tool := m.ToolCalls[0]
		r.messages = append(r.messages, said{Role: "tool", AnswersTo: tool.ID, Content: c.tools.run(tool.Function.Name, tool.Function.Arguments)})
	}
	if !strings.Contains(heard, want) {
		t.Fatalf("%q: heard %q, want %s\n%s", text, heard, want, c.log)
	}
	c.messages = r.messages
}
