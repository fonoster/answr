package main

import (
	"os"
	"slices"
	"testing"

	"github.com/fonoster/answr/spec"
)

// The dental agent of a release has only recordings, so a line without one is silence.
func TestSilent(t *testing.T) {
	data, err := os.ReadFile("../../examples/dental/by-hand/graph.json")
	if err != nil {
		t.Fatal(err)
	}
	g, err := spec.ParseGraph(data)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := silent(g); err != nil || len(got) > 0 {
		t.Errorf("can't be recorded: %v, %v", got, err)
	}

	// ask.checkup is a case, and a question by itself too.
	for _, id := range []string{"common.greeting", "ask.checkup"} {
		line := g.Lines[id]
		line.Text = "Hi, {name}."
		g.Lines[id] = line
	}
	got, err := silent(g)
	if want := []string{"ask.checkup", "common.greeting"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("got %v, %v, want %v", got, err, want)
	}
}
