// Package notes keeps what the components of a call found, and decides from it when the caller is done.
package notes

import (
	"log/slog"
	"slices"

	"github.com/fonoster/answr/spec"
)

// Note is what one component found in a call. It has one of Words and Reading.
type Note struct {
	By      string        `json:"by"` // the component that wrote it: Typed or Intent
	Words   *Words        `json:"words,omitzero"`
	Reading *spec.Reading `json:"reading,omitzero"` // what the words before it mean
}

// The components.
const (
	Typed  = "typed"
	Intent = "intent"
)

// Words are what the caller said.
type Words struct {
	Text    string `json:"text"`
	Final   bool   `json:"final,omitzero"`   // the host knows that the caller is done: typed text, or its own timer. The reading is then always complete
	Unheard bool   `json:"unheard,omitzero"` // the host knows that the last reply never reached the caller. It changes nothing in the reading
}

// Call has the notes of a call, in the order in which they came. The zero Call has none.
// Its methods change nothing: With gives another Call.
type Call struct {
	notes []Note
	open  int // where the open turn starts
}

// With gives a call that also has n.
func (c Call) With(n Note) Call {
	c.notes = append(slices.Clip(c.notes), clone(n)) // Clip, or two calls that grow from this one would share the new note
	return c
}

// Words are what the caller has said in the open turn. Later words replace earlier ones, since a host sends the sentence
// again as it grows.
func (c Call) Words() Words {
	w, _ := c.turn()
	return w
}

// Notes gives a copy of the notes.
func (c Call) Notes() []Note {
	out := slices.Clone(c.notes)
	for i, n := range out {
		out[i] = clone(n)
	}
	return out
}

// LogValue keeps what the caller said out of logs.
func (c Call) LogValue() slog.Value { return slog.GroupValue(slog.Int("notes", len(c.notes))) }

// Next is the turn. When the caller is done it gives what they said, and a Call whose next words open a new turn.
// It gives nil to wait.
func Next(c Call) (Call, *spec.Heard) {
	w, r := c.turn()
	if r == nil || !r.Complete {
		return c, nil
	}
	c.open = len(c.notes)
	return c, &spec.Heard{Text: w.Text, Unheard: w.Unheard, Reading: *r}
}

// turn gives the last words of the open turn and their reading, or nil when they have none yet.
func (c Call) turn() (w Words, r *spec.Reading) {
	for _, n := range c.notes[c.open:] {
		switch {
		case n.Words != nil:
			w, r = *n.Words, nil
		case n.Reading != nil:
			r = n.Reading
		}
	}
	return w, r
}

func clone(n Note) Note {
	n.Words, n.Reading = copied(n.Words), copied(n.Reading)
	if r := n.Reading; r != nil {
		r.Intents, r.Values = slices.Clone(r.Intents), slices.Clone(r.Values)
		for i, v := range r.Values {
			r.Values[i].Slot, r.Values[i].Problem = copied(v.Slot), copied(v.Problem)
		}
	}
	return n
}

func copied[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
