package tools

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/fake"
	"github.com/fonoster/answr/providers/secret"
	"github.com/fonoster/answr/spec"
)

const fakeKey = "not-a-real-key"

func start(t *testing.T) *fake.Providers {
	t.Helper()
	p, err := fake.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}

func newRunner(t *testing.T, tools map[string]spec.Tool, names secret.Names) *Runner {
	t.Helper()
	r, err := New(&spec.Graph{Tools: tools}, names)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// anyStatus is a tool whose outcome "done" fits every answer the tests script.
func anyStatus(h *spec.HTTP) spec.Tool {
	return spec.Tool{HTTP: h, Outcomes: spec.Ordered[spec.Outcome]{
		{Name: "done", Value: spec.Outcome{When: &spec.When{Status: []int{200, 401}}}},
	}}
}

func TestNew(t *testing.T) {
	t.Setenv("ANSWR_TEST_KEY", fakeKey)
	t.Setenv("ANSWR_TEST_BROKEN_KEY", fakeKey+"\nX-Other: 1")
	names := secret.Names{"clinic": "${ANSWR_TEST_KEY}", "broken": "secret://env/ANSWR_TEST_BROKEN_KEY", "unset": "${ANSWR_TEST_UNSET}"}
	build := func(url string, headers map[string]string) error {
		_, err := New(&spec.Graph{Tools: map[string]spec.Tool{
			"check":  {HTTP: &spec.HTTP{Method: "POST", URL: url, Headers: headers, TimeoutMs: 1000}},
			"client": {},
		}}, names)
		return err
	}
	const url = "https://clinic.example/check?room=2"
	if err := build(url, map[string]string{"Authorization": "secret://clinic", "X-Shard": "2"}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, url string
		headers   map[string]string
		want      string
		value     string // what the error can't say
	}{
		{"a relative URL", "/hidden", nil, "absolute", "hidden"},
		{"a URL without a host", "https:///hidden", nil, "absolute", "hidden"},
		{"another scheme", "ftp://hidden.example/", nil, "absolute", "hidden"},
		{"not a URL", "https://hidden.example/%zz", nil, "absolute", "hidden"},
		{"a user and password", "https://me:hidden@clinic.example/", nil, "user", "hidden"},
		{"a secret in the URL", "https://clinic.example/?key=secret://clinic", nil, "secret", fakeKey},
		{"its own key", url, map[string]string{"idempotency-key": "hidden"}, "idempotency-key", "hidden"},
		{"its own content type", url, map[string]string{"CONTENT-TYPE": "hidden"}, "CONTENT-TYPE", "hidden"},
		{"a secret after other text", url, map[string]string{"Authorization": "Bearer secret://clinic"}, "whole", "Bearer"},
		{"a secret before other text", url, map[string]string{"Authorization": "secret://clinic hidden"}, "whole", "hidden"},
		{"a mistake after an unknown secret", url, map[string]string{"Authorization": "secret://other", "Idempotency-Key": "hidden"}, "Idempotency-Key", "hidden"},
		{"a secret that isn't set", url, map[string]string{"Authorization": "secret://unset"}, "ANSWR_TEST_UNSET", fakeKey},
		{"a line break in a secret", url, map[string]string{"Authorization": "secret://broken"}, "line break", fakeKey},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := build(c.url, c.headers)
			if err == nil {
				t.Fatal("no error")
			}
			if text := err.Error(); !strings.Contains(text, `"check"`) || !strings.Contains(text, c.want) || strings.Contains(text, c.value) {
				t.Errorf("got %q, want the tool and %q, without %q", text, c.want, c.value)
			}
		})
	}
}

func TestUncallable(t *testing.T) {
	p := start(t)
	keyed := p.Tools.HTTP("keyed")
	keyed.Headers = map[string]string{"Authorization": "secret://bank"}
	r := newRunner(t, map[string]spec.Tool{"check": anyStatus(p.Tools.HTTP("check")), "keyed": anyStatus(keyed), "client": {}}, nil)
	uncallable := r.Uncallable()
	if len(uncallable) != 2 || uncallable["client"] != ErrNoHTTP || !errors.Is(uncallable["keyed"], secret.ErrNoName) {
		t.Errorf("got %v", uncallable)
	}
	for name, want := range map[string]string{
		"client": `tool "client": it has no http`,
		"keyed":  `tool "keyed": the header Authorization: secret "bank": no secret has this name`,
	} {
		got, err := r.Run(t.Context(), "s1", spec.Call{Call: "c1", Tool: name})
		if (!reflect.DeepEqual(got, spec.ToolResult{Call: "c1", Outcome: "error"})) || err == nil || err.Error() != want ||
			!errors.Is(err, uncallable[name]) {
			t.Errorf("%s: got %v (%v)", name, got, err)
		}
	}
	if n := len(p.Tools.Requests()); n != 0 {
		t.Errorf("got %d requests", n)
	}
}

