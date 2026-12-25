package engine

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fonoster/answr/internal/nlutest"
	"github.com/fonoster/answr/nlu"
	"github.com/fonoster/answr/notes"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/fake"
	"github.com/fonoster/answr/providers/tools"
	"github.com/fonoster/answr/session"
	"github.com/fonoster/answr/spec"
)

const dental = "../examples/dental/"

var monday = Options{Now: func() time.Time { return time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC) }}

// booking is a call up to the question of the confirm. "Yes" books.
var booking = []string{"I want a checkup on Friday at nine", "yes", "Ana Perez"}

const booked = "You're all set for Friday at ten thirty."

func TestDental(t *testing.T) {
	data, err := os.ReadFile(dental + "agent.yaml")
	if err != nil {
		t.Fatal(err)
	}
	file, err := spec.ParseAgent(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Evals.Scenarios) != 21 {
		t.Fatalf("%d scenarios, not 21", len(file.Evals.Scenarios))
	}
	agent, _ := dentalAgent(t)
	e := serve(t, monday, agent)
	streamed := false
	for _, scenario := range file.Evals.Scenarios {
		t.Run(scenario.Ref, func(t *testing.T) {
			direct, _, err := agent.Start(t.Context(), session.Options{ID: scenario.Ref, Date: "2026-12-21"})
			if err != nil {
				t.Fatal(err)
			}
			c := caller{h: e, id: scenario.Ref}
			for _, turn := range scenario.Conversation {
				want, err := direct.Hear(t.Context(), notes.Words{Text: turn.UserInput, Final: true})
				if err != nil {
					t.Fatal(err)
				}
				c.stream = streamed
				streamed = !streamed
				got := c.say(t, turn.UserInput)
				if got.content != want.Text() || got.status != direct.Status() {
					t.Errorf("%q: got %q and %s\nwant %q and %s", turn.UserInput, got.content, got.status, want.Text(), direct.Status())
				}
			}
		})
	}
}

func TestStream(t *testing.T) {
	agent, _ := dentalAgent(t)
	c := caller{h: serve(t, monday, agent), id: "call-1"}
	for _, text := range booking {
		c.say(t, text)
	}
	c.stream = true
	const head = `data: {"id":"chatcmpl-call-1-4","object":"chat.completion.chunk","created":1797865200,"model":"front-desk","choices":[`
	const zeros = `{"prompt_tokens":0,"completion_tokens":0,"total_tokens":0}`
	pieces := []string{
		`{"index":0,"delta":{"role":"assistant","content":""},"logprobs":null,"finish_reason":null}]`,
		`{"index":0,"delta":{"content":"You're all set for Friday at ten thirty. If you're new here, please come ten minutes early to fill in a form."},"logprobs":null,"finish_reason":null}]`,
		`{"index":0,"delta":{"content":" Is there anything else I can help you with?"},"logprobs":null,"finish_reason":null}]`,
		`{"index":0,"delta":{},"logprobs":null,"finish_reason":"stop"}]`,
	}
	plain, withUsage := "", ""
	for i, piece := range pieces {
		status := ""
		if i == len(pieces)-1 {
			status = `,"answr":{"status":"open"}`
		}
		plain += head + piece + status + "}\n\n"
		withUsage += head + piece + `,"usage":null` + status + "}\n\n"
	}
	withUsage += head + `],"usage":` + zeros + "}\n\n"

	c.messages = append(c.messages, said("user", "yes"))
	if got := c.send(t, nil).Body.String(); got != plain+"data: [DONE]\n\n" {
		t.Errorf("got\n%s", got)
	}
	// The same request again, so the same answer.
	got := c.send(t, map[string]any{"stream_options": map[string]any{"include_usage": true}}).Body.String()
	if got != withUsage+"data: [DONE]\n\n" {
		t.Errorf("with the usage, got\n%s", got)
	}
}

func TestModels(t *testing.T) {
	agent, _ := dentalAgent(t)
	e, err := New([]Agent{{Name: "front-desk", Agent: agent}, {Name: "billing", Agent: agent}}, monday)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	e.ServeHTTP(w, httptest.NewRequest("GET", "/v1/models", nil))
	const want = `{"object":"list","data":[{"id":"front-desk","object":"model","created":1797865200,"owned_by":"answr"},` +
		`{"id":"billing","object":"model","created":1797865200,"owned_by":"answr"}]}`
	if got := w.Body.String(); w.Code != http.StatusOK || got != want {
		t.Errorf("got %d and\n%s", w.Code, got)
	}
}

