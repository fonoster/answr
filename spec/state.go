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

	Task    Task     `json:"task,omitzero"`
	Aside   *Task    `json:"aside,omitzero"`   // the flow a lookup interrupted
	Carried Values   `json:"carried,omitzero"` // what a finished lookup leaves for the next flow
	Found   []string `json:"found,omitzero"`   // the slots in Carried that its tools filled
	Known   Values   `json:"known,omitzero"`   // the last value of each slot that is kept for the call
	Over    []Over   `json:"over,omitzero"`    // flows that finished or failed since the last reply that was heard

	Calls   int          `json:"calls,omitzero"` // how many went out, for their ids
	Pending *PendingCall `json:"pending,omitzero"`
	Late    []string     `json:"late,omitzero"`  // calls whose result no longer matters
	Heard   int          `json:"heard,omitzero"` // how many sentences we heard, for their numbers
	Kept    []Kept       `json:"kept,omitzero"`  // sentences that wait for the pending call, the live model, or the flow set aside

	Requests []Request      `json:"requests,omitzero"` // what the caller asked for and hasn't started, in order
	Owned    map[string]int `json:"owned,omitzero"`    // slot to how many sentences we had heard when a request with this value of its own started

	Live    *LiveTurn      `json:"live,omitzero"`    // the sentence the live model has
	Stale   int            `json:"stale,omitzero"`   // answers of the live model that still come and no longer matter
	Handled map[string]int `json:"handled,omitzero"` // by handler: how often it ran since its count started over
	Unsure  []PendingCall  `json:"unsure,omitzero"`  // writes that ended in an error, so nobody knows if they were done

	Reply    []Say    `json:"reply,omitzero"`    // everything said since the last sentence we heard
	Answered []string `json:"answered,omitzero"` // answer intents that Reply is about
	Helped   bool     `json:"helped,omitzero"`   // something was answered or done

	Offers int `json:"offers,omitzero"` // how often we offered more help

	Past    map[string]int    `json:"past,omitzero"`    // by intent and `tool.outcome`: the number of the sentence it was last heard in, or came after
	Times   map[string]int    `json:"times,omitzero"`   // by line of a reply with replies: how often it was its turn
	Fitting Values            `json:"fitting,omitzero"` // slot to the value that a reply offered
	About   map[string]string `json:"about,omitzero"`   // slot to the intent that offered a value for it, or emptied it
	Cut     map[string]bool   `json:"cut,omitzero"`     // slots that no longer take the value of another
	Dropped string            `json:"dropped,omitzero"` // the intent after which no flow starts

	Questions []Question `json:"questions,omitzero"` // what replies asked and the caller still has to answer. The last one is asked first

	Said map[string]int `json:"said,omitzero"` // by text: how often we said it, of the lines with more than one wording
}

// Task is a flow and what is known in it. Without a flow, it holds the values that outlive one.
type Task struct {
	Flow     string            `json:"flow,omitzero"`
	Slots    Values            `json:"slots,omitzero"`
	Done     map[string]Values `json:"done,omitzero"` // by step: the values a confirm or a call was done with
	Waiting  Waiting           `json:"waiting,omitzero"`
	Before   *Waiting          `json:"before,omitzero"` // after a detour: the question open before it, until the next one
	Own      map[string]bool   `json:"own,omitzero"`    // slots kept for the call whose value is only for this task, as for somebody else
	Partial  Values            `json:"partial,omitzero"`
	Asked    string            `json:"asked,omitzero"` // the slot whose rest we asked for
	Rejected Values            `json:"rejected,omitzero"`
	Accepted int               `json:"accepted,omitzero"` // the number of the sentence that took an offer
	Refused  int               `json:"refused,omitzero"`  // the number of a sentence with a no that the next write has to answer
	Unclear  int               `json:"unclear,omitzero"`  // up to this sentence, a value could be for a lookup, so it doesn't end a no
	Hold     string            `json:"hold,omitzero"`     // the intent that made it wait
	Cleared  map[string]bool   `json:"cleared,omitzero"`  // the intents that emptied their slots
	Given    map[string]int    `json:"given,omitzero"`    // by entity: the number of the last sentence that gave this flow a value
}

// What the runtime can be waiting for.
const (
	WaitingSlot      = "slot"
	WaitingConfirm   = "confirm"
	WaitingOffer     = "offer"
	WaitingChange    = "change"
	WaitingCompleted = "completed"
	WaitingQuestion  = "question" // a yes or no question of a reply, which agrees to nothing
)

// Waiting is the open question.
type Waiting struct {
	For   string `json:"for,omitzero"`
	Step  string `json:"step,omitzero"`  // the step that asked
	Slot  string `json:"slot,omitzero"`  // only for a slot
	Offer Values `json:"offer,omitzero"` // slot to the value it takes with a yes
	Line  string `json:"line,omitzero"`  // the line that first asked
	Text  string `json:"text,omitzero"`  // and what it said
	Again Say    `json:"again,omitzero"`

	Room    bool     `json:"room,omitzero"`    // it wasn't the last thing we said, so a yes isn't to it
	Back    bool     `json:"back,omitzero"`    // it came back once by itself. Or, for a question, it offers to go on
	Yes     string   `json:"yes,omitzero"`     // only for a question: the intent that a yes stands for
	No      string   `json:"no,omitzero"`      // the same for a no
	Instead *Waiting `json:"instead,omitzero"` // only for a question: the one it was asked in place of

	Unasked string `json:"unasked,omitzero"` // a line that asks this once nothing waits: nobody heard the question yet
}