func TestRun(t *testing.T) {
	p := start(t)
	gone := httptest.NewServer(nil)
	gone.Close()
	r := newRunner(t, map[string]spec.Tool{
		"check":  anyStatus(p.Tools.HTTP("check")),
		"gone":   anyStatus(&spec.HTTP{Method: "POST", URL: gone.URL, TimeoutMs: 5000}),
		"client": {},
	}, nil)
	for _, c := range []struct {
		name, tool, session string
		behavior            fake.Behavior[fake.Rule]
		outcome             string
		requests            int
	}{
		{"a tool with no http", "client", "s1", fake.Behavior[fake.Rule]{}, "error", 0},
		{"an unknown tool", "other", "s1", fake.Behavior[fake.Rule]{}, "error", 0},
		{"no session", "check", "", fake.Behavior[fake.Rule]{}, "error", 0},
		{"a quote in the session", "check", `s"1`, fake.Behavior[fake.Rule]{}, "error", 0},
		{"a backslash in the session", "check", `s\1`, fake.Behavior[fake.Rule]{}, "error", 0},
		{"a line break in the session", "check", "s\n1", fake.Behavior[fake.Rule]{}, "error", 0},
		{"a session that isn't ASCII", "check", "sesión", fake.Behavior[fake.Rule]{}, "error", 0},
		{"a failed connection", "gone", "s1", fake.Behavior[fake.Rule]{}, "error", 0},
		{"a body of 1 MiB", "check", "s1", text(1 << 20), "done", 1},
		{"a body over 1 MiB", "check", "s1", text(1<<20 + 1), "error", 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			p.Reset()
			p.Tools.Set(c.behavior)
			got, err := r.Run(t.Context(), c.session, spec.Call{Call: "c1", Tool: c.tool})
			if want := (spec.ToolResult{Call: "c1", Outcome: c.outcome}); !reflect.DeepEqual(got, want) || (err != nil) != (c.outcome == "error") {
				t.Errorf("got %v (%v), want %v", got, err, want)
			}
			if n := len(p.Tools.Requests()); n != c.requests {
				t.Errorf("got %d requests, want %d", n, c.requests)
			}
		})
	}

	t.Run("a context that ends before timeoutMs", func(t *testing.T) {
		p.Reset()
		p.Tools.Set(fake.Behavior[fake.Rule]{FailNext: providers.KindTimeout})
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		began := time.Now()
		got, err := r.Run(ctx, "s1", spec.Call{Call: "c1", Tool: "check"})
		if got.Outcome != "error" || err == nil {
			t.Errorf("got %v (%v)", got, err)
		}
		if took := time.Since(began); took > 4*time.Second {
			t.Errorf("it took %v", took)
		}
	})
}

func text(size int) fake.Behavior[fake.Rule] {
	return fake.Behavior[fake.Rule]{Script: []fake.Rule{{Tool: "check", Status: 200, Text: strings.Repeat("a", size)}}}
}

func TestRetry(t *testing.T) {
	p := start(t)
	h := p.Tools.HTTP("book")
	h.TimeoutMs = 300
	r := newRunner(t, map[string]spec.Tool{"book": {HTTP: h, Outcomes: spec.Ordered[spec.Outcome]{{Name: "booked"}}}}, nil)
	p.Tools.Set(fake.Behavior[fake.Rule]{
		FailNext: providers.KindTimeout,
		Script:   []fake.Rule{{Tool: "book", Outcome: "booked"}},
	})
	call := spec.Call{Call: "c1", Tool: "book", Arguments: spec.Values{"day": "friday"}}
	for i, c := range []struct{ session, outcome string }{{"s1", "error"}, {"s1", "booked"}, {"s2", "booked"}} {
		if got, err := r.Run(t.Context(), c.session, call); got.Outcome != c.outcome {
			t.Errorf("run %d: got %v (%v), want %s", i+1, got, err, c.outcome)
		}
	}
	var keys []string
	for _, request := range p.Tools.Requests() {
		keys = append(keys, request.Headers.Get("Idempotency-Key"))
	}
	if want := []string{`"s1/c1"`, `"s1/c1"`, `"s2/c1"`}; !reflect.DeepEqual(keys, want) {
		t.Errorf("got keys %q, want %q", keys, want)
	}
}

