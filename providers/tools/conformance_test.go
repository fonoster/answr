package tools

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/fake"
	"github.com/fonoster/answr/spec"
)

type conformanceCase struct {
	ID      string           `json:"id"`
	Title   string           `json:"title"`
	Format  string           `json:"format"`
	Tool    spec.Tool        `json:"tool"`
	Session string           `json:"session"`
	Call    spec.Call        `json:"call"`
	Answer  jsontext.Value   `json:"answer"` // an answer, or "timeout"
	Request *expectedRequest `json:"request"`
	Result  spec.ToolResult  `json:"result"`
}

type answer struct {
	Status  int               `json:"status"`
	Body    jsontext.Value    `json:"body"`
	Text    string            `json:"text"`
	Headers map[string]string `json:"headers"`
}

type expectedRequest struct {
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Headers map[string]string `json:"headers"`
	Body    any               `json:"body"`
}

func TestConformance(t *testing.T) {
	files, err := filepath.Glob("../../spec/conformance/ENG-*.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no ENG cases in spec/conformance")
	}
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
		if header.Format == "chat" || header.Format == "realtime" { // for engine
			continue
		}
		t.Run(strings.TrimSuffix(filepath.Base(file), ".json"), func(t *testing.T) { runCase(t, file, data) })
	}
}

func runCase(t *testing.T, file string, data []byte) {
	var c conformanceCase
	if err := json.Unmarshal(data, &c, json.RejectUnknownMembers(true)); err != nil {
		t.Fatal(err)
	}
	if want := strings.TrimSuffix(filepath.Base(file), ".json"); c.ID != want {
		t.Fatalf("id is %q in the file of %s", c.ID, want)
	}
	if c.Format != "tool_http" {
		t.Fatalf("unknown format %q", c.Format)
	}

	p := start(t)
	path, _, _ := strings.Cut(c.Tool.HTTP.URL, "?")
	p.Tools.Set(behavior(t, strings.TrimPrefix(path, "/tools/"), c.Answer))
	c.Tool.HTTP.URL = p.Tools.URL() + c.Tool.HTTP.URL
	got, err := newRunner(t, map[string]spec.Tool{c.Call.Tool: c.Tool}, nil).Run(t.Context(), c.Session, c.Call)
	if !reflect.DeepEqual(got, c.Result) {
		t.Errorf("%s\n got %v (%v)\nwant %v", c.Title, got, err, c.Result)
	}
	if (err != nil) != (got.Outcome == spec.OutcomeError) {
		t.Errorf("the outcome is %q and err is %v", got.Outcome, err)
	}

	requests := p.Tools.Requests()
	if len(requests) != 1 {
		t.Fatalf("got %d requests, want 1", len(requests))
	}
	if c.Request != nil {
		wantRequest(t, requests[0], *c.Request)
	}
}

func behavior(t *testing.T, tool string, data jsontext.Value) fake.Behavior[fake.Rule] {
	t.Helper()
	if string(data) == `"timeout"` {
		return fake.Behavior[fake.Rule]{FailNext: providers.KindTimeout}
	}
	var a answer
	if err := json.Unmarshal(data, &a, json.RejectUnknownMembers(true)); err != nil {
		t.Fatal(err)
	}
	return fake.Behavior[fake.Rule]{Script: []fake.Rule{
		{Tool: tool, Status: a.Status, Body: a.Body, Text: a.Text, Headers: a.Headers},
	}}
}

func wantRequest(t *testing.T, got fake.Request, want expectedRequest) {
	t.Helper()
	if got.Method != want.Method || got.Path != want.Path {
		t.Errorf("got %s %s, want %s %s", got.Method, got.Path, want.Method, want.Path)
	}
	for name, value := range want.Headers {
		if sent := got.Headers[http.CanonicalHeaderKey(name)]; !reflect.DeepEqual(sent, []string{value}) {
			t.Errorf("%s is %q, want %q", name, sent, value)
		}
	}
	var body any
	if got.Body != nil {
		if err := json.Unmarshal(got.Body, &body); err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(body, want.Body) {
		t.Errorf("got body %v, want %v", body, want.Body)
	}
}
