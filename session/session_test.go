package session_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fonoster/answr/evals"
	"github.com/fonoster/answr/internal/jsonpatch"
	"github.com/fonoster/answr/internal/nlutest"
	"github.com/fonoster/answr/nlu"
	"github.com/fonoster/answr/notes"
	"github.com/fonoster/answr/providers/fake"
	"github.com/fonoster/answr/session"
	"github.com/fonoster/answr/spec"
)

func TestSession(t *testing.T) {
	embedder := nlutest.Embedder(t)
	b := bundle(t, embedder)

	t.Run("a scenario, with the exact events and effects", func(t *testing.T) {
		tools := dentalTools(t, b)
		var watched []session.Step
		s, r := start(t, load(t, b, embedder), session.Options{
			Date: "2026-12-21", Seed: 7, Tools: tools.run, Watch: func(step session.Step) { watched = append(watched, step) },
		})
		steps := r.Steps
		for _, text := range scenario {
			steps = append(steps, hear(t, s, text).Steps...)
		}
		want := []string{
			`{"type":"start","date":"2026-12-21","seed":7}`,
			`  {"type":"say","line":"greeting","text":"Thanks for calling Bright Smile Dental. How can I help you?"}`,
			`{"type":"heard","text":"I want a checkup on Friday at nine","reading":{"intents":[{"id":"book_visit","confidence":1}],"values":[{"entity":"service","value":"checkup"},{"entity":"time","value":"09:00"},{"entity":"weekday","value":"friday"}],"complete":true,"aside":false}}`,
			`  {"type":"call","call":"c1","tool":"check_availability","arguments":{"day":"friday","time":"09:00"}}`,
			`{"type":"tool_result","call":"c1","outcome":"taken","fields":{"offer_day":"friday","offer_time":"10:30"}}`,
			`  {"type":"say","line":"book_visit.check_availability.taken","values":{"offer_day":"friday","offer_time":"10:30"},"text":"Sorry, that time is taken. The closest I have is Friday at ten thirty. Would that work?"}`,
			`{"type":"heard","text":"yeah that works","reading":{"intents":[{"id":"affirm","confidence":1}],"complete":true,"aside":false}}`,
			`  {"type":"say","line":"book_visit.name","text":"What's your first and last name?"}`,
			`{"type":"heard","text":"My name is Bob Smith","reading":{"intents":[{"id":"inform","confidence":1}],"values":[{"entity":"person_name","value":"Bob Smith"}],"complete":true,"aside":false}}`,
			`  {"type":"say","line":"book_visit.confirm","values":{"day":"friday","service":"checkup","time":"10:30"},"text":"So that's a checkup on Friday at ten thirty. Shall I book it?"}`,
			`{"type":"heard","text":"yep","reading":{"intents":[{"id":"affirm","confidence":1}],"complete":true,"aside":false}}`,
			`  {"type":"call","call":"c2","tool":"book_visit","arguments":{"day":"friday","name":"Bob Smith","service":"checkup","time":"10:30"}}`,
			`{"type":"tool_result","call":"c2","outcome":"booked"}`,
			`  {"type":"say","line":"book_visit.do_book_visit.booked","values":{"day":"friday","time":"10:30"},"text":"You're all set for Friday at ten thirty. If you're new here, please come ten minutes early to fill in a form."}`,
			`  {"type":"say","line":"common.anything_else","text":"Is there anything else I can help you with?"}`,
		}
		if got := written(t, steps); !slices.Equal(got, want) {
			t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
		if !reflect.DeepEqual(watched, steps) {
			t.Errorf("Watch got\n%s", strings.Join(written(t, watched), "\n"))
		}
	})

	t.Run("another model", func(t *testing.T) {
		other := otherModel{embedder}
		for name, c := range map[string]struct {
			bundle *spec.Bundle
			given  nlu.Embedder
		}{
			"the head":     {rewritten(t, b, other.Model()), other},
			"the manifest": {rewritten(t, b, other.Model()), embedder},
			"both":         {b, other},
		} {
			if _, err := session.Load(c.bundle, c.given, nil); !errors.Is(err, nlu.ErrOtherModel) {
				t.Errorf("%s: got %v", name, err)
			}
		}
	})

	t.Run("Watch gets the call before the tool answers", func(t *testing.T) {
		const delay = 200
		tools := dentalTools(t, b)
		tools.delay = delay * time.Millisecond
		var at []time.Time
		s, _ := start(t, load(t, b, embedder), session.Options{
			Date: "2026-12-21", Tools: tools.run, Watch: func(session.Step) { at = append(at, time.Now()) },
		})
		hear(t, s, scenario[0])
		if len(at) != 3 || at[2].Sub(at[1]) < delay*time.Millisecond {
			t.Errorf("got steps at %v", at)
		}
	})

	t.Run("the context ends during the booking", func(t *testing.T) {
		tools := dentalTools(t, b)
		ctx, cancel := context.WithCancel(t.Context())
		s, _ := start(t, load(t, b, embedder), with(func(toolCtx context.Context, c spec.Call) (spec.ToolResult, error) {
			if c.Tool == "book_visit" {
				cancel()
			}
			if err := toolCtx.Err(); err != nil {
				return session.NoResult(c, err)
			}
			return tools.run(toolCtx, c)
		}))
		for _, text := range scenario[:3] {
			hear(t, s, text)
		}
		r, err := s.Hear(ctx, notes.Words{Text: scenario[3], Final: true})
		if err != nil || !strings.HasPrefix(r.Text(), "You're all set for Friday at ten thirty.") {
			t.Errorf("got %q and %v", r.Text(), err)
		}
		if booked := tools.count("book_visit"); booked != 1 {
			t.Errorf("booked %d times", booked)
		}
		if r := hear(t, s, "bye"); s.Status() != session.Ended || r.Text() != "Thanks for calling. Have a great day!" {
			t.Errorf("then got %q and %s", r.Text(), s.Status())
		}
	})

	t.Run("a reader that fails once", func(t *testing.T) {
		flaky := &flakyEmbedder{Embedder: embedder}
		s, _ := start(t, load(t, b, flaky), dentalTools(t, b).options())
		hear(t, s, scenario[0])
		flaky.fails.Store(true)
		if r, err := s.Hear(t.Context(), notes.Words{Text: scenario[1], Final: true}); !errors.Is(err, errFlaky) || len(r.Steps) > 0 {
			t.Errorf("got %q and %v", r.Text(), err)
		}
		if got := hear(t, s, scenario[1]).Text(); !strings.HasPrefix(got, "What's your first and last name?") {
			t.Errorf("got %q", got)
		}
	})

	t.Run("a sentence off the map", func(t *testing.T) {
		s, _ := start(t, load(t, b, embedder), dentalTools(t, b).options())
		r, failed := hear(t, s, "can I bring my parrot?"), true
		if len(r.Steps) != 2 || !reflect.DeepEqual(r.Steps[1].Event, spec.LiveDone{Failed: &failed}) || !strings.HasPrefix(r.Text(), "Sorry, I didn't catch that.") {
			t.Errorf("got %q in %d steps", r.Text(), len(r.Steps))
		}
		if got := hear(t, s, scenario[0]).Text(); !strings.HasPrefix(got, "Sorry, that time is taken.") {
			t.Errorf("then got %q", got)
		}
	})

	t.Run("a tool that fails", func(t *testing.T) {
		s, _ := start(t, load(t, b, embedder), (&dentalResults{Tools: noResults}).options())
		r := hear(t, s, scenario[0])
		if !strings.Contains(r.Text(), "I can't reach our system right now.") || s.Status() != session.Open {
			t.Errorf("got %q and %s", r.Text(), s.Status())
		}
		if err := r.Steps[1].Err; !errors.Is(err, errNoResult) {
			t.Errorf("got the error %v", err)
		}
	})

	t.Run("a result that the state machine refuses", func(t *testing.T) {
		calls := 0
		s, _ := start(t, load(t, b, embedder), with(func(context.Context, spec.Call) (spec.ToolResult, error) {
			calls++
			return spec.ToolResult{Call: "c99", Outcome: "open"}, nil
		}))
		r, err := s.Hear(t.Context(), notes.Words{Text: scenario[0], Final: true})
		if err == nil || !strings.Contains(err.Error(), `"c99"`) || len(r.Steps) != 1 || s.Status() != session.Failed {
			t.Errorf("got %d steps, %v and the status %s", len(r.Steps), err, s.Status())
		}
		if r, again := s.Hear(t.Context(), notes.Words{Text: scenario[0], Final: true}); again != err || len(r.Steps) > 0 || calls != 1 {
			t.Errorf("then got %q, %v and %d calls", r.Text(), again, calls)
		}
	})

	t.Run("a turn that waits for its host to run the tools", func(t *testing.T) {
		direct, _ := start(t, load(t, b, embedder), dentalTools(t, b).options())
		s, _ := start(t, load(t, b, embedder), session.Options{Date: "2026-12-21"})
		tools := dentalTools(t, b)
		for _, text := range scenario {
			got := hear(t, s, text)
			for {
				call, waits := s.Waiting()
				if !waits {
					break
				}
				if _, err := s.Hear(t.Context(), notes.Words{Text: "bye", Final: true}); err != session.ErrWaiting {
					t.Errorf("heard a sentence while it waits: %v", err)
				}
				if _, err := s.Answer(t.Context(), spec.ToolResult{Call: "c99", Outcome: "open"}, nil); err == nil {
					t.Error("took the result of another call")
				}
				r, err := s.Answer(t.Context(), must(tools.run(t.Context(), call)), nil)
				if err != nil {
					t.Fatal(err)
				}
				got.Steps = append(got.Steps, r.Steps...)
			}
			if want := hear(t, direct, text); !reflect.DeepEqual(got, want) {
				t.Errorf("%q: got\n%s\nwant\n%s", text, strings.Join(written(t, got.Steps), "\n"), strings.Join(written(t, want.Steps), "\n"))
			}
		}
		if n := tools.count("book_visit"); n != 1 {
			t.Errorf("booked %d times", n)
		}
	})

	t.Run("calls that never stop", func(t *testing.T) {
		n := 0
		a := session.New(graph(t, "testdata/loop.json"), reads("loop"))
		o := with(func(_ context.Context, c spec.Call) (spec.ToolResult, error) {
			n++
			return spec.ToolResult{Call: c.Call, Outcome: "done", Fields: map[string]any{"value": strconv.Itoa(n)}}, nil
		})
		o.Context = spec.Values{"a": "0"}
		s, _ := start(t, a, o)
		r, err := s.Hear(t.Context(), notes.Words{Text: "go"})
		if err == nil || !strings.Contains(err.Error(), "more than 100 events") || n != 100 || len(r.Steps) != 101 {
			t.Fatalf("got %d calls, %d steps and %v", n, len(r.Steps), err)
		}
		if _, again := s.Hear(t.Context(), notes.Words{Text: "go"}); again != err || n != 100 || s.Status() != session.Failed {
			t.Errorf("then got %v, %d calls and %s", again, n, s.Status())
		}
	})

	t.Run("the end", func(t *testing.T) {
		s, _ := start(t, load(t, b, embedder), dentalTools(t, b).options())
		if s.Status() != session.Open {
			t.Errorf("got %s", s.Status())
		}
		hear(t, s, "bye")
		if _, err := s.Hear(t.Context(), notes.Words{Text: "bye", Final: true}); s.Status() != session.Ended || err != session.ErrOver {
			t.Errorf("got %s and %v", s.Status(), err)
		}
	})

	t.Run("bad options", func(t *testing.T) {
		a := load(t, b, embedder)
		for _, o := range []session.Options{
			{},
			{Date: "2026-02-30"},
		} {
			if _, _, err := a.Start(t.Context(), o); err == nil {
				t.Errorf("%+v started", o)
			}
		}
	})

	t.Run("today", func(t *testing.T) {
		now := time.Date(2026, 12, 22, 3, 0, 0, 0, time.UTC)
		for zone, want := range map[string]string{"America/New_York": "2026-12-21", "": "2026-12-22"} {
			g := *b.Graph
			g.Agent.Timezone = zone
			if got, err := session.New(&g, nil).Today(now); err != nil || got != want {
				t.Errorf("%q: got %s and %v, want %s", zone, got, err, want)
			}
		}
	})

	t.Run("many at once", func(t *testing.T) {
		tools := dentalTools(t, b)
		a := load(t, b, embedder)
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				s, _, err := a.Start(t.Context(), tools.options())
				if err != nil {
					t.Error(err)
					return
				}
				var last session.Reply
				for _, text := range scenario {
					if last, err = s.Hear(t.Context(), notes.Words{Text: text, Final: true}); err != nil {
						t.Error(err)
						return
					}
				}
				if !strings.HasPrefix(last.Text(), "You're all set for Friday at ten thirty.") {
					t.Errorf("got %q", last.Text())
				}
			})
		}
		wg.Wait()
		if booked := tools.count("book_visit"); booked != 8 {
			t.Errorf("booked %d times", booked)
		}
	})
}

