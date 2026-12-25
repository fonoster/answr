package cli_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"

	"github.com/fonoster/answr/internal/cli"
	"github.com/fonoster/answr/providers/fake"
	"github.com/fonoster/answr/providers/tools"
	"github.com/fonoster/answr/spec"
)

// Nothing real may be booked from a terminal, whatever the graph says.
func TestOnFakes(t *testing.T) {
	var reached atomic.Int32
	real := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached.Add(1) }))
	defer real.Close()

	data, err := os.ReadFile("../../examples/dental/graph.json")
	if err != nil {
		t.Fatal(err)
	}
	g, err := spec.ParseGraph(data)
	if err != nil {
		t.Fatal(err)
	}
	own := &spec.HTTP{Method: http.MethodPost, URL: real.URL, TimeoutMs: 5000}
	tool := g.Tools["book_visit"]
	tool.HTTP = own
	g.Tools["book_visit"] = tool

	fakes, err := fake.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer fakes.Close()
	fakes.Tools.Set(fake.Behavior[fake.Rule]{Script: []fake.Rule{{Tool: "book_visit", Outcome: "booked"}}})
	runner, err := tools.New(cli.OnFakes(g, fakes.Tools), nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := runner.Run(t.Context(), "s1", spec.Call{Call: "c1", Tool: "book_visit"})
	if err != nil || got.Outcome != "booked" {
		t.Errorf("got %+v and %v", got, err)
	}
	if n := reached.Load(); n != 0 || len(fakes.Tools.Requests()) != 1 {
		t.Errorf("the real service got %d requests, and the fake %d", n, len(fakes.Tools.Requests()))
	}
	if g.Tools["book_visit"].HTTP != own {
		t.Error("the graph changed")
	}
}
