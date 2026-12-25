package record_test

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/fonoster/answr/core"
	"github.com/fonoster/answr/notes"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/record"
	"github.com/fonoster/answr/session"
	"github.com/fonoster/answr/spec"
)

// readings are what the sentences of these calls mean.
var readings = map[string]string{
	"Book Friday at nine":    `{"intents":[{"id":"book","confidence":0.97}],"values":[{"entity":"weekday","value":"friday"},{"entity":"time","value":"09:00"}],"complete":true,"aside":false}`,
	"Book Friday":            `{"intents":[{"id":"book","confidence":0.9}],"values":[{"entity":"weekday","value":"friday"}],"complete":false,"aside":false}`,
	"yes":                    `{"intents":[{"id":"affirm","confidence":0.99}],"complete":true,"aside":false}`,
	"no thanks":              `{"intents":[{"id":"deny","confidence":0.98}],"complete":true,"aside":false}`,
	"Ana Perez":              `{"intents":[{"id":"inform","confidence":0.8}],"values":[{"entity":"person_name","value":"Ana Perez"}],"complete":true,"aside":false}`,
	"Make it eleven":         `{"intents":[{"id":"inform","confidence":0.8}],"values":[{"entity":"time","value":"11:00"}],"complete":true,"aside":false}`,
	"Can I bring my parrot?": `{"intents":[{"id":"off_map","confidence":0.7}],"complete":true,"aside":false}`,
}

type reader struct{}

func (reader) Read(_ context.Context, c notes.Call, _ spec.Turn) (r spec.Reading, err error) {
	text, ok := readings[c.Words().Text]
	if !ok {
		return r, fmt.Errorf("no reading for %q", c.Words().Text)
	}
	return r, json.Unmarshal([]byte(text), &r)
}

type toolsFunc func(spec.Call) (spec.ToolResult, error)

func (f toolsFunc) Run(_ context.Context, _ string, c spec.Call) (spec.ToolResult, error) {
	return f(c)
}

// clinic has Friday at half past ten, and at eleven.
func clinic(c spec.Call) (spec.ToolResult, error) {
	switch {
	case c.Tool == "book":
		return spec.ToolResult{Call: c.Call, Outcome: "booked"}, nil
	case c.Arguments["time"] == "09:00":
		return spec.ToolResult{Call: c.Call, Outcome: "taken", Fields: map[string]any{"day": "friday", "time": "10:30"}}, nil
	}
	return spec.ToolResult{Call: c.Call, Outcome: "open"}, nil
}

type llmFunc func() (providers.Completion, error)

func (f llmFunc) Complete(context.Context, providers.Request) (providers.Completion, error) {
	return f()
}

// call is a call that is recorded. Every look at its clock takes a second.
type call struct {
	*testing.T
	*session.Session
	record *record.Call
}

func begin(t *testing.T, tools toolsFunc, llm providers.LLM, change func(*spec.Graph)) call {
	t.Helper()
	data, err := os.ReadFile("../spec/conformance/graphs/visits.json")
	if err != nil {
		t.Fatal(err)
	}
	g, err := spec.ParseGraph(data)
	if err != nil {
		t.Fatal(err)
	}
	if change != nil {
		change(g)
	}
	now := time.Date(2026, 12, 21, 9, 59, 59, 0, time.FixedZone("", -4*60*60))
	r := record.New(record.Options{
		Session: "s1", Agent: "front-desk", Bundle: &spec.Bundle{Graph: g, Digest: "sha256:abc"},
		Now: func() time.Time { now = now.Add(time.Second); return now },
	})
	a := session.New(g, reader{}, tools)
	if llm != nil {
		a = a.WithLive(llm, spec.Live{LLM: "fake/fake", SystemPrompt: "You are a clinic."})
	}
	s, _, err := a.Start(t.Context(), session.Options{ID: "s1", Date: "2026-12-21", Watch: r.Watch})
	if err != nil {
		t.Fatal(err)
	}
	return call{t, s, r}
}

func (c call) hear(texts ...string) {
	c.Helper()
	for _, text := range texts {
		c.words(notes.Words{Text: text, Final: true})
	}
}

func (c call) words(w notes.Words) {
	c.Helper()
	if _, err := c.Hear(c.Context(), w); err != nil {
		c.Fatalf("%q: %v", w.Text, err)
	}
}

// vcon gives the record, once it is valid on the schema of the draft.
func (c call) vcon() record.VCon {
	c.Helper()
	v := c.record.VCon(c.Session)
	if err := valid(c.T, v); err != nil {
		c.Errorf("not a valid vCon: %v", err)
	}
	return v
}

