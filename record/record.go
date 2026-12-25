// Package record turns a call into a vCon. See "Call records" in spec/answr.md.
//
// A record has everything that was said, so it isn't for a log. The types here leave it out when they are logged with slog.
package record

import (
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/fonoster/answr/core"
	"github.com/fonoster/answr/notes"
	"github.com/fonoster/answr/session"
	"github.com/fonoster/answr/spec"
)

// The parties, by their place in the vCon.
const (
	caller = 0
	agent  = 1
)

// VCon is the part of draft-ietf-vcon-vcon-core-04 that a record uses.
type VCon struct {
	Version   string     `json:"vcon"`
	UUID      string     `json:"uuid"`
	CreatedAt string     `json:"created_at"` // the start of the call
	UpdatedAt string     `json:"updated_at"` // the last thing that happened in it
	Parties   []Party    `json:"parties"`
	Dialog    []Dialog   `json:"dialog"`
	Analysis  []Analysis `json:"analysis"`
}

// Party is who took part.
type Party struct {
	Type string `json:"type"`
	Name string `json:"name,omitzero"`
	UUID string `json:"uuid,omitzero"` // of the agent: the digest of its bundle
}

// Dialog is something that one party said.
type Dialog struct {
	Type      string `json:"type"`
	Start     string `json:"start,omitzero"`
	Parties   int    `json:"parties"`
	MediaType string `json:"mediatype"`
	Body      string `json:"body"` // of the agent: only what was heard
	Encoding  string `json:"encoding"`
}

// Analysis holds the trace.
type Analysis struct {
	Type      string `json:"type"`
	Dialog    []int  `json:"dialog,omitzero"`
	MediaType string `json:"mediatype"`
	Vendor    string `json:"vendor"`
	Schema    string `json:"schema"`
	Body      Trace  `json:"body"`
	Encoding  string `json:"encoding"`
}

// Trace is the body of the answr_trace.
type Trace struct {
	Session   string         `json:"session"`
	Status    session.Status `json:"status"`
	Sensitive []string       `json:"sensitive"` // slots whose values a redactor should look for
	Events    []Event        `json:"events"`
	Notes     []notes.Note   `json:"notes,omitzero"`
}

// Event is one event of the state machine and what came of it.
type Event struct {
	At      string        `json:"at"`
	Dialog  []int         `json:"dialog,omitzero"` // what was said in it
	Event   spec.Event    `json:"event"`
	Error   string        `json:"error,omitzero"` // why a tool or the live LLM failed
	Moves   []core.Move   `json:"moves,omitzero"`
	Effects []spec.Effect `json:"effects,omitzero"` // a say without a line came from the live LLM
}

// LogValue keeps what was said out of logs.
func (v VCon) LogValue() slog.Value { return slog.GroupValue(slog.String("uuid", v.UUID)) }

// Options say which call it is.
type Options struct {
	Session string // the id that its tools get
	Agent   string // its name
	Bundle  *spec.Bundle
	Now     func() time.Time // nil is time.Now
}

// Call collects one call. Its methods must not run at the same time.
type Call struct {
	now   func() time.Time
	vcon  VCon
	trace Trace
	reply []int // the dialog of the last reply
	cut   bool  // the host said how much of the last reply was heard
}

// New starts the record of a call. Its Watch goes into the options of the session.
func New(o Options) *Call {
	if o.Now == nil {
		o.Now = time.Now
	}
	slots := o.Bundle.Graph.Slots
	sensitive := slices.DeleteFunc(slices.Sorted(maps.Keys(slots)), func(name string) bool { return !slots[name].Sensitive })
	at := stamp(o.Now())
	return &Call{
		now: o.Now,
		vcon: VCon{
			Version: "0.4.0", UUID: uuid.New().String(), CreatedAt: at, UpdatedAt: at,
			Parties: []Party{caller: {Type: "person"}, agent: {Type: "bot", Name: o.Agent, UUID: o.Bundle.Digest}},
		},
		trace: Trace{Session: o.Session, Sensitive: sensitive},
	}
}

// LogValue keeps what was said out of logs.
func (c *Call) LogValue() slog.Value { return c.vcon.LogValue() }

// Watch adds a step of the session.
func (c *Call) Watch(step session.Step) {
	at := stamp(c.now())
	c.vcon.UpdatedAt = at
	e := Event{At: at, Event: step.Event, Moves: step.Moves, Effects: step.Effects}
	if step.Err != nil {
		e.Error = step.Err.Error()
	}
	if heard, ok := step.Event.(spec.Heard); ok {
		if heard.Unheard && !c.cut {
			c.Interrupted("")
		}
		c.reply, c.cut = nil, false
		e.Dialog = append(e.Dialog, c.say(caller, at, heard.Text))
	}
	if _, ok := step.Event.(spec.Silence); ok { // its reply is one of its own
		c.reply, c.cut = nil, false
	}
	if text := (session.Reply{Steps: []session.Step{step}}).Text(); text != "" {
		i := c.say(agent, at, text)
		e.Dialog, c.reply = append(e.Dialog, i), append(c.reply, i)
	}
	c.trace.Events = append(c.trace.Events, e)
}

// Said adds what the agent said without the session: its voice failed, and this took the place of the reply.
func (c *Call) Said(text string) {
	at := stamp(c.now())
	c.vcon.UpdatedAt = at
	c.reply, c.cut = []int{c.say(agent, at, text)}, true // the caller heard it, although not the reply
}

func (c *Call) say(party int, at, text string) int {
	c.vcon.Dialog = append(c.vcon.Dialog, textOf(party, at, text))
	return len(c.vcon.Dialog) - 1
}

func textOf(party int, at, text string) Dialog {
	return Dialog{Type: "text", Start: at, Parties: party, MediaType: "text/plain", Body: text, Encoding: "none"}
}

// Interrupted keeps only the words that the caller heard of the last reply. The trace has all of it.
func (c *Call) Interrupted(heard string) {
	c.cut = true
	for _, i := range c.reply {
		d := &c.vcon.Dialog[i]
		if rest, all := strings.CutPrefix(heard, d.Body); all {
			heard = strings.TrimSpace(rest)
			continue
		}
		d.Body, heard = heard, ""
	}
}

// VCon is the record so far. s is the session of the call. It can be asked for at any time, also of a call that never ends,
// and later ones have the same uuid.
func (c *Call) VCon(s *session.Session) VCon {
	v, t := c.vcon, c.trace
	t.Status, t.Notes, t.Events = s.Status(), s.Notes(), slices.Clone(t.Events)
	v.Dialog = slices.Clone(v.Dialog)
	if left := s.Words().Text; left != "" { // the call was cut off before the turn ended. The notes have when
		v.Dialog = append(v.Dialog, textOf(caller, "", left))
	}
	all := make([]int, len(v.Dialog))
	for i := range all {
		all[i] = i
	}
	v.Analysis = []Analysis{{
		Type: "answr_trace", Dialog: all, MediaType: "application/json", Vendor: "Answr", Schema: "answr_trace 0.1",
		Body: t, Encoding: "json",
	}}
	return v
}

func stamp(t time.Time) string { return t.UTC().Truncate(time.Millisecond).Format(time.RFC3339Nano) }
