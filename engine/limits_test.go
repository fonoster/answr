package engine

import (
	"bytes"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fonoster/answr/nlu"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/fake"
	"github.com/fonoster/answr/session"
	"github.com/fonoster/answr/spec"
)

// logTo gives options that log to b, on a clock that only moves by hand.
func logTo(b *bytes.Buffer, now *time.Time) Options {
	return Options{Now: func() time.Time { return *now }, Log: slog.New(slog.NewTextHandler(b, nil))}
}

func start(t *testing.T, h http.Handler, id string) answered {
	t.Helper()
	return readCompletion(t, (&caller{h: h, id: id}).send(t, nil))
}

func TestForget(t *testing.T) {
	// The first answer of a call has the number 1, so a call that was forgotten has it again.
	isNew := func(a answered) bool { return strings.HasSuffix(a.id, "-1") }
	hello := func(t *testing.T, h http.Handler, id string) answered {
		t.Helper()
		c := caller{h: h, id: id, messages: []any{said("user", "hello")}}
		return readCompletion(t, c.send(t, nil))
	}
	greeter := func(t *testing.T) *session.Agent {
		return session.New(readGraph(t, dental+"graph.json"), impatient{}, toolsFunc(nil))
	}

	t.Run("an open call", func(t *testing.T) {
		now := monday.Now()
		e := serve(t, logTo(new(bytes.Buffer), &now), greeter(t))
		start(t, e, "call-1")
		now = now.Add(59 * time.Minute)
		if got := hello(t, e, "call-1"); isNew(got) {
			t.Errorf("forgotten after 59 minutes: %+v", got)
		}
		now = now.Add(59 * time.Minute) // since the last request, not the first
		if got := start(t, e, "call-1"); isNew(got) {
			t.Errorf("forgotten 59 minutes after its last request: %+v", got)
		}
		now = now.Add(time.Hour)
		if got := start(t, e, "call-1"); !isNew(got) {
			t.Errorf("remembered after 1 hour: %+v", got)
		}
	})

	t.Run("a call that is over", func(t *testing.T) {
		agent, _ := dentalAgent(t)
		now := monday.Now()
		e := serve(t, logTo(new(bytes.Buffer), &now), agent)
		c := caller{h: e, id: "call-1"}
		for _, text := range append(booking[:len(booking):len(booking)], "yes") {
			c.say(t, text)
		}
		if got := c.say(t, "no that's all, thanks"); got.status != session.Ended {
			t.Fatalf("got %+v", got)
		}
		open := caller{h: e, id: "call-2"} // so it stays
		start(t, e, open.id)
		open.say(t, booking[0])
		c.messages = append(c.messages, said("user", "yes"))
		now = now.Add(9 * time.Minute)
		wantFailure(t, c.send(t, nil), caseError{Code: "session_ended"})
		now = now.Add(10 * time.Minute)
		c.messages = nil
		if got := readCompletion(t, c.send(t, nil)); !isNew(got) {
			t.Errorf("remembered 10 minutes after the goodbye: %+v", got)
		}
		if got := start(t, e, "call-2"); isNew(got) {
			t.Errorf("an open call was forgotten: %+v", got)
		}
	})

	t.Run("a turn that runs", func(t *testing.T) {
		g := readGraph(t, dental+"graph.json")
		reader, err := nlu.NewReader(g, matches{"i want a checkup on friday at nine": {"book_visit", 1}})
		if err != nil {
			t.Fatal(err)
		}
		running, finish := make(chan struct{}), make(chan struct{})
		now := monday.Now()
		e := serve(t, logTo(new(bytes.Buffer), &now), session.New(g, reader, toolsFunc(func() (spec.ToolResult, error) {
			close(running)
			<-finish
			return spec.ToolResult{Call: "c1", Outcome: "open"}, nil
		})))
		c := caller{h: e, id: "call-1", messages: []any{said("user", booking[0])}}
		start(t, e, c.id)
		var wg sync.WaitGroup
		wg.Go(func() { c.send(t, nil) })
		<-running
		now = now.Add(2 * time.Hour)
		start(t, e, "call-2")
		close(finish)
		wg.Wait()
		if got := start(t, e, "call-1"); isNew(got) {
			t.Errorf("forgotten during its turn: %+v", got)
		}
	})

	t.Run("too many calls", func(t *testing.T) {
		now := monday.Now()
		e := serve(t, logTo(new(bytes.Buffer), &now), greeter(t))
		start(t, e, "first")
		now = now.Add(time.Minute)
		for i := range maxCalls - 1 {
			start(t, e, fmt.Sprint(i))
		}
		one := caller{h: e, id: "one-more"}
		for range 2 {
			w := one.send(t, nil)
			if w.Code != http.StatusServiceUnavailable {
				t.Fatalf("got %d: %s", w.Code, w.Body)
			}
			wantFailure(t, w, caseError{Code: "too_many_sessions"})
		}
		if got := hello(t, e, "0"); isNew(got) {
			t.Errorf("an open call was forgotten: %+v", got)
		}
		now = now.Add(59 * time.Minute) // an hour after the first one
		start(t, e, "one-more")
	})

	t.Run("a call that is over makes room", func(t *testing.T) {
		agent, _ := dentalAgent(t)
		now := monday.Now()
		e := serve(t, logTo(new(bytes.Buffer), &now), agent)
		c := caller{h: e, id: "over"}
		for _, text := range append(booking[:len(booking):len(booking)], "yes", "no that's all, thanks") {
			c.say(t, text)
		}
		for i := range maxCalls {
			start(t, e, fmt.Sprint(i))
		}
	})

	t.Run("a call that never started", func(t *testing.T) {
		now := monday.Now()
		e := serve(t, logTo(new(bytes.Buffer), &now), greeter(t))
		c := caller{h: e, id: "call-1", messages: []any{said("user", strings.Repeat("a", maxSentence+1))}}
		wantFailure(t, c.send(t, nil), caseError{Code: "bad_request", Param: "messages"})
		if len(e.calls.byID) != 0 {
			t.Errorf("it keeps %d calls", len(e.calls.byID))
		}
	})
}

