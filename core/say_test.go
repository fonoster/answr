package core

import (
	"testing"

	"github.com/fonoster/answr/spec"
)

func TestRenderText(t *testing.T) {
	for _, c := range []struct {
		text  string
		value any
		want  string
	}{
		{"for {x} people", 12000000000.0, "For 12000000000 people"},
		{"{x} people", 2.0, "2 people"},
		{"¿{x}?", "élena", "¿Élena?"},
		{"insured: {x}", true, "Insured: yes"},
	} {
		tr := &turn{graph: &spec.Graph{
			Entities: map[string]spec.Entity{"e": {Values: map[string]spec.EntityValue{"true": {Say: "yes"}}}},
			Slots:    map[string]spec.Slot{"x": {Entity: "e"}},
			Lines:    map[string]spec.Line{"line": {Text: c.text}},
		}}
		tr.fill("x", c.value)
		if got := tr.render("line").Text; got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}