func TestEngine(t *testing.T) {
	t.Run("many calls at once", func(t *testing.T) {
		agent, fakes := dentalAgent(t)
		e := serve(t, monday, agent)
		var wg sync.WaitGroup
		for _, id := range strings.Fields("a b c d e f g h") {
			wg.Go(func() {
				c := caller{h: e, id: id}
				var last answered
				for _, text := range append(slices.Clone(booking), "yes") {
					last = c.say(t, text)
				}
				if !strings.HasPrefix(last.content, booked) {
					t.Errorf("%s: got %q", id, last.content)
				}
			})
		}
		wg.Wait()
		if n := bookings(fakes); n != 8 {
			t.Errorf("booked %d times", n)
		}
	})

	t.Run("the same request twice at once", func(t *testing.T) {
		agent, fakes := dentalAgent(t)
		c := confirming(t, serve(t, monday, agent))
		var wg sync.WaitGroup
		got := make([]answered, 2)
		for i := range got {
			wg.Go(func() { got[i] = readCompletion(t, c.send(t, nil)) })
		}
		wg.Wait()
		if n := bookings(fakes); n != 1 || got[0] != got[1] || !strings.HasPrefix(got[0].content, booked) {
			t.Errorf("booked %d times, and got %+v", n, got)
		}
	})

	t.Run("a client that leaves and asks again", func(t *testing.T) {
		agent, fakes := dentalAgent(t)
		server := httptest.NewServer(serve(t, monday, agent))
		defer server.Close()
		c := confirming(t, server.Config.Handler)
		slow(t, fakes, 300)
		send := func(ctx context.Context) (*http.Response, error) {
			r, err := http.NewRequestWithContext(ctx, "POST", server.URL+"/v1/chat/completions", bytes.NewReader(c.body(t, nil)))
			if err != nil {
				t.Fatal(err)
			}
			r.Header.Set("Answr-Session", c.id)
			return http.DefaultClient.Do(r)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		if _, err := send(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("got %v", err)
		}
		resp, err := send(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var got completion
		if err := json.UnmarshalRead(resp.Body, &got); err != nil {
			t.Fatal(err)
		}
		if n := bookings(fakes); n != 1 || !strings.HasPrefix(got.Choices[0].Message.Content, booked) || got.ID != "chatcmpl-call-1-4" {
			t.Errorf("booked %d times, and got %+v", n, got)
		}
	})

	t.Run("a client that left before its sentence was read", func(t *testing.T) {
		g := readGraph(t, dental+"graph.json")
		e := serve(t, monday, session.New(g, impatient{}, toolsFunc(nil)))
		c := caller{h: e, id: "call-1", messages: []any{said("user", "hello")}}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		r := httptest.NewRequestWithContext(ctx, "POST", "/v1/chat/completions", bytes.NewReader(c.body(t, nil)))
		r.Header.Set("Answr-Session", c.id)
		w := httptest.NewRecorder()
		e.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Errorf("got %d: %s", w.Code, w.Body)
		}
	})

	t.Run("a sentence that can't be read", func(t *testing.T) {
		var log bytes.Buffer
		agent, _ := dentalAgent(t)
		o := monday
		o.Log = slog.New(slog.NewTextHandler(&log, nil))
		e := serve(t, o, agent)
		const secret = "My number is 555 0100" // nlutest doesn't know it, and quotes it in the error
		c := caller{h: e, id: "call-1", messages: []any{said("user", secret)}}
		// Twice: a turn that failed isn't an answer to give again.
		for range 2 {
			w := c.send(t, nil)
			if w.Code != http.StatusInternalServerError {
				t.Fatalf("got %d: %s", w.Code, w.Body)
			}
			wantFailure(t, w, caseError{Code: "engine_error"})
			if strings.Contains(w.Body.String(), "555 0100") {
				t.Errorf("the answer has what the caller said: %s", w.Body)
			}
		}
		if got := log.String(); strings.Contains(got, "555 0100") || strings.Count(got, `reason="the sentence could not be read: the matching model failed"`) != 2 {
			t.Errorf("got the log %s", got)
		}
		// The call never started, so the first message is still to come.
		c.messages = nil
		if got := readCompletion(t, c.send(t, nil)); !strings.HasPrefix(got.content, "Thanks for calling") || got.id != "chatcmpl-call-1-1" {
			t.Errorf("then got %+v", got)
		}
	})

	t.Run("the words behind a yes that can't be read", func(t *testing.T) {
		var log bytes.Buffer
		g := readGraph(t, dental+"graph.json")
		reader, err := nlu.NewReader(g, matches{ // which quotes what it doesn't know: "my number is..."
			"i want a checkup on friday at nine": {"book_visit", 1}, "yes and my number is 555 0100": {"affirm", 1},
		})
		if err != nil {
			t.Fatal(err)
		}
		o := monday
		o.Log = slog.New(slog.NewTextHandler(&log, nil))
		c := caller{id: "call-1", h: serve(t, o, session.New(g, reader, toolsFunc(func() (spec.ToolResult, error) {
			fields := map[string]any{"offer_day": "friday", "offer_time": "10:30"}
			return spec.ToolResult{Call: "c1", Outcome: "taken", Fields: fields}, nil
		})))}
		c.say(t, booking[0])
		c.messages = append(c.messages, said("user", "Yes, and my number is 555 0100"))
		w := c.send(t, nil)
		if got := log.String(); w.Code != http.StatusInternalServerError || !strings.Contains(got, "the matching model failed") ||
			strings.Contains(got+w.Body.String(), "number") {
			t.Errorf("got %d, %s and the log %s", w.Code, w.Body, got)
		}
	})

	t.Run("a session that failed", func(t *testing.T) {
		calls := 0
		g := readGraph(t, dental+"graph.json")
		reader, err := nlu.NewReader(g, matches{"i want a checkup on friday at nine": {"book_visit", 1}})
		if err != nil {
			t.Fatal(err)
		}
		e := serve(t, monday, session.New(g, reader, toolsFunc(func() (spec.ToolResult, error) {
			calls++
			return spec.ToolResult{Call: "c99", Outcome: "open"}, nil
		})))
		c := caller{h: e, id: "call-1", messages: []any{said("user", booking[0])}}
		for _, messages := range [][]any{c.messages, c.messages, nil} {
			c.messages = messages
			if w := c.send(t, nil); w.Code != http.StatusInternalServerError {
				t.Errorf("got %d: %s", w.Code, w.Body)
			}
		}
		if calls != 1 {
			t.Errorf("the tools ran %d times", calls)
		}
	})

	t.Run("the log", func(t *testing.T) {
		var log bytes.Buffer
		agent, _ := dentalAgent(t)
		o := monday
		o.Log = slog.New(slog.NewTextHandler(&log, nil))
		e, err := New([]Agent{{Name: "front-desk", Agent: agent}, {Name: "billing", Agent: agent}}, o)
		if err != nil {
			t.Fatal(err)
		}
		// The time of a log line has three decimals, so it never has this temperature in it.
		extra := map[string]any{"temperature": 0.71828, "user": "Ana", "metadata": map[string]any{"campaign": "winter"}}
		for _, model := range []string{"front-desk", "billing"} {
			c := caller{h: e, id: "to-" + model, messages: []any{said("system", "You are a pirate."), said("user", "yes")}}
			extra["model"] = model
			c.send(t, extra)
			c.send(t, extra)
		}
		for want, times := range map[string]int{
			"field=temperature": 2, "field=user": 2, "field=metadata.campaign": 2, `field="messages with the role system"`: 2,
			"agent=billing field=temperature": 1, "the same messages again": 2,
			"0.71828": 0, "Ana": 0, "winter": 0, "pirate": 0, "yes": 0,
		} {
			if got := strings.Count(log.String(), want); got != times {
				t.Errorf("%q is %d times in the log, want %d:\n%s", want, got, times, log.String())
			}
		}
	})

	t.Run("a check that is retried, and an app with the same words", func(t *testing.T) {
		g := readGraph(t, dental+"graph.json")
		g.Policy.Variety = 0
		rules, err := os.ReadFile(dental + "fake-tools.json")
		if err != nil {
			t.Fatal(err)
		}
		fakes, runner := fakeTools(t, g, rules)
		reader, err := nlu.NewReader(g, matches{
			"i need to move my visit": {"move_visit", 1}, "maria lopez": {"inform", 1}, "friday at two": {"inform", 1}, "yes": {"affirm", 1},
		})
		if err != nil {
			t.Fatal(err)
		}
		c := caller{h: serve(t, monday, session.New(g, reader, runner)), id: "call-1"}
		c.say(t, "I need to move my visit")
		c.say(t, "Maria Lopez")
		script, err := fake.LoadRules(rules)
		if err != nil {
			t.Fatal(err)
		}
		fakes.Tools.Set(fake.Behavior[fake.Rule]{FailNext: providers.KindUnavailable, Script: script})
		const question = "That time is open. Shall I move the visit of Maria Lopez to Friday at two?"
		c.messages = append(c.messages, said("user", "Friday at two"))
		if got := readCompletion(t, c.send(t, nil)).content; got != "One moment, please. "+question {
			t.Fatalf("got %q", got)
		}
		c.messages = append(c.messages, said("assistant", "One moment, please."))
		if got := c.say(t, "yes").content; !strings.HasSuffix(got, question) {
			t.Errorf("a yes to a question that nobody heard got %q", got)
		}
		if got := c.say(t, "yes").content; !strings.HasPrefix(got, "Done!") {
			t.Errorf("a yes to the question got %q", got)
		}
	})

	t.Run("an app that says other words", func(t *testing.T) {
		var log bytes.Buffer
		agent, _ := dentalAgent(t)
		o := monday
		o.Log = slog.New(slog.NewTextHandler(&log, nil))
		e := serve(t, o, agent)
		for _, id := range []string{"call-1", "call-2"} {
			c := caller{h: e, id: id}
			for _, text := range []string{booking[0], "yes", "yes"} {
				c.messages = append(c.messages, said("user", text))
				c.send(t, nil)
				c.messages = append(c.messages, said("assistant", "Un momento, por favor."))
			}
		}
		if got := log.String(); strings.Count(got, "none of the words") != 2 || strings.Contains(got, "momento") {
			t.Errorf("got the log %s", got)
		}
	})

	t.Run("a body over 1 MiB", func(t *testing.T) {
		agent, _ := dentalAgent(t)
		c := caller{h: serve(t, monday, agent), id: "call-1", messages: []any{said("user", strings.Repeat("a", maxBody))}}
		w := c.send(t, nil)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("got %d", w.Code)
		}
		wantFailure(t, w, caseError{Code: "bad_request"})
	})

	t.Run("Reset waits for the turns and forgets the calls", func(t *testing.T) {
		g := readGraph(t, dental+"graph.json")
		reader, err := nlu.NewReader(g, matches{"i want a checkup on friday at nine": {"book_visit", 1}})
		if err != nil {
			t.Fatal(err)
		}
		running := make(chan struct{}, 1)
		var over atomic.Bool
		e := serve(t, monday, session.New(g, reader, toolsFunc(func() (spec.ToolResult, error) {
			running <- struct{}{}
			time.Sleep(50 * time.Millisecond)
			over.Store(true)
			return spec.ToolResult{Call: "c1", Outcome: "open"}, nil
		})))
		c := caller{h: e, id: "call-1", messages: []any{said("user", booking[0])}}
		var wg sync.WaitGroup
		wg.Go(func() { c.send(t, nil) })
		<-running
		e.Reset()
		if !over.Load() {
			t.Error("Reset didn't wait")
		}
		wg.Wait()
		c.messages = nil
		if got := readCompletion(t, c.send(t, nil)); got.id != "chatcmpl-call-1-1" || !strings.HasPrefix(got.content, "Thanks for calling") {
			t.Errorf("then got %+v", got)
		}
	})

	t.Run("bad names", func(t *testing.T) {
		for _, agents := range [][]Agent{{{Name: "front-desk"}, {Name: "front-desk"}}, {{}}} {
			if _, err := New(agents, Options{}); err == nil {
				t.Errorf("%v: no error", agents)
			}
		}
	})
}

