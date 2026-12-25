package engine

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fonoster/answr/internal/cli"
	"github.com/fonoster/answr/internal/jsonpatch"
	"github.com/fonoster/answr/nlu"
	"github.com/fonoster/answr/providers/fake"
	"github.com/fonoster/answr/providers/openai"
	"github.com/fonoster/answr/providers/secret"
	"github.com/fonoster/answr/providers/tools"
	"github.com/fonoster/answr/session"
	"github.com/fonoster/answr/spec"
)

const cases = "../spec/conformance"

type conformanceCase struct {
	ID      string            `json:"id"`
	Title   string            `json:"title"`
	Format  string            `json:"format"`
	Graph   string            `json:"graph"`
	Change  []jsonpatch.Patch `json:"change"`
	Date    string            `json:"date"`
	Key     string            `json:"key"`
	Matches matches           `json:"matches"`
	Tools   jsontext.Value    `json:"tools"`

	LLM *fake.Behavior[fake.Reply] `json:"llm"`

	Steps []caseStep `json:"steps"`
}

type caseStep struct {
	Request string         `json:"request"`       // "" is POST /v1/chat/completions
	Key     *string        `json:"authorization"` // the header
	Session *string        `json:"session"`       // the header
	Body    jsontext.Value `json:"body"`          // a string is sent as it is
	Status  int            `json:"status"`
	Content *string        `json:"content"`
	Answr   *callStatus    `json:"answr"`
	Models  []string       `json:"models"`
	Error   *caseError     `json:"error"`
	Calls   *int           `json:"calls"` // requests to the tools in this step
}

type caseError struct {
	Code  string   `json:"code"`
	Param string   `json:"param"`
	Names []string `json:"names"` // that the message has
}

// matches are what the matcher gives, by clean text.
type matches map[string]struct {
	Intent     string  `json:"intent"`
	Confidence float64 `json:"confidence"`
}

func (m matches) Match(_ context.Context, text string) (nlu.Match, error) {
	match, ok := m[nlu.Clean(text)]
	if !ok {
		return nlu.Match{}, fmt.Errorf("no match for %q", nlu.Clean(text))
	}
	return nlu.Match{Intent: match.Intent, Confidence: match.Confidence}, nil
}

func TestConformance(t *testing.T) {
	files, err := filepath.Glob(cases + "/ENG-*.json")
	if err != nil {
		t.Fatal(err)
	}
	ran := 0
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var header struct {
			Format string `json:"format"`
		}
		if err := json.Unmarshal(data, &header); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		id := strings.TrimSuffix(filepath.Base(file), ".json")
		switch header.Format {
		case "tool_http": // for providers/tools
			continue
		case "realtime":
			t.Run(id, func(t *testing.T) { runRealtimeCase(t, id, data) })
			continue
		}
		ran++
		t.Run(id, func(t *testing.T) { runCase(t, id, data) })
	}
	if ran == 0 {
		t.Fatal("no chat cases in " + cases)
	}
}

func runCase(t *testing.T, id string, data []byte) {
	var c conformanceCase
	if err := json.Unmarshal(data, &c, json.RejectUnknownMembers(true)); err != nil {
		t.Fatal(err)
	}
	switch {
	case c.ID != id:
		t.Fatalf("id is %q in the file of %s", c.ID, id)
	case c.Format != "chat":
		t.Fatalf("unknown format %q", c.Format)
	case len(c.Steps) == 0:
		t.Fatal("no steps")
	}
	day, err := time.Parse(time.DateOnly, c.Date)
	if err != nil {
		t.Fatal(err)
	}
	g := readGraph(t, filepath.Join(cases, c.Graph), c.Change...)
	g.Policy.Variety = 0
	fakes, runner := fakeTools(t, g, c.Tools)
	reader, err := nlu.NewReader(g, c.Matches)
	if err != nil {
		t.Fatal(err)
	}
	agent := session.New(g, reader, runner)
	other := agent
	if c.LLM != nil {
		fakes.LLM.Set(*c.LLM)
		llm, err := openai.New(openai.Config{Provider: "fake", Model: "fake", BaseURL: fakes.LLM.URL() + "/v1"})
		if err != nil {
			t.Fatal(err)
		}
		agent = agent.WithLive(llm, spec.Live{LLM: "fake/fake", SystemPrompt: "You answer the phone."})
	}
	// Noon in UTC is the same day in every time zone of the graphs.
	options := Options{Now: func() time.Time { return day.Add(12 * time.Hour) }}
	if c.Key != "" {
		t.Setenv("ANSWR_TEST_KEY", c.Key)
		if options.Key, err = secret.Resolve("${ANSWR_TEST_KEY}"); err != nil {
			t.Fatal(err)
		}
	}
	e, err := New([]Agent{{Name: "agent", Agent: agent}, {Name: "other", Agent: other}}, options)
	if err != nil {
		t.Fatal(err)
	}
	for i, step := range c.Steps {
		t.Run(fmt.Sprint(i), func(t *testing.T) { step.run(t, e, fakes) })
	}
}

