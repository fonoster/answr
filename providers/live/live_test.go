package live

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/fake"
	"github.com/fonoster/answr/providers/openai"
	"github.com/fonoster/answr/spec"
)

func dental(t *testing.T) *spec.Graph {
	t.Helper()
	data, err := os.ReadFile("../../examples/dental/graph.json")
	if err != nil {
		t.Fatal(err)
	}
	g, err := spec.ParseGraph(data)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func pointer[T any](v T) *T { return &v }

func TestLive(t *testing.T) {
	g := dental(t)
	fakes, err := fake.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer fakes.Close()
	llm, err := openai.New(openai.Config{Provider: "groq", Model: "m", BaseURL: fakes.LLM.URL() + "/v1"})
	if err != nil {
		t.Fatal(err)
	}
	call := func(arguments any) fake.Reply {
		return fake.Reply{ToolCalls: []fake.ToolCall{{Name: "hand_back", Arguments: arguments}}}
	}
	values := func(v map[string]any) fake.Reply { return call(map[string]any{"values": v}) }
	failed := spec.LiveDone{Failed: pointer(true)}
	both := call(map[string]any{"intent": "hours"})
	both.Content = "One moment."

	for _, c := range []struct {
		name string
		b    fake.Behavior[fake.Reply]
		want spec.LiveDone
		kind providers.Kind
	}{
		{"text", script(fake.Reply{Content: " Yes, parrots  are welcome.\n"}), spec.LiveDone{Text: pointer("Yes, parrots  are welcome.")}, ""},
		{"an intent", script(call(map[string]any{"intent": "hours"})), spec.LiveDone{Intent: pointer("hours")}, ""},
		{"an intent of every graph", script(call(map[string]any{"intent": "stop_task"})), spec.LiveDone{Intent: pointer("stop_task")}, ""},
		{"values", script(values(map[string]any{"time": "09:00", "day": "friday"})), spec.LiveDone{Values: []spec.ValueReading{
			{Entity: "weekday", Slot: pointer("day"), Value: "friday"}, {Entity: "time", Slot: pointer("time"), Value: "09:00"},
		}}, ""},
		{"a first name alone", script(values(map[string]any{"name": "Ana"})), spec.LiveDone{Values: []spec.ValueReading{
			{Entity: "person_name", Slot: pointer("name"), Value: "Ana", Problem: pointer("partial")},
		}}, ""},
		{"text and a call", script(both), spec.LiveDone{Intent: pointer("hours")}, ""},
		{"no words", script(fake.Reply{Content: " "}), failed, providers.KindBadAnswer},
		{"an empty call", script(call(nil)), failed, providers.KindBadAnswer},
		{"empty values", script(values(nil)), failed, providers.KindBadAnswer},
		{"another tool", script(fake.Reply{ToolCalls: []fake.ToolCall{{Name: "book_visit"}}}), failed, providers.KindBadAnswer},
		{"a question", script(fake.Reply{Content: "Any swelling?"}), spec.LiveDone{Text: pointer("Any swelling?"), Asks: true}, ""},
		{"an answer, and a task", script(call(map[string]any{"intent": "book_visit", "say": " Parrots are welcome. "})),
			spec.LiveDone{Text: pointer("Parrots are welcome."), Intent: pointer("book_visit")}, ""},
		{"only words in the hand back", script(call(map[string]any{"say": "Hello."})), failed, providers.KindBadAnswer},
		{"an unknown intent", script(call(map[string]any{"intent": "parrots"})), failed, providers.KindBadAnswer},
		{"an unknown key", script(call(map[string]any{"intent": "hours", "why": "x"})), failed, providers.KindBadAnswer},
		{"a slot that a tool fills", script(values(map[string]any{"offer_day": "friday"})), failed, providers.KindBadAnswer},
		{"a value outside its set", script(values(map[string]any{"day": "Friday"})), failed, providers.KindBadAnswer},
		{"broken JSON", script(call(`{"intent":`)), failed, providers.KindBadAnswer},
		{"cut short", script(fake.Reply{Content: "Yes, par", Stop: fake.StopLength}), failed, providers.KindIncomplete},
		{"refused", script(fake.Reply{Stop: fake.StopRefusal}), failed, providers.KindRefused},
		{"unavailable", fake.Behavior[fake.Reply]{FailNext: providers.KindUnavailable}, failed, providers.KindUnavailable},
		{"a wrong key", fake.Behavior[fake.Reply]{RejectKey: true}, failed, providers.KindAuth},
	} {
		t.Run(c.name, func(t *testing.T) {
			fakes.LLM.Set(c.b)
			got, _, err := Answer(t.Context(), llm, g, "You are a clinic.", Turn{Ask: spec.AskLive{Text: "hello"}})
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %s, want %s", asJSON(t, got), asJSON(t, c.want))
			}
			var kind providers.Kind
			if e, ok := errors.AsType[*providers.Error](err); ok {
				kind = e.Kind
			}
			if kind != c.kind || (err == nil) != (c.kind == "") {
				t.Errorf("got the error %v, want the kind %q", err, c.kind)
			}
			if _, err := spec.UnmarshalEvent([]byte(asJSON(t, got))); err != nil {
				t.Error(err)
			}
		})
	}
}

func script(r ...fake.Reply) fake.Behavior[fake.Reply] { return fake.Behavior[fake.Reply]{Script: r} }