// impatient hears a greeting, unless its context is over.
type impatient struct{}

func (impatient) Read(ctx context.Context, _ notes.Call, _ spec.Turn) (spec.Reading, error) {
	return spec.Reading{Intents: []spec.IntentReading{{ID: "greet", Confidence: 1}}, Complete: true}, ctx.Err()
}

func TestHasWordsOf(t *testing.T) {
	const question = "That time is open. What's your name?"
	for _, c := range []struct {
		answer, said string
		want         bool
	}{
		{question, question, true},
		{question, "that TIME", true},
		{question, "That", false},
		{question, "time is", false},
		{question, "time is open", true},
		{question, "One moment. That time", true},
		{question, "What\u2019s your name", true},
		{question, "That is the time", false},
		{question, "One moment, please.", false},
		{question, "", false},
		{"What time?", "so, what time", true},
		{"What time?", "what", false},
		{"Okay.", "OK, okay", true},
		{"¿Qué día le queda bien?", "¿QUÉ DÍA", true},
	} {
		if got := hasWordsOf(c.said, c.answer); got != c.want {
			t.Errorf("%q of %q: got %v", c.said, c.answer, got)
		}
	}
}

type toolsFunc func() (spec.ToolResult, error)

func (f toolsFunc) Run(context.Context, string, spec.Call) (spec.ToolResult, error) { return f() }