func (s caseStep) run(t *testing.T, e *Engine, fakes *fake.Providers) {
	if (s.Error == nil) != (s.Content != nil && s.Answr != nil || s.Models != nil) {
		t.Fatal("a step has either content and answr, or models, or error")
	}
	body := []byte(s.Body)
	if s.Body.Kind() == '"' {
		var text string
		if err := json.Unmarshal(s.Body, &text); err != nil {
			t.Fatal(err)
		}
		body = []byte(text)
	}
	before := len(fakes.Tools.Requests())
	method, path, _ := strings.Cut(cmp.Or(s.Request, "POST /v1/chat/completions"), " ")
	r := httptest.NewRequestWithContext(t.Context(), method, path, bytes.NewReader(body))
	if s.Session != nil {
		r.Header.Set("Answr-Session", *s.Session)
	}
	if s.Key != nil {
		r.Header.Set("Authorization", *s.Key)
	}
	w := httptest.NewRecorder()
	e.ServeHTTP(w, r)
	if w.Code != s.Status {
		t.Fatalf("got the status %d, want %d: %s", w.Code, s.Status, w.Body)
	}
	if s.Error != nil {
		wantFailure(t, w, *s.Error)
	} else if s.Models != nil {
		var list modelList
		if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, m := range list.Data {
			got = append(got, m.ID)
		}
		if !slices.Equal(got, s.Models) {
			t.Errorf("got the models %v, want %v", got, s.Models)
		}
	} else {
		var asked struct {
			Stream  bool `json:"stream"`
			Options struct {
				IncludeUsage bool `json:"include_usage"`
			} `json:"stream_options"`
		}
		if err := json.Unmarshal(body, &asked); err != nil {
			t.Fatal(err)
		}
		var got answered
		if asked.Stream {
			got = readStream(t, w, asked.Options.IncludeUsage)
		} else {
			got = readCompletion(t, w)
		}
		if got.content != *s.Content || got.status != s.Answr.Status {
			t.Errorf("got %q and %s\nwant %q and %s", got.content, got.status, *s.Content, s.Answr.Status)
		}
	}
	if calls := len(fakes.Tools.Requests()) - before; s.Calls != nil && calls != *s.Calls {
		t.Errorf("the tools got %d requests, want %d", calls, *s.Calls)
	}
}