// asJSON is an event as it is written, with its type.
func asJSON(t *testing.T, e spec.LiveDone) string {
	t.Helper()
	data, err := json.Marshal(spec.Event(e))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

type llmFunc func(context.Context, providers.Request) (providers.Completion, error)

func (f llmFunc) Complete(ctx context.Context, r providers.Request) (providers.Completion, error) {
	return f(ctx, r)
}

func TestLivePrompt(t *testing.T) {
	g := dental(t)
	for name, c := range map[string]struct {
		turn Turn
		want string
	}{
		"the parrot": {Turn{
			Ask:  spec.AskLive{Text: "can I bring\nmy parrot?", Flow: pointer("book_visit"), Asks: pointer("So, what day\nworks for you?")},
			Date: "2026-12-21", Known: spec.Values{"service": "cleaning"}, Talk: []Said{{true, "What day works\r\nfor you?"}},
		}, `Today is 2026-12-21.
Task: The caller wants to book a new visit, such as a cleaning, a checkup or whitening.
KNOWN: {"service":"cleaning"}
After your words, the program says: So, what day works for you?

Agent: What day works for you?
Caller: can I bring my parrot?`},
		"keys in order": {Turn{Ask: spec.AskLive{Text: "hi"}, Date: "2026-12-21", Known: spec.Values{"time": "09:00", "day": "friday"}},
			"Today is 2026-12-21.\nKNOWN: {\"day\":\"friday\",\"time\":\"09:00\"}\n\nCaller: hi"},
		"what the client adds": {Turn{Ask: spec.AskLive{Text: "hi"}, Context: "Parrots are welcome."},
			"Caller: hi"},
		"nothing else": {Turn{Ask: spec.AskLive{Text: "hi"}}, "Caller: hi"},
	} {
		t.Run(name, func(t *testing.T) {
			var got providers.Request
			Answer(t.Context(), llmFunc(func(_ context.Context, r providers.Request) (providers.Completion, error) {
				got = r
				return providers.Completion{Text: "ok"}, nil
			}), g, "You are a clinic.", c.turn)
			system := "You are a clinic."
			if c.turn.Context != "" {
				system += "\n\n---\n" + c.turn.Context
			}
			system += "\n\n---\n" + task + "\n\n" + handOver + "\n\n" + topics(g)
			if got.System != system || got.MaxTokens != 2000 || len(got.Messages) != 1 || got.Messages[0] != (providers.Message{Text: c.want}) {
				t.Errorf("got %+v\nwant %s", got, c.want)
			}
			if len(got.Tools) != 1 || got.Tools[0].Name != "hand_back" {
				t.Fatalf("got the tools %+v", got.Tools)
			}
			parameters, err := json.Marshal(got.Tools[0].Parameters, json.Deterministic(true))
			if err != nil {
				t.Fatal(err)
			}
			for _, part := range []string{`"book_visit"`, `"goodbye"`, `"name":{"minLength":1,"type":"string"}`, `"enum":["checkup"`} {
				if !strings.Contains(string(parameters), part) {
					t.Errorf("no %s in %s", part, parameters)
				}
			}
		})
	}
}

// The program already did something about the sentence, so nothing can be handed back, and there may be nothing to add.
func TestLivePart(t *testing.T) {
	g := dental(t)
	for name, c := range map[string]struct {
		ask       spec.AskLive
		want, end string
	}{
		"after a yes": {spec.AskLive{Text: "yes, please. And what time do they come?", Said: []string{"You're all set.", "Friday at ten."}},
			"It's at ten.", "what time do they come?\nAgent: You're all set. Friday at ten."},
		"nothing to add": {spec.AskLive{Text: "ok", Said: []string{"You're all set."}, Asks: pointer("Anything else?")},
			"", "says: Anything else?\n\nCaller: ok\nAgent: You're all set."},
	} {
		t.Run(name, func(t *testing.T) {
			for _, empty := range []string{"", `""`} {
				got, _, err := Answer(t.Context(), llmFunc(func(_ context.Context, r providers.Request) (providers.Completion, error) {
					if len(r.Tools) != 0 || strings.Contains(r.System, handBack) || !strings.HasSuffix(r.Messages[0].Text, c.end) || !strings.HasSuffix(r.System, partly) {
						t.Errorf("got %+v", r)
					}
					return providers.Completion{Text: cmp.Or(c.want, empty)}, nil
				}), g, "You are a clinic.", Turn{Ask: c.ask})
				if err != nil || got.Text == nil || *got.Text != c.want {
					t.Errorf("got %+v and %v", got, err)
				}
			}
		})
	}
}

func TestLiveTimeout(t *testing.T) {
	g := dental(t)
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		got, _, err := Answer(t.Context(), llmFunc(func(ctx context.Context, _ providers.Request) (providers.Completion, error) {
			<-ctx.Done()
			return providers.Completion{}, ctx.Err()
		}), g, "", Turn{})
		e, ok := errors.AsType[*providers.Error](err)
		if waited := time.Since(start); waited != 8*time.Second || got.Failed == nil || !ok || e.Kind != providers.KindTimeout {
			t.Errorf("after %s got %+v and %v", waited, got, err)
		}
	})
}

func TestTopics(t *testing.T) {
	g := &spec.Graph{Intents: map[string]spec.Intent{
		"hours": {Description: "When are you\nopen?"}, "deny": {Description: "A no."}, "greet": {Description: "A hello."},
		"inform": {Description: "A detail."}, "thanks": {Description: "Thanks."},
	}}
	if got, want := topics(g), "Topics:\n- deny: A no.\n- hours: When are you open?"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