// dentalAgent has the classifier of nlutest and fake tools with the rules of the example.
func dentalAgent(t *testing.T) (*session.Agent, *fake.Providers) {
	t.Helper()
	reader, runner, fakes := dentalParts(t, nlutest.Embedder(t))
	return session.New(reader.graph, reader, runner), fakes
}

type graphReader struct {
	*nlu.Reader
	graph *spec.Graph
}

// dentalParts are what the dental agent is made of. It hears with an embedder.
func dentalParts(t *testing.T, hears nlu.Embedder) (graphReader, *tools.Runner, *fake.Providers) {
	t.Helper()
	g := readGraph(t, dental+"graph.json")
	g.Policy.Variety = 0
	rules, err := os.ReadFile(dental + "fake-tools.json")
	if err != nil {
		t.Fatal(err)
	}
	fakes, runner := fakeTools(t, g, rules)
	x, err := nlu.ReadExamples(nlutest.Examples(t))
	if err != nil {
		t.Fatal(err)
	}
	embedder := nlutest.Embedder(t)
	head, err := nlu.Train(t.Context(), embedder, x)
	if err != nil {
		t.Fatal(err)
	}
	matcher, err := nlu.NewMatcher(head, hears)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := nlu.NewReader(g, matcher)
	if err != nil {
		t.Fatal(err)
	}
	return graphReader{reader, g}, runner, fakes
}

