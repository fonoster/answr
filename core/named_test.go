package core

import (
	"strings"
	"testing"

	"github.com/fonoster/answr/spec"
)

func TestSPC088_AVoiceWithOnlyRecordingsLeavesOutTheCaseWithAName(t *testing.T) {
	g, err := spec.ParseGraph(read(t, "../examples/dental/by-hand/graph.json"))
	if err != nil {
		t.Fatal(err)
	}
	const confirm = "book_visit.confirm"
	if len(g.Lines[confirm].Cases) != 1 {
		t.Fatalf("%s has %d cases", confirm, len(g.Lines[confirm].Cases))
	}
	only := OnlyRecorded(g, func(string) bool { return true })
	if n := len(only.Lines[confirm].Cases); n != 0 || strings.Contains(only.Lines[confirm].Text, "{name}") {
		t.Errorf("%d cases stay, next to %q", n, only.Lines[confirm].Text)
	}
	if len(only.Lines["book_visit.service"].Cases) == 0 {
		t.Error("the cases with a recording are gone")
	}
	if len(g.Lines[confirm].Cases) != 1 {
		t.Error("the graph it got has changed")
	}
}