// valid checks a vCon against vcon_json_schema.json of draft-ietf-vcon-vcon-core-04, which is also what Fonoster pins.
func valid(t *testing.T, v any) error {
	t.Helper()
	file, err := os.Open("testdata/vcon-core-04.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	doc, err := jsonschema.UnmarshalJSON(file)
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	if err := c.AddResource("vcon.json", doc); err != nil {
		t.Fatal(err)
	}
	schema, err := c.Compile("vcon.json")
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return schema.Validate(instance)
}

func dialog(v record.VCon) (out []string) {
	for _, d := range v.Dialog {
		out = append(out, v.Parties[d.Parties].Type+": "+d.Body)
	}
	return out
}

func trace(v record.VCon) record.Trace { return v.Analysis[0].Body }

// moves are those of one event, as "book/confirm next" and "no 1".
func moves(e record.Event) (out []string) {
	for _, m := range e.Moves {
		if m.Handler != "" {
			out = append(out, fmt.Sprint(m.Handler, " ", m.Time))
		} else {
			out = append(out, m.Flow+"/"+m.Step+" "+m.Why)
		}
	}
	return out
}

func same(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s: got\n%s\nwant\n%s", what, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

var (
	booking = []string{"Book Friday at nine", "yes", "Ana Perez", "yes", "no thanks"}
	booked  = []string{
		"bot: Hello.",
		"person: Book Friday at nine",
		"bot: That's taken. Friday at ten thirty?",
		"person: yes",
		"bot: What's your full name?",
		"person: Ana Perez",
		"bot: Friday at ten thirty for Ana Perez, right?",
		"person: yes",
		"bot: You're booked for Friday. Anything else?",
		"person: no thanks",
		"bot: Goodbye.",
	}
)

func TestSchemaRefuses(t *testing.T) {
	v := begin(t, clinic, nil, nil).vcon()
	v.CreatedAt = "yesterday"
	v.Dialog[0].Encoding = "utf-8"
	if err := valid(t, v); err == nil || !strings.Contains(err.Error(), "created_at") || !strings.Contains(err.Error(), "encoding") {
		t.Errorf("got %v", err)
	}
}

// The whole file. After a change on purpose, copy what the test got.
func TestREC001_ABookingAsAVCon(t *testing.T) {
	c := begin(t, clinic, nil, nil)
	c.hear(booking...)
	v := c.vcon()
	if v.UUID == begin(t, clinic, nil, nil).vcon().UUID {
		t.Error("two calls have the same uuid")
	}
	v.UUID = "00000000-0000-0000-0000-000000000000"
	got, err := json.Marshal(v, jsontext.WithIndent("  "), json.Deterministic(true))
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/booking.vcon.json")
	if err != nil || string(got)+"\n" != string(want) {
		t.Errorf("not as in testdata/booking.vcon.json (%v). Got\n%s", err, got)
	}
	same(t, "dialog", dialog(v), booked)
}

func TestREC002_ASpokenCallHasTheSameDialogAndItsWordsWithTimes(t *testing.T) {
	c := begin(t, clinic, nil, nil)
	now := int64(0)
	listen := func(start int64, text string) {
		t.Helper()
		now += 100
		if err := c.Listen(t.Context(), notes.Words{Text: text, Start: start}, now); err != nil {
			t.Fatal(err)
		}
	}
	for i, text := range booking {
		start := int64(i+1) * 5000
		now = start
		if i == 0 {
			listen(start, "Book Friday") // the recognizer corrects itself
		}
		listen(start, text)
		now += notes.Pause
		if r, _, err := c.Next(t.Context(), now); err != nil || len(r.Steps) == 0 {
			t.Fatalf("%q: got %d steps and %v", text, len(r.Steps), err)
		}
	}
	v := c.vcon()
	same(t, "dialog", dialog(v), booked)
	first := trace(v).Notes[0]
	if first.By != notes.Speech || first.At != 5100 || first.Words.Text != "Book Friday" || first.Words.Start != 5000 {
		t.Errorf("the first note is %+v", first)
	}
	if trace(v).Status != session.Ended {
		t.Errorf("got the status %s", trace(v).Status)
	}
}

func TestREC003_AToolThatFailsAndAHandoff(t *testing.T) {
	c := begin(t, func(c spec.Call) (spec.ToolResult, error) {
		return spec.ToolResult{Call: c.Call, Outcome: spec.OutcomeError}, errors.New("HTTP 503")
	}, nil, func(g *spec.Graph) {
		g.Lines["common.wait"] = spec.Line{Text: "One moment."}
		g.Handlers.ToolError = []spec.Branch{
			{Then: spec.ThenRetry, Say: "common.wait"}, {Then: spec.ThenHandoff, Say: "common.tool_error"},
		}
	})
	c.hear("Book Friday at nine")
	v := c.vcon()
	same(t, "dialog", dialog(v), []string{
		"bot: Hello.", "person: Book Friday at nine", "bot: One moment.", "bot: I can't reach our system.",
	})
	got := trace(v)
	if got.Status != session.Handoff || len(got.Events) != 4 {
		t.Fatalf("got the status %s and %d events", got.Status, len(got.Events))
	}
	for i, e := range got.Events[2:] {
		if e.Error != "HTTP 503" {
			t.Errorf("got the error %q", e.Error)
		}
		same(t, "moves", moves(e), []string{fmt.Sprint("tool_error ", i+1)})
	}
	if last := got.Events[3].Effects; last[len(last)-1] != (spec.Handoff{}) {
		t.Errorf("got %v", last)
	}
}

func TestREC004_ALiveReplyHasNoLineAndAFailedOneSaysWhy(t *testing.T) {
	var fails error
	c := begin(t, clinic, llmFunc(func() (providers.Completion, error) {
		return providers.Completion{Text: "Sure, parrots are welcome."}, fails
	}), nil)
	c.hear("Can I bring my parrot?")
	fails = errors.New("the LLM is down")
	c.hear("Can I bring my parrot?")
	v := c.vcon()
	same(t, "dialog", dialog(v), []string{
		"bot: Hello.",
		"person: Can I bring my parrot?", "bot: Sure, parrots are welcome. Anything else?",
		"person: Can I bring my parrot?", "bot: Sorry, I didn't catch that. Anything else?",
	})
	events := trace(v).Events
	for i, want := range map[int]string{0: "greeting", 2: "", 4: "common.not_understood"} {
		if say := events[i].Effects[0].(spec.Say); say.Line != want {
			t.Errorf("event %d: got the line %q, want %q", i, say.Line, want)
		}
	}
	if events[2].Error != "" || !strings.Contains(events[4].Error, "the LLM is down") {
		t.Errorf("got the errors %q and %q", events[2].Error, events[4].Error)
	}
	same(t, "moves", moves(events[1]), []string{"off_map 1"})
}

func TestREC005_OnlyWhatWasHeardIsInTheDialog(t *testing.T) {
	slow := func(g *spec.Graph) { // the first try fails, so the reply comes in two parts
		g.Lines["common.wait"] = spec.Line{Text: "One moment."}
		g.Handlers.ToolError = []spec.Branch{{Then: spec.ThenRetry, Say: "common.wait"}}
	}
	for name, tc := range map[string]struct {
		heard   *string // what the host says, before the next sentence
		unheard bool
		want    [2]string
	}{
		"all of it":                   {nil, false, [2]string{"One moment.", "That's taken. Friday at ten thirty?"}},
		"a part of the second":        {new("One moment. That's taken."), true, [2]string{"One moment.", "That's taken."}},
		"a part of the first":         {new("One"), true, [2]string{"One", ""}},
		"nothing, as speech says it":  {new(""), true, [2]string{"", ""}},
		"nothing, as an app shows it": {nil, true, [2]string{"", ""}},
	} {
		t.Run(name, func(t *testing.T) {
			tries := 0
			c := begin(t, func(c spec.Call) (spec.ToolResult, error) {
				if tries++; tries == 1 {
					return spec.ToolResult{Call: c.Call, Outcome: spec.OutcomeError}, errors.New("HTTP 503")
				}
				return clinic(c)
			}, nil, slow)
			c.hear("Book Friday at nine")
			if tc.heard != nil {
				c.record.Interrupted(*tc.heard)
			}
			c.words(notes.Words{Text: "Make it eleven", Final: true, Unheard: tc.unheard})
			v := c.vcon()
			same(t, "dialog", dialog(v)[:5], []string{
				"bot: Hello.", "person: Book Friday at nine", "bot: " + tc.want[0], "bot: " + tc.want[1], "person: Make it eleven",
			})
			if say := trace(v).Events[3].Effects[0].(spec.Say); say.Text != "That's taken. Friday at ten thirty?" {
				t.Errorf("the trace has %q", say.Text)
			}
		})
	}
}

func TestREC006_ACallThatWasCutOffDidNotEnd(t *testing.T) {
	t.Run("in a sentence", func(t *testing.T) {
		c := begin(t, clinic, nil, nil)
		if err := c.Listen(t.Context(), notes.Words{Text: "Book Friday", Start: 900}, 1200); err != nil {
			t.Fatal(err)
		}
		v := c.vcon()
		same(t, "dialog", dialog(v), []string{"bot: Hello.", "person: Book Friday"})
		if got := trace(v); got.Status != session.Open || len(got.Events) != 1 || got.Notes[0].At != 1200 {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("while it books", func(t *testing.T) {
		var c call
		var during record.VCon
		c = begin(t, func(asked spec.Call) (spec.ToolResult, error) {
			if asked.Tool == "book" {
				during = c.vcon()
			}
			return clinic(asked)
		}, nil, nil)
		c.hear(booking...)
		same(t, "dialog", dialog(during), booked[:8])
		events := trace(during).Events
		last := events[len(events)-1]
		if sent, ok := last.Effects[0].(spec.Call); !ok || sent.Tool != "book" || trace(during).Status != session.Open {
			t.Errorf("got %+v and the status %s", last, trace(during).Status)
		}
		if after := c.vcon(); after.UUID != during.UUID || after.CreatedAt != during.CreatedAt || after.UpdatedAt <= during.UpdatedAt {
			t.Errorf("got %s, %s, %s and then %s, %s, %s", during.UUID, during.CreatedAt, during.UpdatedAt,
				after.UUID, after.CreatedAt, after.UpdatedAt)
		}
	})
	t.Run("by an error", func(t *testing.T) {
		c := begin(t, func(spec.Call) (spec.ToolResult, error) { return spec.ToolResult{Call: "c99", Outcome: "open"}, nil }, nil, nil)
		if _, err := c.Hear(t.Context(), notes.Words{Text: "Book Friday at nine", Final: true}); err == nil {
			t.Fatal("it didn't fail")
		}
		if got := trace(c.vcon()).Status; got != session.Failed {
			t.Errorf("got the status %s", got)
		}
	})
}

func TestREC007_TheMovesSayWhichStepsRanAndWhy(t *testing.T) {
	c := begin(t, clinic, nil, nil)
	c.hear("Book Friday at nine", "yes", "Ana Perez", "Make it eleven")
	want := [][]string{
		nil, // the start
		{"book/day filled", "book/time filled", "book/check next"},
		nil, // taken, so an offer
		{"book/day filled", "book/time filled", "book/check done", "book/name next"},
		{"book/day filled", "book/time filled", "book/check done", "book/name filled", "book/confirm next"},
		{"book/day filled", "book/time filled", "book/check changed"},
		{"book/day filled", "book/time filled", "book/check done", "book/name filled", "book/confirm next"},
	}
	events := trace(c.vcon()).Events
	if len(events) != len(want) {
		t.Fatalf("got %d events", len(events))
	}
	for i, e := range events {
		same(t, fmt.Sprint("event ", i), moves(e), want[i])
	}

	// A yes to a write that failed is spent, so the confirm runs again.
	c = begin(t, func(c spec.Call) (spec.ToolResult, error) {
		if c.Tool == "book" {
			return spec.ToolResult{Call: c.Call, Outcome: spec.OutcomeError}, nil
		}
		return clinic(c)
	}, nil, func(g *spec.Graph) {
		g.Handlers.ToolError = []spec.Branch{{Then: spec.ThenAsk, Say: "common.what_change"}}
	})
	c.hear("Book Friday at nine", "yes", "Ana Perez", "yes")
	events = trace(c.vcon()).Events
	same(t, "a failed booking", moves(events[len(events)-1]), []string{"tool_error 1", "book/confirm " + core.Undone})
}

func TestREC008_ARecordNamesTheSensitiveSlotsAndStaysOutOfLogs(t *testing.T) {
	c := begin(t, clinic, nil, func(g *spec.Graph) {
		for _, name := range []string{"time", "name"} {
			slot := g.Slots[name]
			slot.Sensitive = true
			g.Slots[name] = slot
		}
		for _, name := range []string{"day", "offer_day", "offer_time"} {
			slot := g.Slots[name]
			slot.Sensitive = false
			g.Slots[name] = slot
		}
	})
	c.hear(booking...)
	v := c.vcon()
	same(t, "sensitive", trace(v).Sensitive, []string{"name", "time"})
	if !strings.Contains(strings.Join(dialog(v), "\n"), "Ana Perez") {
		t.Error("the record hides the name")
	}
	var out bytes.Buffer
	for _, h := range []slog.Handler{slog.NewTextHandler(&out, nil), slog.NewJSONHandler(&out, nil)} {
		slog.New(h).Info("a record", "vcon", v, "call", c.record)
	}
	if log := out.String(); strings.Contains(log, "Ana") || strings.Contains(log, "Friday") || strings.Count(log, v.UUID) != 4 {
		t.Errorf("logged %s", log)
	}
}
