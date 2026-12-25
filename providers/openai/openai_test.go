package openai

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/fake"
	"github.com/fonoster/answr/providers/secret"
)

const fakeKey = "not-a-real-key"

var hello = providers.Request{Messages: []providers.Message{{Text: "hello"}}, MaxTokens: 100}

func keyOf(t *testing.T) secret.Value {
	t.Helper()
	t.Setenv("ANSWR_TEST_KEY", fakeKey)
	key, err := secret.Resolve("env://ANSWR_TEST_KEY")
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func newClient(t *testing.T, c Config) *Client {
	t.Helper()
	client, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// asError checks everything but the message, which it gives.
func asError(t *testing.T, err error, want providers.Error) string {
	t.Helper()
	got, ok := errors.AsType[*providers.Error](err)
	if !ok {
		t.Fatalf("got %v, want %+v", err, want)
	}
	message := got.Message
	want.Message = message
	if *got != want {
		t.Errorf("got %+v, want %+v", *got, want)
	}
	return message
}

func TestComplete(t *testing.T) {
	fakes, err := fake.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer fakes.Close()
	client := newClient(t, Config{Provider: "groq", Model: "openai/gpt-oss-20b", BaseURL: fakes.LLM.URL() + "/v1", Key: keyOf(t)})
	ask := providers.Request{
		System:   "You work at a clinic.",
		Messages: []providers.Message{{Text: "hi"}, {Text: "Hello!", Assistant: true}, {Text: "any pets?"}},
		Tools: []providers.Tool{{
			Name: "hand_back", Description: "Go on with the plan.", Parameters: map[string]any{"type": "object"},
		}},
		MaxTokens: 2000,
	}
	const sent = `{"model":"openai/gpt-oss-20b","max_completion_tokens":2000,"messages":[` +
		`{"role":"system","content":"You work at a clinic."},{"role":"user","content":"hi"},` +
		`{"role":"assistant","content":"Hello!"},{"role":"user","content":"any pets?"}],` +
		`"tools":[{"type":"function","function":{"name":"hand_back","description":"Go on with the plan.","parameters":{"type":"object"}}}]}`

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
		{name: "text", reply: fake.Reply{Content: "No pets."}, want: providers.Completion{Text: "No pets.", Usage: usage(2)}},
		{name: "a call", reply: fake.Reply{ToolCalls: []fake.ToolCall{call}}, want: providers.Completion{Calls: calls, Usage: usage(10)}},
		{name: "both", reply: fake.Reply{Content: "One moment.", ToolCalls: []fake.ToolCall{call}},
			want: providers.Completion{Text: "One moment.", Calls: calls, Usage: usage(2)}},
		{name: "a refusal", reply: fake.Reply{Content: "I won't.", Stop: fake.StopRefusal},
			want: providers.Completion{Usage: usage(2)}, kind: providers.KindRefused, secret: "won't"},
		{name: "length", reply: fake.Reply{Content: "We are", Stop: fake.StopLength},
			want: providers.Completion{Usage: usage(2)}, kind: providers.KindIncomplete, secret: "We are"},
		{name: "broken arguments", reply: fake.Reply{ToolCalls: []fake.ToolCall{{Name: "hand_back", Arguments: `{"intent": "ho`}}},
			want: providers.Completion{Usage: usage(10)}, kind: providers.KindBadAnswer, secret: "intent"},
		{name: "arguments that aren't an object", reply: fake.Reply{ToolCalls: []fake.ToolCall{call, {Name: "hand_back", Arguments: `["hours"]`}}},
			want: providers.Completion{Usage: usage(10)}, kind: providers.KindBadAnswer, secret: "hours"},
	} {
		t.Run(c.name, func(t *testing.T) {
			fakes.Reset()
			fakes.LLM.Set(fake.Behavior[fake.Reply]{Script: []fake.Reply{c.reply}})
			got, err := client.Complete(t.Context(), ask)
			if c.kind != "" {
				message := asError(t, err, providers.Error{Provider: "groq", Kind: c.kind, Status: 200, RequestID: requestID(err)})
				if message == "" || strings.Contains(message, c.secret) {
					t.Errorf("the message is %q", message)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("got  %+v\nwant %+v", got, c.want)
			}
			requests := fakes.LLM.Requests()
			if len(requests) != 1 || string(requests[0].Body) != sent {
				t.Fatalf("sent %+v\nwant %s", requests, sent)
			}
			h := requests[0].Headers
			if requests[0].Method != "POST" || h.Get("Authorization") != "Bearer "+fakeKey || h.Get("Content-Type") != "application/json" {
				t.Errorf("the headers are %v", h)
			}
		})
	}

	for kind, status := range map[providers.Kind]int{
		providers.KindUnavailable: 503, providers.KindBadRequest: 400, providers.KindTimeout: 0,
	} {
		t.Run(string(kind), func(t *testing.T) {
			fakes.Reset()
			fakes.LLM.Set(fake.Behavior[fake.Reply]{FailNext: kind})
			ctx, cancel := t.Context(), context.CancelFunc(func() {})
			if kind == providers.KindTimeout {
				ctx, cancel = context.WithTimeout(ctx, 50*time.Millisecond)
			}
			defer cancel()
			got, err := client.Complete(ctx, ask)
			message := asError(t, err, providers.Error{Provider: "groq", Kind: kind, Status: status, RequestID: requestID(err)})
			if status != 0 && (message != "scripted failure" || requestID(err) == "") {
				t.Errorf("got %v", err)
			}
			if !reflect.DeepEqual(got, providers.Completion{}) || len(fakes.LLM.Requests()) != 1 {
				t.Errorf("got %+v after %d requests", got, len(fakes.LLM.Requests()))
			}
		})
	}
}

func requestID(err error) string {
	if e, ok := errors.AsType[*providers.Error](err); ok {
		return e.RequestID
	}
	return ""
}

func TestProviders(t *testing.T) {
	for provider, want := range map[string]string{
		"openai": "https://api.openai.com/v1/chat/completions",
		"gemini": "https://generativelanguage.googleapis.com/v1beta/openai/chat/completions",
		"groq":   "https://api.groq.com/openai/v1/chat/completions",
	} {
		if got := newClient(t, Config{Provider: provider, Model: "m"}).url; got != want {
			t.Errorf("%s: %s", provider, got)
		}
	}

	fakes, err := fake.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer fakes.Close()
	const (
		start = `{"model":"team/model","max_completion_tokens":100,`
		end   = `"messages":[{"role":"user","content":"hello"}]`
		tools = `,"tools":[{"type":"function","function":{"name":"wait","description":"","parameters":{}}}]`
	)
	withTools := hello
	withTools.Tools = []providers.Tool{{Name: "wait"}}
	for _, c := range []struct {
		provider, slash string
		request         providers.Request
		want            string
	}{
		{"openai", "", hello, start + end + "}"},
		{"openai", "/", withTools, start + `"reasoning_effort":"none",` + end + tools + "}"},
		{"gemini", "", withTools, start + end + tools + "}"},
		{"groq", "/", withTools, start + end + tools + "}"},
		{"our-llama", "/", withTools, start + end + tools + "}"},
	} {
		fakes.Reset()
		client := newClient(t, Config{Provider: c.provider, Model: "team/model", BaseURL: fakes.LLM.URL() + "/v1" + c.slash})
		if _, err := client.Complete(t.Context(), c.request); err != nil {
			t.Fatalf("%s: %v", c.provider, err)
		}
		got := fakes.LLM.Requests()[0]
		if string(got.Body) != c.want || got.Path != "/v1/chat/completions" {
			t.Errorf("%s: sent to %s %s\nwant %s", c.provider, got.Path, got.Body, c.want)
		}
		if _, ok := got.Headers["Authorization"]; ok {
			t.Errorf("%s: Authorization without a key", c.provider)
		}
	}
}

func TestStatus(t *testing.T) {
	var (
		requests atomic.Int32
		handler  atomic.Pointer[http.HandlerFunc] // atomic, because a canceled request leaves its handler running
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		io.Copy(io.Discard, r.Body)
		w.Header().Set("X-Request-Id", "req_1")
		(*handler.Load())(w, r)
	}))
	defer server.Close()
	handle := func(h http.HandlerFunc) { handler.Store(&h) }
	client := newClient(t, Config{Provider: "ours", Model: "m", BaseURL: server.URL})
	answers := func(status int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/elsewhere" {
				return
			}
			w.Header().Set("Location", "/elsewhere")
			w.WriteHeader(status)
			io.WriteString(w, body)
		}
	}
	const usage = `"usage": {"prompt_tokens": 7, "completion_tokens": 3}`
	choice := func(finish, message string) string {
		return fmt.Sprintf(`{"new": 1, "choices": [{"finish_reason": %s, "message": %s}], %s}`, finish, message, usage)
	}
	for _, c := range []struct {
		status  int
		body    string
		kind    providers.Kind // "" is an answer
		message string         // "" is not checked
	}{
		{200, choice(`"stop"`, `{"content": "hi", "refusal": null, "reasoning": "..."}`), "", ""},
		{200, choice(`"tool_calls"`, `{"content": "hi"}`), "", ""},
		{200, choice(`"content_filter"`, `{"content": null}`), providers.KindRefused, ""},
		{200, choice(`"stop"`, `{"refusal": "no"}`), providers.KindRefused, ""},
		{200, choice(`"length"`, `{"content": "hi"}`), providers.KindIncomplete, ""},
		{200, choice(`"length"`, `{"tool_calls": [{"function": {"name": "a", "arguments": "{"}}]}`), providers.KindIncomplete, ""},
		{200, choice(`"tired"`, `{"content": "hi"}`), providers.KindIncomplete, ""},
		{200, choice(`null`, `{"content": "hi"}`), providers.KindIncomplete, ""},
		{200, choice(`"tool_calls"`, `{"tool_calls": [{"function": {"arguments": "{}"}}]}`), providers.KindBadAnswer, ""},
		{200, `{"choices": [], ` + usage + `}`, providers.KindBadAnswer, ""},
		{200, `<html>`, providers.KindBadAnswer, ""},
		{200, choice(`"stop"`, `{"content": "`+strings.Repeat("a", 1<<20)+`"}`), providers.KindBadAnswer, "the answer is over 1 MiB"},
		{204, "", providers.KindBadAnswer, ""},
		{302, "", providers.KindBadAnswer, ""},
		{307, "", providers.KindBadAnswer, ""},
		{400, `{"error": {"message": "no such field"}}`, providers.KindBadRequest, "no such field"},
		{401, `{"error": {"message": "wrong key"}}`, providers.KindAuth, ""},
		{403, `{"error": {"message": "wrong key"}}`, providers.KindAuth, ""},
		{404, `{"error": {"message": "no such model", "code": 404}}`, providers.KindBadRequest, "no such model"},
		{408, "", providers.KindTimeout, ""},
		{429, `{"error": {"message": "slow down"}}`, providers.KindUnavailable, "slow down"},
		{498, "", providers.KindUnavailable, ""},
		{500, "", providers.KindUnavailable, ""},
		{503, `<html>`, providers.KindUnavailable, ""},
		{504, "", providers.KindTimeout, ""},
	} {
		t.Run(fmt.Sprintf("%d %.60s", c.status, c.body), func(t *testing.T) {
			requests.Store(0)
			handle(answers(c.status, c.body))
			got, err := client.Complete(t.Context(), hello)
			if n := requests.Load(); n != 1 {
				t.Errorf("%d requests", n)
			}
			if c.kind == "" {
				if err != nil || got.Text != "hi" {
					t.Errorf("got %+v and %v", got, err)
				}
				return
			}
			message := asError(t, err, providers.Error{Provider: "ours", Kind: c.kind, Status: c.status, RequestID: "req_1"})
			if c.message != "" && message != c.message || c.kind == providers.KindAuth && message != "" {
				t.Errorf("the message is %q", message)
			}
			want := providers.Completion{}
			if strings.HasSuffix(c.body, usage+"}") && message != "the answer is over 1 MiB" {
				want.Usage = providers.Usage{InputTokens: 7, OutputTokens: 3}
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got %+v, want %+v", got, want)
			}
		})
	}

	t.Run("a connection that drops", func(t *testing.T) {
		// The first request leaves a connection open. Only on one of those does the transport of Go ever send again.
		handle(answers(200, choice(`"stop"`, `{"content": "hi"}`)))
		if _, err := client.Complete(t.Context(), hello); err != nil {
			t.Fatal(err)
		}
		requests.Store(0)
		handle(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })
		_, err := client.Complete(t.Context(), hello)
		asError(t, err, providers.Error{Provider: "ours", Kind: providers.KindUnavailable})
		if n := requests.Load(); n != 1 {
			t.Errorf("%d requests", n)
		}
	})

	t.Run("nothing to send again", func(t *testing.T) {
		handle(answers(200, choice(`"stop"`, `{"content": "hi"}`)))
		client := newClient(t, Config{Provider: "ours", Model: "m", BaseURL: server.URL})
		client.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
			if r.GetBody != nil {
				t.Error("with GetBody, the transport of Go can send the request again")
			}
			return http.DefaultTransport.RoundTrip(r)
		})
		if _, err := client.Complete(t.Context(), hello); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("a canceled context", func(t *testing.T) {
		for name, begin := range map[string]func(http.ResponseWriter){
			"before the answer": func(http.ResponseWriter) {},
			"during the answer": func(w http.ResponseWriter) { io.WriteString(w, "{"); w.(http.Flusher).Flush() },
		} {
			ctx, cancel := context.WithCancel(t.Context())
			handle(func(w http.ResponseWriter, r *http.Request) {
				begin(w)
				cancel()
				<-r.Context().Done()
			})
			if _, err := client.Complete(ctx, hello); err != context.Canceled {
				t.Errorf("%s: got %v", name, err)
			}
		}
	})

	t.Run("nobody there", func(t *testing.T) {
		server.Close()
		_, err := client.Complete(t.Context(), hello)
		asError(t, err, providers.Error{Provider: "ours", Kind: providers.KindUnavailable})
	})
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestNoKeyInErrors(t *testing.T) {
	var status int
	var body string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Request-Id", "req_"+fakeKey)
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	defer server.Close()
	client := newClient(t, Config{Provider: "gemini", Model: "m", BaseURL: server.URL, Key: keyOf(t)})
	for _, c := range []struct {
		status     int
		body, want string
	}{
		{401, `{"error": {"message": "Incorrect API key provided: ` + fakeKey + `"}}`, "gemini: auth (HTTP 401) [request req_[secret]]"},
		{400, `{"error": {"message": "API key ` + fakeKey + ` not valid, ` + fakeKey + `"}}`,
			"gemini: bad_request (HTTP 400): API key [secret] not valid, [secret] [request req_[secret]]"},
		{400, `[{"error": {"code": 400, "message": "API key ` + fakeKey + ` not valid"}}]`, // as Gemini is reported to send it
			"gemini: bad_request (HTTP 400): API key [secret] not valid [request req_[secret]]"},
		{400, `{"error": {"message": "Invalid tool call generated", "failed_generation": "my name is Ana"}}`,
			"gemini: bad_request (HTTP 400): Invalid tool call generated [request req_[secret]]"},
	} {
		status, body = c.status, c.body
		if _, err := client.Complete(t.Context(), hello); err == nil || err.Error() != c.want {
			t.Errorf("got %v, want %s", err, c.want)
		}
	}
}

func TestNew(t *testing.T) {
	for _, c := range []struct {
		config Config
		want   string
	}{
		{Config{Provider: "openai"}, `provider "openai": the model is missing`},
		{Config{Provider: "ours", Model: "m"}, `provider "ours": the base URL is missing`},
		{Config{Provider: "ours", Model: "m", BaseURL: "ftp://host/v1"}, `provider "ours": the base URL must be an absolute http or https one`},
		{Config{Provider: "ours", Model: "m", BaseURL: "localhost:11434/v1"}, `provider "ours": the base URL must be an absolute http or https one`},
		{Config{Provider: "ours", Model: "m", BaseURL: "https://me:pass@host/v1"}, `provider "ours": the base URL can't have a user or a query`},
		{Config{Provider: "ours", Model: "m", BaseURL: "https://host/v1?key=abc"}, `provider "ours": the base URL can't have a user or a query`},
	} {
		if _, err := New(c.config); err == nil || err.Error() != c.want {
			t.Errorf("got %v, want %s", err, c.want)
		}
	}
}
