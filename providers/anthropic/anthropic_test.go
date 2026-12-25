package anthropic

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/fake"
	"github.com/fonoster/answr/providers/secret"
)

const (
	fakeKey = "not-a-real-key"
	model   = "claude-opus-5-6"
)

var hello = providers.Request{Messages: []providers.Message{{Text: "hello"}}, MaxTokens: 100}

func newClient(t *testing.T, base string) *Client {
	t.Helper()
	t.Setenv("ANSWR_TEST_KEY", fakeKey)
	key, err := secret.Resolve("${ANSWR_TEST_KEY}")
	if err != nil {
		t.Fatal(err)
	}
	client, err := New(Config{Model: model, BaseURL: base, Key: key})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func asError(t *testing.T, err error) providers.Error {
	t.Helper()
	got, ok := errors.AsType[*providers.Error](err)
	if !ok {
		t.Fatalf("got %v", err)
	}
	if got.Provider != "anthropic" || strings.Contains(err.Error(), fakeKey) {
		t.Errorf("got %v", err)
	}
	return *got
}

func TestComplete(t *testing.T) {
	fakes, err := fake.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer fakes.Close()
	client := newClient(t, fakes.LLM.URL())
	ask := providers.Request{
		System:   "You work at a clinic.",
		Messages: []providers.Message{{Text: "hi"}, {Text: "Hello!", Assistant: true}, {Text: "any pets?"}},
		Tools: []providers.Tool{{
			Name: "hand_back", Description: "Go on with the plan.", Parameters: map[string]any{"type": "object"},
		}},
		MaxTokens: 2000,
	}
	const sent = `{"model":"claude-opus-5-6","max_tokens":2000,"stream":true,"system":"You work at a clinic.","messages":[` +
		`{"role":"user","content":"hi"},{"role":"assistant","content":"Hello!"},{"role":"user","content":"any pets?"}],` +
		`"tools":[{"name":"hand_back","description":"Go on with the plan.","input_schema":{"type":"object"}}]}`

	call := fake.ToolCall{Name: "hand_back", Arguments: map[string]any{"intent": "hours"}}
	calls := []providers.ToolCall{{Name: "hand_back", Arguments: jsontext.Value(`{"intent":"hours"}`)}}
	usage := func(out int) providers.Usage { return providers.Usage{InputTokens: 9, OutputTokens: out} }
	for _, c := range []struct {
		name   string
		reply  fake.Reply
		want   providers.Completion
		kind   providers.Kind
		secret string // what the model said, which no error has
	}{
		{name: "text", reply: fake.Reply{Content: "¿Y mañana?"}, want: providers.Completion{Text: "¿Y mañana?", Usage: usage(2)}},
		{name: "a call", reply: fake.Reply{ToolCalls: []fake.ToolCall{call}}, want: providers.Completion{Calls: calls, Usage: usage(10)}},
		{name: "both", reply: fake.Reply{Content: "One moment.", ToolCalls: []fake.ToolCall{call}},
			want: providers.Completion{Text: "One moment.", Calls: calls, Usage: usage(2)}},
		{name: "a refusal", reply: fake.Reply{Content: "I won't.", Stop: fake.StopRefusal},
			want: providers.Completion{Usage: usage(2)}, kind: providers.KindRefused, secret: "won't"},
		{name: "max_tokens", reply: fake.Reply{Content: "We are", Stop: fake.StopLength},
			want: providers.Completion{Usage: usage(2)}, kind: providers.KindIncomplete, secret: "We are"},
		{name: "broken arguments", reply: fake.Reply{ToolCalls: []fake.ToolCall{{Name: "hand_back", Arguments: `{"intent": "ho`}}},
			want: providers.Completion{Usage: usage(10)}, kind: providers.KindBadAnswer, secret: "intent"},
	} {
		t.Run(c.name, func(t *testing.T) {
			fakes.Reset()
			fakes.LLM.Set(fake.Behavior[fake.Reply]{Script: []fake.Reply{c.reply}})
			got, err := client.Complete(t.Context(), ask)
			if c.kind != "" {
				if e := asError(t, err); e.Kind != c.kind || e.Status != 200 || e.RequestID == "" || e.Message == "" || strings.Contains(e.Message, c.secret) {
					t.Errorf("got %+v", e)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("got  %+v\nwant %+v", got, c.want)
			}
			requests := fakes.LLM.Requests()
			if len(requests) != 1 || string(requests[0].Body) != sent || requests[0].Path != "/v1/messages" {
				t.Fatalf("sent %+v\nwant %s", requests, sent)
			}
			if h := requests[0].Headers; h.Get("Authorization") != "Bearer "+fakeKey || h.Get("Anthropic-Version") != "2026-10-21" {
				t.Errorf("the headers are %v", h)
			}
		})
	}

	t.Run("a wrong key", func(t *testing.T) {
		fakes.LLM.Set(fake.Behavior[fake.Reply]{RejectKey: true})
		_, err := client.Complete(t.Context(), ask)
		if e := asError(t, err); e.Kind != providers.KindAuth || e.Status != 401 || e.Message != "" {
			t.Errorf("got %+v", e)
		}
	})
	t.Run("too slow", func(t *testing.T) {
		fakes.LLM.Set(fake.Behavior[fake.Reply]{FailNext: providers.KindTimeout})
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		_, err := client.Complete(ctx, ask)
		if e := asError(t, err); e.Kind != providers.KindTimeout || e.Status != 0 {
			t.Errorf("got %+v", e)
		}
	})
}

// The streams of https://platform.claude.com/docs/en/build-with-claude/streaming, with usage where they are shortened.
const (
	begin = `event: message_start
data: {"type":"message_start","message":{"id":"msg_014p7gG3wDgGV9EUtLvnow3U","type":"message","role":"assistant","model":"claude-opus-5-6","stop_sequence":null,"usage":{"input_tokens":472,"output_tokens":2},"content":[],"stop_reason":null}}

`
	thinks = `event: content_block_start
data: {"type": "content_block_start", "index": 0, "content_block": {"type": "thinking", "thinking": "", "signature": ""}}

event: content_block_delta
data: {"type": "content_block_delta", "index": 0, "delta": {"type": "thinking_delta", "thinking": "I need to plan"}}

event: content_block_delta
data: {"type": "content_block_delta", "index": 0, "delta": {"type": "signature_delta", "signature": "EqQBCgIYAhIM1gbcDa9GJwZA2b3hGgxBdjrkzLoky3dl1pkiMOYds..."}}

event: content_block_stop
data: {"type": "content_block_stop", "index": 0}

`
	says = `event: content_block_start
data: {"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}

event: ping
data: {"type": "ping"}

event: content_block_delta
data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Okay"}}

event: content_block_delta
data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":","}}

event: content_block_stop
data: {"type":"content_block_stop","index":1}

`
	callsTool = `event: content_block_start
data: {"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_01T1x1fJ34qAmk2tNTrN7Up6","name":"get_weather","input":{}}}

event: content_block_delta
data: {"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":""}}

event: content_block_delta
data: {"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"location\":"}}

event: content_block_delta
data: {"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":" \"San Francisco, CA\"}"}}

event: content_block_stop
data: {"type":"content_block_stop","index":2}

`
	overloaded = `event: error
data: {"type": "error", "error": {"type": "overloaded_error", "message": "Overloaded"}}

`
	stops = "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
)

func ends(reason, usage string) string {
	return `event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"` + reason + `","stop_sequence":null}` + usage + `}

` + stops
}

func TestStreams(t *testing.T) {
	const out = `,"usage":{"output_tokens":89}`
	used := providers.Usage{InputTokens: 472, OutputTokens: 89}
	weather := []providers.ToolCall{{Name: "get_weather", Arguments: jsontext.Value(`{"location": "San Francisco, CA"}`)}}
	big := `data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"` + strings.Repeat("a", 600<<10) + "\"}}\n\n"
	for _, c := range []struct {
		name, stream string
		want         providers.Completion
		kind         providers.Kind
		message      string
	}{
		{"thinking and words", begin + thinks + says + ends("end_turn", out), providers.Completion{Text: "Okay,", Usage: used}, "", ""},
		{"a tool", begin + thinks + says + callsTool + ends("tool_use", out), providers.Completion{Text: "Okay,", Calls: weather, Usage: used}, "", ""},
		{"an event nobody knows", begin + "event: new\ndata: {\"type\":\"new\",\"index\":7}\n\n" + thinks + says + ends("end_turn", out),
			providers.Completion{Text: "Okay,", Usage: used}, "", ""},
		{"input from the cache", begin + thinks + says +
			ends("end_turn", `,"usage":{"input_tokens":10,"cache_creation_input_tokens":20,"cache_read_input_tokens":30,"output_tokens":89}`),
			providers.Completion{Text: "Okay,", Usage: providers.Usage{InputTokens: 60, OutputTokens: 89}}, "", ""},
		{"a refusal", begin + ends("refusal", out), providers.Completion{Usage: used}, providers.KindRefused, "the model declined"},
		{"cut", begin + thinks + says + ends("max_tokens", out), providers.Completion{Usage: used}, providers.KindIncomplete, "the model ran out of tokens"},
		{"a tool call that is cut", begin + thinks + says + callsTool + ends("max_tokens", out), providers.Completion{Usage: used}, providers.KindIncomplete, ""},
		{"another reason", begin + ends("pause_turn", out), providers.Completion{Usage: used}, providers.KindIncomplete, ""},
		// The tokens of the start aren't what the answer cost, so nobody may count them.
		{"no usage at the end", begin + ends("max_tokens", ""), providers.Completion{}, providers.KindIncomplete, ""},
		{"an error halfway", begin + thinks + says + overloaded, providers.Completion{}, providers.KindUnavailable, "Overloaded"},
		{"a timeout halfway", begin + strings.Replace(overloaded, "overloaded_error", "timeout_error", 1), providers.Completion{}, providers.KindTimeout, ""},
		{"an end halfway", begin + thinks + says, providers.Completion{}, providers.KindUnavailable, "the stream ended before the answer did"},
		{"no stream", `{"type":"message"}`, providers.Completion{}, providers.KindBadAnswer, "the answer isn't a stream of events"},
		{"no JSON", begin + "data: {\n\n", providers.Completion{}, providers.KindBadAnswer, ""},
		{"out of order", begin + says, providers.Completion{}, providers.KindBadAnswer, ""},
		{"too long", begin + thinks + says + big + big, providers.Completion{}, providers.KindBadAnswer, "the answer is over 1 MiB"},
		{"an event that is too long", begin + "data: " + strings.Repeat(" ", 3<<20) + "\n\n", providers.Completion{}, providers.KindBadAnswer, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Request-Id", "req_018EeWyXxfu5pfWkrYcMdjWG")
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, c.stream)
			}))
			defer server.Close()
			got, err := newClient(t, server.URL).Complete(t.Context(), hello)
			if c.kind == "" && err != nil {
				t.Fatal(err)
			}
			if c.kind != "" {
				e := asError(t, err)
				if e.Kind != c.kind || e.Status != 200 || e.RequestID != "req_018EeWyXxfu5pfWkrYcMdjWG" || c.message != "" && e.Message != c.message {
					t.Errorf("got %+v", e)
				}
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("got  %+v\nwant %+v", got, c.want)
			}
		})
	}
}