func TestToolLog(t *testing.T) {
	var log bytes.Buffer
	now := monday.Now()
	agent, fakes := dentalAgent(t)
	c := confirming(t, serve(t, logTo(&log, &now), agent))
	const body = "the diary is on fire"
	fakes.Tools.Set(fake.Behavior[fake.Rule]{Script: []fake.Rule{{Tool: "book_visit", Status: 503, Text: body}}})
	c.send(t, nil)
	const want = `level=WARN msg="a tool failed" agent=front-desk session=call-1 call=c2 ` +
		`reason="tool \"book_visit\": HTTP 503: no outcome fits, and the answer isn't JSON"`
	if got := log.String(); strings.Count(got, want) != 2 || strings.Count(got, "a tool failed") != 2 {
		t.Errorf("want two of\n%s\ngot\n%s", want, got)
	}
	for _, hidden := range []string{"friday", "Friday", "Ana", "Perez", body} {
		if strings.Contains(log.String(), hidden) {
			t.Errorf("the log has %q:\n%s", hidden, log.String())
		}
	}
}

// A tool of the client answers without an error, and only the state machine sees that it can't use the answer.
func TestToolLogOfBrokenAnswer(t *testing.T) {
	for reason, answer := range map[string]spec.ToolResult{
		"its outcome or its fields aren't what the agent declares": {Call: "c1", Outcome: "blursday"},
		"it says so": {Call: "c1", Outcome: "error"},
	} {
		var log bytes.Buffer
		now := monday.Now()
		g := readGraph(t, dental+"graph.json")
		reader, err := nlu.NewReader(g, matches{"i want a checkup on friday at nine": {"book_visit", 1}})
		if err != nil {
			t.Fatal(err)
		}
		e := serve(t, logTo(&log, &now), session.New(g, reader, toolsFunc(func() (spec.ToolResult, error) { return answer, nil })))
		c := caller{h: e, id: "call-1", messages: []any{said("user", booking[0])}}
		if w := c.send(t, nil); w.Code != http.StatusOK {
			t.Fatalf("got %d: %s", w.Code, w.Body)
		}
		// Once for the call, and once for its retry.
		want := `msg="a tool failed" agent=front-desk session=call-1 call=c1 reason="` + reason + `"`
		if got := log.String(); strings.Count(got, want) != 2 || strings.Contains(got, "blursday") {
			t.Errorf("logged %s", got)
		}
	}
}

// A turn can fail after one of its tools did.
func TestToolLogOfFailedTurn(t *testing.T) {
	var log bytes.Buffer
	now := monday.Now()
	g := readGraph(t, dental+"graph.json")
	reader, err := nlu.NewReader(g, matches{"i want a checkup on friday at nine": {"book_visit", 1}})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	e := serve(t, logTo(&log, &now), session.New(g, reader, toolsFunc(func() (spec.ToolResult, error) {
		if calls++; calls == 1 {
			return spec.ToolResult{Call: "c1", Outcome: "error"}, fmt.Errorf("no answer in time")
		}
		return spec.ToolResult{Call: "c99", Outcome: "open"}, nil
	})))
	c := caller{h: e, id: "call-1", messages: []any{said("user", booking[0])}}
	if w := c.send(t, nil); w.Code != http.StatusInternalServerError {
		t.Fatalf("got %d: %s", w.Code, w.Body)
	}
	if got := log.String(); strings.Count(got, `msg="a tool failed" agent=front-desk session=call-1 call=c1 reason="no answer in time"`) != 1 {
		t.Errorf("got the log\n%s", got)
	}
}