func TestSecret(t *testing.T) {
	t.Setenv("ANSWR_TEST_KEY", fakeKey)
	p := start(t)
	gone := httptest.NewServer(nil)
	gone.Close()
	headers := map[string]string{"Authorization": "secret://clinic"}
	check := p.Tools.HTTP("check")
	check.Headers = headers
	refused := anyStatus(check)
	refused.Outcomes[0].Value.When.Status = []int{200}
	r := newRunner(t, map[string]spec.Tool{
		"check": refused,
		"gone":  anyStatus(&spec.HTTP{Method: "GET", URL: gone.URL + "/visits?room=blue", Headers: headers, TimeoutMs: 5000}),
	}, secret.Names{"clinic": "Bearer ${ANSWR_TEST_KEY}"})
	p.Tools.Set(fake.Behavior[fake.Rule]{RejectKey: true})

	for _, tool := range []string{"check", "gone"} {
		got, err := r.Run(t.Context(), "s1", spec.Call{Call: "c1", Tool: tool, Arguments: spec.Values{"name": "Jane"}})
		if got.Outcome != "error" || err == nil {
			t.Fatalf("%s: got %v (%v)", tool, got, err)
		}
		for _, hidden := range []string{fakeKey, "Jane", "blue"} {
			if strings.Contains(err.Error(), hidden) {
				t.Errorf("%s: the error has %q: %v", tool, hidden, err)
			}
		}
	}
	if got := p.Tools.Requests()[0].Headers.Get("Authorization"); got != "Bearer "+fakeKey {
		t.Errorf("the service got the key %q", got)
	}
}

// A service that doesn't speak HTTP well makes net/http quote its answer.
func TestSecretInBrokenAnswer(t *testing.T) {
	for name, raw := range map[string]string{
		"not HTTP":     "Incorrect key " + fakeKey + "\r\n\r\n",
		"bad location": "HTTP/1.1 302 Found\r\nLocation: http://%zz/" + fakeKey + "\r\nContent-Length: 0\r\n\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				conn, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				defer conn.Close()
				conn.Write([]byte(raw))
			}))
			defer broken.Close()
			r := newRunner(t, map[string]spec.Tool{"check": anyStatus(&spec.HTTP{Method: "POST", URL: broken.URL, TimeoutMs: 5000})}, nil)
			got, err := r.Run(t.Context(), "s1", spec.Call{Call: "c1", Tool: "check"})
			if got.Outcome != "error" || err == nil || strings.Contains(err.Error(), fakeKey) {
				t.Errorf("got %v (%v)", got, err)
			}
		})
	}
}

func TestDental(t *testing.T) {
	read := func(name string) []byte {
		data, err := os.ReadFile("../../examples/dental/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	graph, err := spec.ParseGraph(read("graph.json"))
	if err != nil {
		t.Fatal(err)
	}
	rules, err := fake.LoadRules(read("fake-tools.json"))
	if err != nil {
		t.Fatal(err)
	}
	p := start(t)
	p.Tools.Set(fake.Behavior[fake.Rule]{Script: rules})
	for name, tool := range graph.Tools {
		tool.HTTP = p.Tools.HTTP(name)
		graph.Tools[name] = tool
	}
	r, err := New(graph, nil)
	if err != nil {
		t.Fatal(err)
	}

	run := func(tool string, arguments spec.Values, want spec.ToolResult) {
		t.Helper()
		got, err := r.Run(t.Context(), "s1", spec.Call{Call: "c1", Tool: tool, Arguments: arguments})
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s %v: got %v (%v), want %v", tool, arguments, got, err, want)
		}
	}
	run("check_availability", spec.Values{"day": "friday", "time": "09:00"},
		spec.ToolResult{Call: "c1", Outcome: "taken", Fields: map[string]any{"offer_day": "friday", "offer_time": "10:30"}})

	tested := map[string]bool{}
	for _, rule := range rules {
		// No earlier rule fits these, so each rule is the one that answers its own arguments.
		arguments := spec.Values{"service": "cleaning", "day": "tuesday", "time": "09:00", "name": "Nobody Known"}
		maps.Copy(arguments, rule.Arguments)
		run(rule.Tool, arguments, spec.ToolResult{Call: "c1", Outcome: rule.Outcome, Fields: rule.Fields})
		tested[rule.Tool] = true
	}
	if len(tested) != 6 || len(graph.Tools) != 6 {
		t.Errorf("tested %d of %d tools, want 6", len(tested), len(graph.Tools))
	}
}