func TestStatuses(t *testing.T) {
	for _, c := range []struct {
		status     int
		kind, text string
		want       string
	}{
		{400, "invalid_request_error", "max_tokens: too many", "anthropic: bad_request (HTTP 400): max_tokens: too many [request req_1]"},
		{400, "invalid_request_error", "a key like " + fakeKey, "anthropic: bad_request (HTTP 400): a key like [secret] [request req_1]"},
		{401, "authentication_error", "invalid key " + fakeKey, "anthropic: auth (HTTP 401) [request req_1]"},
		{402, "billing_error", "Your credit is too low", "anthropic: bad_request (HTTP 402): Your credit is too low [request req_1]"},
		{404, "not_found_error", "model: claude", "anthropic: bad_request (HTTP 404): model: claude [request req_1]"},
		{429, "rate_limit_error", "You have reached your API usage limits", "anthropic: provider_unavailable (HTTP 429): You have reached your API usage limits [request req_1]"},
		{504, "timeout_error", "slow", "anthropic: provider_timeout (HTTP 504): slow [request req_1]"},
		{529, "overloaded_error", "Overloaded", "anthropic: provider_unavailable (HTTP 529): Overloaded [request req_1]"},
	} {
		requests := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests++
			w.WriteHeader(c.status)
			io.WriteString(w, `{"type":"error","error":{"type":"`+c.kind+`","message":"`+c.text+`"},"request_id":"req_1"}`)
		}))
		got, err := newClient(t, server.URL).Complete(t.Context(), hello)
		server.Close()
		if err == nil || err.Error() != c.want || requests != 1 || !reflect.DeepEqual(got, providers.Completion{}) {
			t.Errorf("got %+v and %v after %d requests\nwant %s", got, err, requests, c.want)
		}
	}
}

func TestStopped(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, begin+thinks)
		w.(http.Flusher).Flush()
		if ctx.Err() == nil {
			cancel()
			<-r.Context().Done()
			return
		}
		panic(http.ErrAbortHandler)
	}))
	defer server.Close()
	client := newClient(t, server.URL)
	if got, err := client.Complete(ctx, hello); err != context.Canceled || got.Usage != (providers.Usage{}) {
		t.Errorf("canceled: got %+v and %v", got, err)
	}
	got, err := client.Complete(t.Context(), hello)
	if e := asError(t, err); e.Kind != providers.KindUnavailable || got.Usage != (providers.Usage{}) {
		t.Errorf("a connection that drops: got %+v and %+v", got, e)
	}
}

func TestNew(t *testing.T) {
	for _, c := range []struct {
		config Config
		want   string
	}{
		{Config{}, `provider "anthropic": the model is missing`},
		{Config{Model: model, BaseURL: "localhost"}, `provider "anthropic": the base URL must be an absolute http or https one`},
	} {
		if _, err := New(c.config); err == nil || err.Error() != c.want {
			t.Errorf("got %v, want %s", err, c.want)
		}
	}
	if _, err := New(Config{Model: model}); err != nil {
		t.Error(err)
	}
}