func TestIgnoredFields(t *testing.T) {
	var log bytes.Buffer
	now := monday.Now()
	agent := session.New(readGraph(t, dental+"graph.json"), impatient{}, toolsFunc(nil))
	e, err := New([]Agent{{Name: "front-desk", Agent: agent}, {Name: "billing", Agent: agent}}, logTo(&log, &now))
	if err != nil {
		t.Fatal(err)
	}
	extra := map[string]any{strings.Repeat("ñ", 1000): 1}
	for i := range 999 {
		extra[fmt.Sprintf("field-%d", i)] = 1
	}
	c := caller{h: e, id: "call-1"}
	for range 2 {
		c.send(t, extra)
	}
	if got := strings.Count(log.String(), "msg=\"ignoring "); got != 101 {
		t.Errorf("%d lines, want 101", got)
	}
	if got := strings.Count(log.String(), "more fields"); got != 1 {
		t.Errorf("%d lines say that there are more", got)
	}

	log.Reset()
	other := caller{h: e, id: "call-2"}
	other.send(t, map[string]any{"model": "billing", strings.Repeat("ñ", 1000): 1})
	if got := log.String(); strings.Count(got, "\n") != 1 || strings.Count(got, "ñ") != 80 {
		t.Errorf("a long name for another agent: got %s", got)
	}
}

func TestUnknownCall(t *testing.T) {
	var log bytes.Buffer
	now := monday.Now()
	e := serve(t, logTo(&log, &now), session.New(readGraph(t, dental+"graph.json"), impatient{}, toolsFunc(nil)))
	const warning = `level=WARN msg="a new session with an earlier conversation: it starts from the beginning" agent=front-desk session=call-2`
	greeted := caller{h: e, id: "call-1", messages: []any{said("assistant", "Hello?"), said("user", "hello")}}
	greeted.send(t, nil)
	if log.Len() != 0 {
		t.Errorf("a greeting and one sentence: got the log %s", log.String())
	}
	halfway := caller{h: e, id: "call-2", messages: []any{said("user", "hi"), said("assistant", "Hello?"), said("user", "hello")}}
	halfway.say(t, "hello")
	halfway.say(t, "hello")
	if got := log.String(); strings.Count(got, warning) != 1 || strings.Count(got, "earlier conversation") != 1 {
		t.Errorf("got the log %s", got)
	}
}

func TestCallID(t *testing.T) {
	// keys are the Idempotency-Keys of a call that asks about a day, twice because the first try fails.
	keys := func(t *testing.T, e *Engine, fakes *fake.Providers) []string {
		t.Helper()
		slow(t, fakes, 0)
		rules := fakes.Tools
		before := len(rules.Requests())
		fakes.Tools.Set(fake.Behavior[fake.Rule]{FailNext: providers.KindUnavailable, Script: []fake.Rule{{Tool: "check_availability", Outcome: "open"}}})
		c := caller{h: e, id: "call-1"}
		c.say(t, booking[0])
		var out []string
		for _, r := range rules.Requests()[before:] {
			out = append(out, r.Headers.Get("Idempotency-Key"))
		}
		if len(out) != 2 || out[0] != out[1] {
			t.Fatalf("a check and its retry have the keys %q", out)
		}
		return out[:1]
	}
	agent, fakes := dentalAgent(t)

	t.Run("a new id for each start", func(t *testing.T) {
		var log bytes.Buffer
		now := monday.Now()
		o, n := logTo(&log, &now), 0
		o.CallID = func(key string) string { n++; return fmt.Sprintf("%s-%d", key, n) }
		e := serve(t, o, agent)
		first := keys(t, e, fakes)
		now = now.Add(time.Hour)
		second := keys(t, e, fakes)
		if first[0] != `"call-1-1/c1"` || second[0] != `"call-1-2/c1"` {
			t.Errorf("got %q and %q", first, second)
		}
		if got := log.String(); !strings.Contains(got, "session=call-1 ") || strings.Contains(got, "call-1-1") {
			t.Errorf("the log has another key than the client's: %s", got)
		}
	})

	t.Run("the key itself", func(t *testing.T) {
		if got := keys(t, serve(t, monday, agent), fakes); got[0] != `"call-1/c1"` {
			t.Errorf("got %q", got)
		}
	})

	t.Run("an id that can't be sent", func(t *testing.T) {
		o := monday
		o.CallID = func(string) string { return `"` }
		c := caller{h: serve(t, o, agent), id: "call-1"}
		w := c.send(t, nil)
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("got %d", w.Code)
		}
		wantFailure(t, w, caseError{Code: "engine_error"})
	})
}