// PendingCall is a call whose result hasn't come.
type PendingCall struct {
	ID        string `json:"id"`
	Step      string `json:"step"`
	Tool      string `json:"tool"`
	Arguments Values `json:"arguments"`
	Objected  bool   `json:"objected,omitzero"` // the caller said no, stop or another value while it was pending
}

// Kept is a sentence that waits. A request in it is in State.Requests, unless it is for a lookup or about the task.
type Kept struct {
	Heard  Heard          `json:"heard"`
	At     int            `json:"at"`              // its number
	During string         `json:"during,omitzero"` // the flow that was active when it was said
	Given  map[string]int `json:"given,omitzero"`  // Task.Given when it was said, with the sentences that waited then
	Task   bool           `json:"task,omitzero"`   // its values are for the task, and not for a request that waits
	Over   []Over         `json:"over,omitzero"`   // flows that finished or failed since it was said
	Part   bool           `json:"part,omitzero"`   // only what we didn't understand of it. The rest was taken, and is in the reply
}

// Over is a flow that finished, or failed, with the values it had.
type Over struct {
	Flow   string `json:"flow"`
	Slots  Values `json:"slots,omitzero"`
	Failed bool   `json:"failed,omitzero"`
}

// Request is a flow that the caller asked for, until it starts. Then it is the Task.
type Request struct {
	Flow   string         `json:"flow"`
	Values []ValueReading `json:"values,omitzero"`
	At     int            `json:"at"`              // the number of the sentence that asked for it
	Given  map[string]int `json:"given,omitzero"`  // by entity: the number of the last sentence that gave it a value
	Own    int            `json:"own,omitzero"`    // how many of the values came with the sentence that asked for it
	Again  []int          `json:"again,omitzero"`  // the other sentences that asked for it
	Now    int            `json:"now,omitzero"`    // the number of the sentence that said not to wait for the task
	Behind *Waiting       `json:"behind,omitzero"` // the question that came back when it was asked for again
}

// LiveTurn is a sentence the live model has, until its LiveDone.
type LiveTurn struct {
	Rest   Kept    `json:"rest"`            // what else the sentence has, for when the model fails or hands it back
	Backup string  `json:"backup,omitzero"` // the line to say when the model fails
	Waited bool    `json:"waited,omitzero"` // the sentence was said during a call or another live turn
	Denied bool    `json:"denied,omitzero"` // the caller said no or stop in it, or no since
	More   bool    `json:"more,omitzero"`   // a question about what we just answered, whose line is what to say when the model fails
	Next   string  `json:"next,omitzero"`   // who has the word after it
	Asks   *Asking `json:"asks,omitzero"`   // the question that comes after it
	Task   bool    `json:"task,omitzero"`   // a task is over, which the end of the reply is about
}

// Asking is the question of a reply, with the values that the same reply offered. A yes that starts a flow takes them along.
type Asking struct {
	Asks  Asks   `json:"asks"`
	Offer Values `json:"offer,omitzero"`
}

// Question is a question of a reply that stays open until it has its answer.
type Question struct {
	Asks  Asks `json:"asks"`
	Asked bool `json:"asked,omitzero"`
	Back  bool `json:"back,omitzero"` // it came back once by itself, after a reply that leaves the word to the caller
	Room  bool `json:"room,omitzero"` // it wasn't the last thing we said, so a yes or a no isn't to it
}

// Clone copies everything that a step of the state machine changes in place.
func (s State) Clone() State {
	s.Task = s.Task.clone()
	if s.Aside != nil {
		aside := s.Aside.clone()
		s.Aside = &aside
	}
	if s.Pending != nil {
		pending := *s.Pending
		s.Pending = &pending
	}
	if s.Live != nil {
		live := *s.Live
		s.Live = &live
	}
	s.Known = maps.Clone(s.Known)
	s.Handled = maps.Clone(s.Handled)
	s.Unsure = slices.Clone(s.Unsure)
	s.Late = slices.Clone(s.Late)
	s.Kept = slices.Clone(s.Kept)
	s.Owned = maps.Clone(s.Owned)
	s.Requests = slices.Clone(s.Requests)
	for i := range s.Requests {
		s.Requests[i].Given = maps.Clone(s.Requests[i].Given)
	}
	s.Reply = slices.Clone(s.Reply)
	s.Answered = slices.Clone(s.Answered)
	s.Said = maps.Clone(s.Said)
	s.Past = maps.Clone(s.Past)
	s.Times = maps.Clone(s.Times)
	s.Fitting = maps.Clone(s.Fitting)
	s.About = maps.Clone(s.About)
	s.Cut = maps.Clone(s.Cut)
	s.Questions = slices.Clone(s.Questions)
	return s
}

func (t Task) clone() Task {
	t.Slots = maps.Clone(t.Slots)
	t.Own = maps.Clone(t.Own)
	t.Cleared = maps.Clone(t.Cleared)
	t.Done = maps.Clone(t.Done)
	t.Partial = maps.Clone(t.Partial)
	t.Rejected = maps.Clone(t.Rejected)
	t.Given = maps.Clone(t.Given)
	return t
}

// Turn is what a matcher may know about the call, and nothing else.
type Turn struct {
	Date     string   // the date of the call, from `start`
	Flow     string   // "" when no flow is active
	Waiting  string   // "", "slot", "confirm", "offer", "change", "question" or "completed"
	Slot     string   // the slot asked for, when Waiting is "slot"
	Slots    Values   // the active flow's values and `context`, not those of a flow set aside
	Known    Values   // the last value of each slot that is kept for the call, also when this flow has none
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
		Known:    maps.Clone(s.Known),
		Partial:  maps.Clone(s.Task.Partial),
		Asked:    s.Task.Asked != "",
		Rejected: maps.Clone(s.Task.Rejected),
		Answered: slices.Clone(s.Answered),
	}
}