func post(t *testing.T, h http.Handler, key *string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/chat/completions", bytes.NewReader(body))
	if key != nil {
		r.Header.Set("Answr-Session", *key)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func wantFailure(t *testing.T, w *httptest.ResponseRecorder, want caseError) {
	t.Helper()
	var got struct {
		Error struct {
			Message string  `json:"message"`
			Type    string  `json:"type"`
			Param   *string `json:"param"`
			Code    string  `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got, json.RejectUnknownMembers(true)); err != nil {
		t.Fatal(err)
	}
	param := ""
	if got.Error.Param != nil {
		param = *got.Error.Param
	}
	if got.Error.Code != want.Code || param != want.Param || got.Error.Message == "" {
		t.Errorf("got %s, want %+v", w.Body, want)
	}
	for _, name := range want.Names {
		if !strings.Contains(got.Error.Message, name) {
			t.Errorf("%q isn't in %q", name, got.Error.Message)
		}
	}
	if (w.Header().Get("WWW-Authenticate") == "Bearer") != (w.Code == http.StatusUnauthorized) {
		t.Errorf("got the headers %v", w.Header())
	}
	kind := "invalid_request_error"
	if w.Code >= 500 {
		kind = "server_error"
	}
	if got.Error.Type != kind {
		t.Errorf("got the type %q", got.Error.Type)
	}
	if w.Header().Get("X-Should-Retry") != "false" || w.Header().Get("Content-Type") != "application/json" {
		t.Errorf("got the headers %v", w.Header())
	}
}

type answered struct {
	id, content string
	status      session.Status
}

func readCompletion(t *testing.T, w *httptest.ResponseRecorder) answered {
	t.Helper()
	var c completion
	if err := json.Unmarshal(w.Body.Bytes(), &c, json.RejectUnknownMembers(true)); err != nil {
		t.Fatal(err)
	}
	if len(c.Choices) != 1 || c.Object != "chat.completion" || c.Choices[0].FinishReason != "stop" {
		t.Fatalf("got %s", w.Body)
	}
	return answered{c.ID, c.Choices[0].Message.Content, c.Answr.Status}
}

// readStream joins the chunks as a client does, and fails when the stream isn't as the contract says.
func readStream(t *testing.T, w *httptest.ResponseRecorder, includeUsage bool) answered {
	t.Helper()
	if got := w.Header().Get("Content-Type"); got != "text/event-stream" {
		t.Fatalf("got the type %q", got)
	}
	events, ended := strings.CutSuffix(w.Body.String(), "data: [DONE]\n\n")
	if !ended {
		t.Fatalf("no [DONE] at the end of %s", w.Body)
	}
	var chunks []chunk
	for event := range strings.SplitSeq(strings.TrimSuffix(events, "\n\n"), "\n\n") {
		data, ok := strings.CutPrefix(event, "data: ")
		var c chunk
		if err := json.Unmarshal([]byte(data), &c, json.RejectUnknownMembers(true)); !ok || err != nil {
			t.Fatalf("%q: %v", event, err)
		}
		chunks = append(chunks, c)
	}
	if includeUsage {
		last := chunks[len(chunks)-1]
		if len(last.Choices) != 0 || last.Usage.Kind() != '{' || last.Answr != nil {
			t.Fatalf("the last chunk has no usage: %s", w.Body)
		}
		chunks = chunks[:len(chunks)-1]
	}
	got := answered{id: chunks[0].ID}
	for i, c := range chunks {
		if len(c.Choices) != 1 || c.ID != got.id || c.Object != "chat.completion.chunk" || (c.Usage != nil) != includeUsage {
			t.Fatalf("chunk %d of %s", i, w.Body)
		}
		choice, last := c.Choices[0], i == len(chunks)-1
		if (choice.Delta.Role == "assistant") != (i == 0) || (choice.FinishReason != nil) != last || (c.Answr != nil) != last {
			t.Fatalf("chunk %d of %s", i, w.Body)
		}
		if choice.Delta.Content != nil {
			got.content += *choice.Delta.Content
		}
		if last {
			got.status = c.Answr.Status
		}
	}
	return got
}

func readGraph(t *testing.T, file string, change ...jsonpatch.Patch) *spec.Graph {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if len(change) > 0 {
		if data, err = jsonpatch.Apply(data, change...); err != nil {
			t.Fatal(err)
		}
	}
	g, err := spec.ParseGraph(data)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// fakeTools are fakes with rules, and the runner that calls them for a graph.
func fakeTools(t *testing.T, g *spec.Graph, rules []byte) (*fake.Providers, *tools.Runner) {
	t.Helper()
	script, err := fake.LoadRules(rules)
	if err != nil {
		t.Fatal(err)
	}
	fakes, err := fake.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fakes.Close() })
	fakes.Tools.Set(fake.Behavior[fake.Rule]{Script: script})
	runner, err := tools.New(cli.OnFakes(g, fakes.Tools), nil)
	if err != nil {
		t.Fatal(err)
	}
	return fakes, runner
}
