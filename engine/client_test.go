package engine

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fonoster/answr/providers/fake"
	"github.com/fonoster/answr/spec"
)

// fakes are the providers of an engine and the tools of its client.
type fakes struct {
	*fake.Providers
	tools *toolbox
}

// toolbox is what a client does with the tools of an agent.
type toolbox struct {
	names  []string
	byHand bool // the test answers over audio, and not the phone

	mu     sync.Mutex
	script []spec.EvalTool // the first one whose parameters fit
	delay  time.Duration
	fails  bool // the next one
	calls  []toolCall
}

func (b *toolbox) set(script []spec.EvalTool, delay time.Duration, fails bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.script, b.delay, b.fails = script, delay, fails
}

func (b *toolbox) run(c toolCall) string {
	b.mu.Lock()
	b.calls = append(b.calls, c)
	fails, delay, script := b.fails, b.delay, b.script
	b.fails = false
	b.mu.Unlock()
	time.Sleep(delay)
	if fails {
		return "it crashed"
	}
	var arguments map[string]any
	json.Unmarshal([]byte(c.Function.Arguments), &arguments)
	for _, r := range script {
		fits := r.Tool == c.Function.Name
		for name, want := range r.Parameters {
			fits = fits && reflect.DeepEqual(arguments[name], want)
		}
		if fits {
			output, _ := json.Marshal(r.Result)
			return string(output)
		}
	}
	return "there is no such tool"
}

func (b *toolbox) got() []toolCall {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.calls)
}

// offers is the `tools` of a request, or of a session over audio.
func (b *toolbox) offers(overAudio bool) jsontext.Value {
	tools := []any{}
	for _, name := range b.names {
		if overAudio {
			tools = append(tools, map[string]any{"type": "function", "name": name})
		} else {
			tools = append(tools, map[string]any{"type": "function", "function": map[string]any{"name": name}})
		}
	}
	data, _ := json.Marshal(tools)
	return data
}

// client runs the tools between two requests of an app, as an SDK that does it by itself. The app gets all that was said.
type client struct {
	http.Handler
	tools *toolbox
}

func (c client) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body map[string]jsontext.Value
	var messages []any
	data := new(bytes.Buffer)
	data.ReadFrom(r.Body)
	if json.Unmarshal(data.Bytes(), &body) == nil {
		if json.Unmarshal(body["messages"], &messages) == nil && body["tools"] == nil {
			body["tools"] = c.tools.offers(false)
			data.Reset()
			json.MarshalWrite(data, body)
		}
	}
	before := ""
	for {
		again := httptest.NewRequestWithContext(r.Context(), r.Method, r.URL.String(), bytes.NewReader(data.Bytes()))
		again.Header = r.Header
		got := httptest.NewRecorder()
		c.Handler.ServeHTTP(got, again)
		answer, call := joined(got)
		if call == nil {
			maps.Copy(w.Header(), got.Header())
			w.WriteHeader(got.Code)
			out := got.Body.Bytes()
			if before != "" {
				first, _ := json.Marshal(before)
				at := []byte(`"content":""`) // of a stream, which begins with an empty piece
				if len(answer.Choices) > 0 {
					at = []byte(`"content":"`)
					first = bytes.TrimSuffix(first, []byte(`"`))
				}
				out = bytes.Replace(out, at, append([]byte(`"content":`), first...), 1)
			}
			w.Write(out)
			return
		}
		if text := answer.Choices[0].Message.Content; text != nil && *text != "" {
			before += *text + " "
		}
		messages = append(messages, answer.Choices[0].Message,
			map[string]any{"role": "tool", "tool_call_id": call.ID, "content": c.tools.run(*call)})
		body["messages"], _ = json.Marshal(messages)
		data.Reset()
		json.MarshalWrite(data, body)
	}
}

// joined reads an answer, also when it is a stream, and gives its tool call.
func joined(w *httptest.ResponseRecorder) (completion, *toolCall) {
	var c completion
	if w.Header().Get("Content-Type") != "text/event-stream" {
		if json.Unmarshal(w.Body.Bytes(), &c) != nil || len(c.Choices) == 0 || len(c.Choices[0].Message.ToolCalls) == 0 {
			return c, nil
		}
		return c, &c.Choices[0].Message.ToolCalls[0]
	}
	var call *toolCall
	text := ""
	for line := range strings.Lines(w.Body.String()) {
		var part chunk
		if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &part) != nil || len(part.Choices) == 0 {
			continue
		}
		if d := part.Choices[0].Delta; d.Content != nil {
			text += *d.Content
		} else if len(d.ToolCalls) > 0 {
			call = &d.ToolCalls[0]
		}
	}
	if call == nil {
		return c, nil
	}
	call.Index = nil
	c.Choices = []completionChoice{{Message: completionMessage{Role: assistant, Content: &text, ToolCalls: []toolCall{*call}}}}
	return c, call
}

// dentalResults are what the tools of the dental agent pretend.
func dentalResults(t *testing.T) []spec.EvalTool {
	t.Helper()
	a, err := spec.ParseAgent(readFile(t, dental+"agent.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return a.Evals.ToolResults
}

func newFakes(t *testing.T, g *spec.Graph, script []spec.EvalTool) fakes {
	t.Helper()
	p, err := fake.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return fakes{p, &toolbox{names: slices.Sorted(maps.Keys(g.Tools)), script: script}}
}