// TestReplay replays the notes of a whole booking. The caller says the first sentence again because the offer never
// reached them.
func TestReplay(t *testing.T) {
	embedder := nlutest.Embedder(t)
	b := bundle(t, embedder)
	tools := dentalTools(t, b)
	s, _ := start(t, load(t, b, embedder), tools.options())
	var want []spec.Event
	for i, w := range []notes.Words{
		{Text: scenario[0], Final: true},
		{Text: scenario[0], Final: true, Unheard: true},
		{Text: scenario[1], Final: true},
		{Text: scenario[2], Final: true},
		{Text: scenario[3], Final: true},
	} {
		r, err := s.Hear(t.Context(), w)
		if err != nil {
			t.Fatalf("sentence %d: %v", i, err)
		}
		for _, step := range r.Steps {
			if h, ok := step.Event.(spec.Heard); ok {
				want = append(want, h)
			}
		}
	}
	if booked := tools.count("book_visit"); booked != 1 || len(want) != 5 {
		t.Fatalf("booked %d times in %d turns", booked, len(want))
	}

	written, err := json.Marshal(s.Notes())
	if err != nil {
		t.Fatal(err)
	}
	var read []notes.Note
	if err := json.Unmarshal(written, &read, json.RejectUnknownMembers(true)); err != nil {
		t.Fatal(err)
	}
	for n := range 2 {
		var got []spec.Event
		var c notes.Call
		for _, note := range read {
			var h *spec.Heard
			if c, h, _ = notes.Next(c.With(note), note.At); h != nil {
				got = append(got, *h)
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("replay %d: got\n%+v\nwant\n%+v", n+1, got, want)
		}
	}

	for _, unknown := range []string{
		`[{"by":"typed","when":1,"words":{"text":"yes"}}]`,
		`[{"by":"typed","words":{"text":"yes","sure":true}}]`,
		`[{"by":"intent","reading":{"intents":[],"complete":true,"aside":false,"sure":true}}]`,
	} {
		if err := json.Unmarshal([]byte(unknown), &read, json.RejectUnknownMembers(true)); err == nil {
			t.Errorf("%s was read", unknown)
		}
	}
}

func TestFailedSentence(t *testing.T) {
	embedder := nlutest.Embedder(t)
	b := bundle(t, embedder)
	flaky := &flakyEmbedder{Embedder: embedder}
	s, _ := start(t, load(t, b, flaky), dentalTools(t, b).options())
	flaky.fails.Store(true)
	if _, err := s.Hear(t.Context(), notes.Words{Text: scenario[0], Final: true}); !errors.Is(err, errFlaky) || len(s.Notes()) != 0 {
		t.Errorf("got %v and the notes %+v", err, s.Notes())
	}
	hear(t, s, scenario[0])
	got := s.Notes()
	if len(got) != 2 || got[0].By != notes.Typed || got[0].Words.Text != scenario[0] || got[1].By != notes.Intent || got[1].About != 1 {
		t.Errorf("got the notes %+v", got)
	}
}

// TestNotComplete keeps what was said while the caller goes on, and the state machine hears nothing.
func TestNotComplete(t *testing.T) {
	s, _ := start(t, session.New(graph(t, "testdata/loop.json"), partial{}), session.Options{Date: "2026-12-21"})
	r, err := s.Hear(t.Context(), notes.Words{Text: "go"})
	if err != nil || len(r.Steps) != 0 || len(s.Notes()) != 2 {
		t.Errorf("got %d steps, %v and the notes %+v", len(r.Steps), err, s.Notes())
	}
}

// scenario is book-taken-offer-accepted, of examples/dental/agent.yaml.
var scenario = []string{"I want a checkup on Friday at nine", "yeah that works", "My name is Bob Smith", "yep"}

func with(tools evals.Tools) session.Options {
	return session.Options{Date: "2026-12-21", Tools: tools}
}

func must(r spec.ToolResult, _ error) spec.ToolResult { return r }

// reads is an understander that finds the same intent in every sentence.
type reads string

func (r reads) Read(context.Context, notes.Call, spec.Turn) (spec.Reading, error) {
	return spec.Reading{Intents: []spec.IntentReading{{ID: string(r), Confidence: 1}}, Complete: true}, nil
}

// partial is an understander that always waits for more words.
type partial struct{}

func (partial) Read(context.Context, notes.Call, spec.Turn) (spec.Reading, error) {
	return spec.Reading{Intents: []spec.IntentReading{{ID: "loop", Confidence: 1}}}, nil
}

type otherModel struct{ nlu.Embedder }

func (o otherModel) Model() spec.MatchModel {
	m := o.Embedder.Model()
	m.ID = "test/other@1"
	return m
}

var errFlaky = errors.New("failed once")

type flakyEmbedder struct {
	nlu.Embedder
	fails atomic.Bool
}

func (f *flakyEmbedder) Embed(ctx context.Context, clean string) ([]float32, error) {
	if f.fails.Swap(false) {
		return nil, errFlaky
	}
	return f.Embedder.Embed(ctx, clean)
}

func graph(t *testing.T, path string) *spec.Graph {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	g, err := spec.ParseGraph(data)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// bundle is the dental agent with the phrasings of nlutest.
func bundle(t *testing.T, e nlu.Embedder) *spec.Bundle {
	t.Helper()
	head, err := nlutest.Head(t).Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return rewritten(t, &spec.Bundle{Examples: nlutest.Examples(t), Head: head}, e.Model())
}

// rewritten is a bundle whose manifest names a model.
func rewritten(t *testing.T, b *spec.Bundle, m spec.MatchModel) *spec.Bundle {
	t.Helper()
	g, err := os.ReadFile("../examples/dental/graph.json")
	if err != nil {
		t.Fatal(err)
	}
	if g, err = jsonpatch.Apply(g, jsonpatch.Patch{Op: "replace", Path: "/policy/variety", Value: 0}); err != nil {
		t.Fatal(err)
	}
	data, err := spec.WriteBundle(map[string][]byte{
		"graph.json": g, "nlu/examples.json": b.Examples, "nlu/head.safetensors": b.Head,
	}, m)
	if err != nil {
		t.Fatal(err)
	}
	out, err := spec.ReadBundle(data)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// dentalResults are the tools of the dental agent, which pretend as its file says.
type dentalResults struct {
	evals.Tools
	delay time.Duration
	mu    sync.Mutex
	calls []spec.Call
}

func (d *dentalResults) run(ctx context.Context, c spec.Call) (spec.ToolResult, error) {
	d.mu.Lock()
	d.calls = append(d.calls, c)
	d.mu.Unlock()
	time.Sleep(d.delay)
	return d.Tools(ctx, c)
}

func (d *dentalResults) options() session.Options { return with(d.run) }

func (d *dentalResults) count(tool string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := 0
	for _, c := range d.calls {
		if c.Tool == tool {
			n++
		}
	}
	return n
}

var errNoResult = errors.New("nobody answers")

func noResults(_ context.Context, c spec.Call) (spec.ToolResult, error) {
	return session.NoResult(c, errNoResult)
}

func dentalTools(t *testing.T, b *spec.Bundle) *dentalResults {
	t.Helper()
	data, err := os.ReadFile("../examples/dental/agent.yaml")
	if err != nil {
		t.Fatal(err)
	}
	a, err := spec.ParseAgent(data)
	if err != nil {
		t.Fatal(err)
	}
	tools, err := evals.Pretend(b.Graph, a.Evals.ToolResults)
	if err != nil {
		t.Fatal(err)
	}
	return &dentalResults{Tools: tools}
}

func startFakes(t *testing.T) *fake.Providers {
	t.Helper()
	fakes, err := fake.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fakes.Close() })
	return fakes
}

func load(t *testing.T, b *spec.Bundle, e nlu.Embedder) *session.Agent {
	t.Helper()
	a, err := session.Load(b, e, nil)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func start(t *testing.T, a *session.Agent, o session.Options) (*session.Session, session.Reply) {
	t.Helper()
	s, r, err := a.Start(t.Context(), o)
	if err != nil {
		t.Fatal(err)
	}
	return s, r
}

func hear(t *testing.T, s *session.Session, text string) session.Reply {
	t.Helper()
	r, err := s.Hear(t.Context(), notes.Words{Text: text, Final: true})
	if err != nil {
		t.Fatalf("%q: %v", text, err)
	}
	return r
}

// written has the JSON of each event, and of its effects after two spaces. Every confidence is 1, since it depends on the
// classifier.
func written(t *testing.T, steps []session.Step) []string {
	t.Helper()
	var out []string
	add := func(before string, v any) {
		data, err := json.Marshal(v, json.Deterministic(true))
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, before+string(data))
	}
	for _, step := range steps {
		if step.Err != nil {
			t.Errorf("a step has the error %v", step.Err)
		}
		event := step.Event
		if h, ok := event.(spec.Heard); ok {
			h.Reading.Intents = slices.Clone(h.Reading.Intents)
			for i := range h.Reading.Intents {
				h.Reading.Intents[i].Confidence = 1
			}
			event = h
		}
		add("", event)
		for _, effect := range step.Effects {
			add("  ", effect)
		}
	}
	return out
}