func serve(t *testing.T, o Options, a *session.Agent) *Engine {
	t.Helper()
	e, err := New([]Agent{{Name: "front-desk", Agent: a}}, o)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// slow makes every tool wait.
func slow(t *testing.T, fakes *fake.Providers, delayMs int) {
	t.Helper()
	data, err := os.ReadFile(dental + "fake-tools.json")
	if err != nil {
		t.Fatal(err)
	}
	rules, err := fake.LoadRules(data)
	if err != nil {
		t.Fatal(err)
	}
	fakes.Tools.Set(fake.Behavior[fake.Rule]{DelayMs: delayMs, Script: rules})
}

func bookings(fakes *fake.Providers) int {
	n := 0
	for _, r := range fakes.Tools.Requests() {
		if r.Path == "/tools/book_visit" {
			n++
		}
	}
	return n
}

// caller is a client that sends the whole conversation each time.
type caller struct {
	h        http.Handler
	id       string
	stream   bool
	messages []any
}

func said(role, text string) any { return map[string]string{"role": role, "content": text} }

func (c *caller) say(t *testing.T, text string) answered {
	t.Helper()
	c.messages = append(c.messages, said("user", text))
	w := c.send(t, nil)
	if w.Code != http.StatusOK {
		t.Errorf("%q: got %d: %s", text, w.Code, w.Body)
		return answered{}
	}
	var got answered
	if c.stream {
		got = readStream(t, w, false)
	} else {
		got = readCompletion(t, w)
	}
	c.messages = append(c.messages, said("assistant", got.content))
	return got
}

func (c *caller) send(t *testing.T, extra map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	return post(t, c.h, &c.id, c.body(t, extra))
}

func (c *caller) body(t *testing.T, extra map[string]any) []byte {
	t.Helper()
	fields := map[string]any{"model": "front-desk", "stream": c.stream, "messages": c.messages}
	for name, value := range extra {
		fields[name] = value
	}
	data, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// confirming is a caller about to say yes to a booking.
func confirming(t *testing.T, h http.Handler) *caller {
	t.Helper()
	c := &caller{h: h, id: "call-1"}
	for _, text := range booking {
		c.say(t, text)
	}
	c.messages = append(c.messages, said("user", "yes"))
	return c
}
