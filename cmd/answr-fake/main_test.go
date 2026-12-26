package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/coder/websocket"

	"github.com/fonoster/answr/compiler"
	"github.com/fonoster/answr/evals"
	"github.com/fonoster/answr/internal/cli"
	"github.com/fonoster/answr/internal/nlutest"
	"github.com/fonoster/answr/nlu"
	"github.com/fonoster/answr/spec"
)

const (
	dental  = "../../examples/dental/"
	backup  = "Sorry, I can't reach our system right now."
	taken   = "Sorry, that time is taken. The closest I have is Friday at ten thirty. Would that work?"
	checkup = "I want a checkup on Friday at nine"
)

type testModel struct{ nlu.Embedder }

func (testModel) Close() error { return nil }

func TestFake(t *testing.T) {
	embedder := nlutest.Embedder(t)
	open := func() (cli.Model, error) { return testModel{embedder}, nil }
	unused := func() (cli.Model, error) { return nil, errors.New("the model was opened") }
	dir := t.TempDir()
	file, frontDesk := filepath.Join(dir, "billing.answr"), filepath.Join(dir, "front-desk")
	files := dentalFiles(t, embedder)
	writeBundle(t, embedder, files, file)
	writeBundle(t, embedder, files, frontDesk)

	t.Run("both APIs on one address", func(t *testing.T) {
		f := start(t, open, "--listen", "127.0.0.1:0", frontDesk, file)
		if f.agents != "agents: front-desk, billing" {
			t.Errorf("the second line is %q", f.agents)
		}
		if status, body := f.send(t, http.MethodGet, "/v1/models", "", ""); status != 200 ||
			!strings.Contains(body, `"front-desk"`) || !strings.Contains(body, `"billing"`) {
			t.Errorf("the models: %d %s", status, body)
		}

		// An app that offers no tools.
		f.call("call-0").says(t, checkup, backup)

		tools := clinicTools(t)
		call := f.call("call-1")
		call.tools = tools
		call.says(t, checkup, taken) // the second answer. The first asks for the tool
		if len(tools.calls) != 1 || tools.calls[0].Tool != "check_availability" {
			t.Errorf("the app ran %v", tools.calls)
		}
		if next := call.says(t, "yes please", "What's your first and last name?"); next.ID != "chatcmpl-call-1-3" {
			t.Errorf("the id of the third answer is %s", next.ID)
		}

		f.want(t, 204, http.MethodPost, "/reset", "")
		if again := f.call("call-1").says(t, checkup, backup); again.ID != "chatcmpl-call-1-1" {
			t.Errorf("the id after a reset is %s", again.ID)
		}
		f.want(t, 404, http.MethodPut, "/providers/tools", `{"script": []}`)
	})

	t.Run("the directory it is in, and SIGTERM", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("a process can't send itself a signal")
		}
		t.Chdir(frontDesk)
		f := start(t, open, ".", "--listen", "127.0.0.1:0")
		if f.agents != "agents: front-desk" {
			t.Errorf("the second line is %q", f.agents)
		}
		if self, err := os.FindProcess(os.Getpid()); err != nil || self.Signal(syscall.SIGTERM) != nil {
			t.Fatal("no signal")
		}
		if code := <-f.done; code != 0 {
			t.Errorf("exit code %d: %s", code, f.err)
		}
	})

	t.Run("before it serves", func(t *testing.T) {
		same := filepath.Join(t.TempDir(), "front-desk.answr")
		writeBundle(t, embedder, files, same)
		change := func(file, from, to string) string {
			if !bytes.Contains(files[file], []byte(from)) {
				t.Fatalf("no %s in %s", from, file)
			}
			changed := maps.Clone(files)
			changed[file] = bytes.Replace(files[file], []byte(from), []byte(to), 1)
			path := filepath.Join(t.TempDir(), "changed")
			writeBundle(t, embedder, changed, path)
			return path
		}
		for _, c := range []struct {
			args []string
			code int
			want string
		}{
			{nil, 2, "at least one bundle is needed"},
			{[]string{file, "--fast"}, 2, "-fast"},
			{[]string{frontDesk, same}, 2, `two agents have the name "front-desk"`},
			{[]string{"nothing.answr"}, 1, "nothing.answr"},
			{[]string{file, "--listen", "nowhere"}, 1, "nowhere"},
			{[]string{file, change("nlu/head.safetensors", "answr-head-1", "answr-head-9")}, 1, "changed: reading the classifier: "},
			{[]string{change("graph.json", "America/New_York", "America/Old_York")}, 1, "America/Old_York"},
			{[]string{change("graph.json", `"en-US"`, `"fr-FR"`)}, 1, `changed: no package for the language "fr-FR"`},
			{[]string{file, "--listen", "127.0.0.1:0"}, 1, "the model was opened"},
		} {
			var out, errOut bytes.Buffer
			code := command{&out, &errOut, unused}.run(t.Context(), c.args)
			if code != c.code || out.Len() > 0 || !strings.Contains(errOut.String(), c.want) ||
				strings.HasSuffix(errOut.String(), usage) != (code == 2) {
				t.Errorf("%v: exit code %d, %s%s", c.args, code, out.String(), errOut.String())
			}
		}
		var out, errOut bytes.Buffer
		if code := (command{&out, &errOut, unused}).run(t.Context(), []string{"-h"}); code != 0 || out.String() != usage || errOut.Len() > 0 {
			t.Errorf("-h: exit code %d, %s%s", code, out.String(), errOut.String())
		}
	})
}

