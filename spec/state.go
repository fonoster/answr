package spec

import (
	"maps"
	"slices"
)

// State is a session between two events. The zero State hasn't started. It encodes to JSON and back with nothing lost,
// but its keys are private to this runtime: they aren't part of the format.
type State struct {
	Started bool   `json:"started,omitzero"`
	Ended   bool   `json:"ended,omitzero"` // after a handoff or an end
	Date    string `json:"date,omitzero"`
	Seed    int64  `json:"seed,omitzero"`

	Task    Task   `json:"task,omitzero"`
	Aside   *Task  `json:"aside,omitzero"`   // the flow a lookup interrupted
	Carried Values `json:"carried,omitzero"` // what a finished lookup leaves for the next flow

	Calls   int          `json:"calls,omitzero"` // how many went out, for their ids
	Pending *PendingCall `json:"pending,omitzero"`
	Late    []string     `json:"late,omitzero"` // calls whose result no longer matters
	Kept    []Heard      `json:"kept,omitzero"` // sentences that wait for the pending call, or for the active flow to be over

	Reply    []Say    `json:"reply,omitzero"`    // everything said since the last sentence we heard
	Answered []string `json:"answered,omitzero"` // answer intents in Reply
	Helped   bool     `json:"helped,omitzero"`   // something was answered or done
}

// Task is a flow and what is known in it. Without a flow, it holds the values that outlive one.
type Task struct {
	Flow     string            `json:"flow,omitzero"`
	Slots    Values            `json:"slots,omitzero"`
	Done     map[string]Values `json:"done,omitzero"` // by step: the values a confirm or a call was done with
	Waiting  Waiting           `json:"waiting,omitzero"`
	Before   *Waiting          `json:"before,omitzero"` // after a detour: the question open before it, until the next one
	Partial  Values            `json:"partial,omitzero"`
	Asked    string            `json:"asked,omitzero"` // the slot whose rest we asked for
	Rejected Values            `json:"rejected,omitzero"`
	Accepted bool              `json:"accepted,omitzero"` // the caller took an offer
}

// What the runtime can be waiting for.
const (
	WaitingSlot      = "slot"
	WaitingConfirm   = "confirm"
	WaitingOffer     = "offer"
	WaitingChange    = "change"
	WaitingCompleted = "completed"
)

// Waiting is the open question.
type Waiting struct {
	For   string `json:"for,omitzero"`
	Step  string `json:"step,omitzero"`  // the step that asked
	Slot  string `json:"slot,omitzero"`  // only for a slot
	Offer Values `json:"offer,omitzero"` // slot to the value it takes with a yes
	Text  string `json:"text,omitzero"`  // the question as it was first asked
	Again Say    `json:"again,omitzero"`
}

// PendingCall is a call whose result hasn't come.
type PendingCall struct {
	ID   string `json:"id"`
	Step string `json:"step"`
}

// Clone copies everything that a step of the state machine changes in place.
func (s State) Clone() State {
	s.Task = s.Task.clone()
	if s.Aside != nil {
		aside := s.Aside.clone()
		s.Aside = &aside
	}
	s.Late = slices.Clone(s.Late)
	s.Kept = slices.Clone(s.Kept)
	s.Reply = slices.Clone(s.Reply)
	s.Answered = slices.Clone(s.Answered)
	return s
}

func (t Task) clone() Task {
	t.Slots = maps.Clone(t.Slots)
	t.Done = maps.Clone(t.Done)
	t.Partial = maps.Clone(t.Partial)
	t.Rejected = maps.Clone(t.Rejected)
	return t
}

// Turn is what a matcher may know about the call, and nothing else.
type Turn struct {
	Date     string   // the date of the call, from `start`
	Flow     string   // "" when no flow is active
	Waiting  string   // "", "slot", "confirm", "offer", "change" or "completed"
	Slot     string   // the slot asked for, when Waiting is "slot"
	Slots    Values   // the active flow's values and `context`, not those of a flow set aside
	Partial  Values   // slot to the part heard so far, such as a first name
	Asked    bool     // we already asked for the rest of that part
	Rejected Values   // slot to the value it had when the caller said an invalid one
	Answered []string // answer intents in our last reply
}

// Turn gives a matcher its view of the call.
func (s State) Turn() Turn {
	return Turn{
		Date:     s.Date,
		Flow:     s.Task.Flow,
		Waiting:  s.Task.Waiting.For,
		Slot:     s.Task.Waiting.Slot,
		Slots:    maps.Clone(s.Task.Slots),
		Partial:  maps.Clone(s.Task.Partial),
		Asked:    s.Task.Asked != "",
		Rejected: maps.Clone(s.Task.Rejected),
		Answered: slices.Clone(s.Answered),
	}
}