func TestFakeLive(t *testing.T) {
	embedder := nlutest.Embedder(t)
	files := dentalFiles(t, embedder)
	files["live.json"] = []byte(`{"llm": "groq/m", "systemPrompt": "You are a clinic."}`)
	path := filepath.Join(t.TempDir(), "front-desk")
	writeBundle(t, embedder, files, path)
	f := start(t, func() (cli.Model, error) { return testModel{embedder}, nil }, "--listen", "127.0.0.1:0", path)
	const parrot = "can I bring my parrot?"
	f.call("call-1").says(t, parrot, "Sorry, I didn't") // no script
	f.want(t, 204, http.MethodPut, "/providers/llm", `{"script": [{"content": "Sure, parrots are welcome."}]}`)
	call := f.call("call-2")
	call.says(t, parrot, "Sure, parrots are welcome.")
	call.says(t, parrot, "Sorry, I didn't") // the script ran out
	if got := f.want(t, 200, http.MethodGet, "/providers/llm/requests", ""); strings.Count(got, "Caller: "+parrot) != 4 {
		t.Errorf("the requests: %s", got)
	}
}

// TestSpeech holds a call over audio on a real connection, with what the recognizer hears set over the control API.
func TestSpeech(t *testing.T) {
	embedder := nlutest.Embedder(t)
	path := filepath.Join(t.TempDir(), "front-desk")
	writeBundle(t, embedder, dentalFiles(t, embedder), path)
	f := start(t, func() (cli.Model, error) { return testModel{embedder}, nil }, "--listen", "127.0.0.1:0", path)
	f.want(t, http.StatusNoContent, http.MethodPut, "/providers/stt", `{"script": [{"atMs": 1000, "text": "bye"}]}`)

	conn, _, err := websocket.Dial(t.Context(), f.url+"/v1/realtime?model=front-desk", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	conn.SetReadLimit(1 << 20)
	send := func(event string) {
		if err := conn.Write(t.Context(), websocket.MessageText, []byte(event)); err != nil {
			t.Fatal(err)
		}
	}
	send(`{"type":"response.create"}`)
	var said, heard []string
	for {
		_, data, err := conn.Read(t.Context())
		if err != nil {
			if websocket.CloseStatus(err) != websocket.StatusNormalClosure {
				t.Error(err)
			}
			break
		}
		var e struct {
			Type       string `json:"type"`
			Transcript string `json:"transcript"`
			Delta      string `json:"delta"`
		}
		if err := json.Unmarshal(data, &e); err != nil {
			t.Fatal(err)
		}
		switch e.Type {
		case "response.output_audio_transcript.delta":
			said = append(said, e.Delta)
		case "conversation.item.input_audio_transcription.completed":
			heard = append(heard, e.Transcript)
		case "response.done":
			if len(heard) == 0 { // that was the greeting
				second := base64.StdEncoding.EncodeToString(make([]byte, 48000))
				send(`{"type":"input_audio_buffer.append","audio":"` + second + `"}`)
			}
		}
	}
	if want := []string{"Thanks for calling Bright Smile Dental. How can I help you?", "Thanks for calling. Have a great day!"}; !slices.Equal(said, want) ||
		!slices.Equal(heard, []string{"bye"}) {
		t.Errorf("the agent said %q and heard %q", said, heard)
	}
}

func TestModelFake(t *testing.T) {
	if os.Getenv("ANSWR_MODEL_TESTS") != "1" {
		t.Skip("set ANSWR_MODEL_TESTS=1 to run it with the real model")
	}
	path := filepath.Join(t.TempDir(), "front-desk.answr")
	retrain := exec.CommandContext(t.Context(), "go", "run", "../answr", "retrain", dental, "-o", path)
	if out, err := retrain.CombinedOutput(); err != nil {
		t.Fatalf("answr retrain: %v\n%s", err, out)
	}
	f := start(t, cli.OpenModel, path, "--listen", "127.0.0.1:0")
	call := f.call("call-1")
	call.tools = clinicTools(t)
	call.says(t, "Hi, I'd like to book a cleaning", "day works for you?") // each call has its own wording
	call.says(t, "Tuesday at ten", "first and last")
	call.says(t, "Ana Perez", "Shall I book it?")
	call.says(t, "yes please", "Tuesday at ten.")
	if got := call.says(t, "no that's all, thanks", "Have a great day!"); got.Answr.Status != "ended" {
		t.Errorf("the status is %q", got.Answr.Status)
	}
	booked := 0
	for _, c := range call.tools.calls {
		if c.Tool == "book_visit" {
			booked++
		}
	}
	if booked != 1 {
		t.Errorf("booked %d times: %v", booked, call.tools.calls)
	}
}

// dentalFiles are the files of the dental agent, trained on the phrasings of nlutest.
func dentalFiles(t *testing.T, embedder nlu.Embedder) map[string][]byte {
	t.Helper()
	graph, err := os.ReadFile(dental + "graph.json")
	if err != nil {
		t.Fatal(err)
	}
	examples := nlutest.Examples(t)
	head, err := nlutest.Head(t).Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return map[string][]byte{"graph.json": graph, "nlu/examples.json": examples, "nlu/head.safetensors": head}
}

// writeBundle writes a file when the path ends in .answr, and a directory otherwise.
func writeBundle(t *testing.T, embedder nlu.Embedder, files map[string][]byte, path string) {
	t.Helper()
	data, err := spec.WriteBundle(files, embedder.Model())
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Ext(path) == ".answr" {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(path, archive); err != nil {
		t.Fatal(err)
	}
}

// running is a command that serves.
type running struct {
	url, agents string
	err         *bytes.Buffer // only once done has a value
	done        chan int      // the exit code
}

func start(t *testing.T, open func() (cli.Model, error), args ...string) *running {
	t.Helper()
	ctx, stop := context.WithCancel(t.Context())
	out, writer := io.Pipe()
	f := &running{err: &bytes.Buffer{}, done: make(chan int, 1)}
	ended := make(chan struct{})
	go func() {
		f.done <- command{writer, f.err, open}.run(ctx, args)
		writer.Close()
		close(ended)
	}()
	t.Cleanup(func() { stop(); <-ended })

	lines := bufio.NewScanner(out)
	lines.Scan()
	address, ok := strings.CutPrefix(lines.Text(), "answr-fake listening on ")
	if !ok || strings.HasSuffix(address, ":0") {
		stop()
		<-ended
		t.Fatalf("the first line is %q: %s", lines.Text(), f.err)
	}
	lines.Scan()
	f.url, f.agents = "http://"+address, lines.Text()
	return f
}

func (f *running) send(t *testing.T, method, path, session, body string) (int, string) {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), method, f.url+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Authorization", "Bearer unused") // as OpenAI's libraries do
	if session != "" {
		r.Header.Set("Answr-Session", session)
	}
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, strings.TrimSpace(string(data))
}

func (f *running) want(t *testing.T, status int, method, path, body string) string {
	t.Helper()
	got, answer := f.send(t, method, path, "", body)
	if got != status {
		t.Fatalf("%s %s: %d %s", method, path, got, answer)
	}
	return answer
}

type completion struct {
	ID      string `json:"id"`
	Choices []struct {
		Message message `json:"message"`
	} `json:"choices"`
	Answr struct {
		Status string `json:"status"`
	} `json:"answr"`
}

// toolbox is what an app does with the tools of the dental agent.
type toolbox struct {
	names   []string
	pretend evals.Tools
	calls   []spec.Call
}

func clinicTools(t *testing.T) *toolbox {
	t.Helper()
	source, err := os.ReadFile(dental + "agent.yaml")
	if err != nil {
		t.Fatal(err)
	}
	agent, err := spec.ParseAgent(source)
	if err != nil {
		t.Fatal(err)
	}
	graph := compiler.ToolsOf(agent)
	pretend, err := evals.Pretend(graph, agent.Evals.ToolResults)
	if err != nil {
		t.Fatal(err)
	}
	return &toolbox{names: slices.Sorted(maps.Keys(graph.Tools)), pretend: pretend}
}

func (b *toolbox) run(t *testing.T, name, arguments string) string {
	t.Helper()
	call := spec.Call{Tool: name}
	if err := json.Unmarshal([]byte(arguments), &call.Arguments); err != nil {
		t.Fatal(err)
	}
	b.calls = append(b.calls, call)
	result, err := b.pretend(t.Context(), call)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(map[string]any{"outcome": result.Outcome, "fields": result.Fields})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// call is a conversation, which an app sends whole each time.
type call struct {
	*running
	session  string
	tools    *toolbox // nil for an app that offers none
	messages []message
}

type message struct {
	Role      string     `json:"role"`
	Content   string     `json:"content"`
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

func (f *running) call(session string) *call { return &call{running: f, session: session} }

// says sends what the caller says next, runs the tools that it takes, and checks a part of the last answer.
func (c *call) says(t *testing.T, text, want string) completion {
	t.Helper()
	c.messages = append(c.messages, message{Role: "user", Content: text})
	for {
		request := map[string]any{"model": "front-desk", "messages": c.messages}
		if c.tools != nil {
			var tools []any
			for _, name := range c.tools.names {
				tools = append(tools, map[string]any{"type": "function", "function": map[string]any{"name": name}})
			}
			request["tools"] = tools
		}
		body, err := json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		status, answer := c.send(t, http.MethodPost, "/v1/chat/completions", c.session, string(body))
		var got completion
		if err := json.Unmarshal([]byte(answer), &got); err != nil || status != 200 || len(got.Choices) != 1 {
			t.Fatalf("%q: %d %s, %v", text, status, answer, err)
		}
		m := got.Choices[0].Message
		c.messages = append(c.messages, m)
		if len(m.ToolCalls) == 0 {
			if !strings.Contains(m.Content, want) {
				t.Fatalf("%q: got %s\nwant %s", text, answer, want)
			}
			return got
		}
		for _, tool := range m.ToolCalls {
			c.messages = append(c.messages, message{Role: "tool", AnswersTo: tool.ID, Content: c.tools.run(t, tool.Function.Name, tool.Function.Arguments)})
		}
	}
}
