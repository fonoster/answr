package spec

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"slices"
)

// Graph is graph.json, the compiled state machine. See answr.md.
type Graph struct {
	Answr     string            `json:"answr"`
	Agent     GraphAgent        `json:"agent"`
	Entities  map[string]Entity `json:"entities"`
	Slots     map[string]Slot   `json:"slots"`
	Tools     map[string]Tool   `json:"tools"`
	Intents   map[string]Intent `json:"intents"`
	Flows     map[string]Flow   `json:"flows"`
	Handlers  Handlers          `json:"handlers"`
	Completed Completed         `json:"completed"`
	Lines     map[string]Line   `json:"lines"`
	Policy    Policy            `json:"policy"`

	// Recorded says if a text has a recording. It isn't part of the file: a host sets it for a voice that starts later without
	// one. nil makes all wordings alike.
	Recorded func(text string) bool `json:"-"`
}

// GraphAgent says whose graph it is.
type GraphAgent struct {
	Name     string `json:"name"`
	Language string `json:"language"`
	Timezone string `json:"timezone,omitzero"`
}

// Entity is a type of value and how to hear and say it.
type Entity struct {
	Type     string                 `json:"type"`
	Values   map[string]EntityValue `json:"values,omitzero"` // the closed set, nil for an open entity
	MinWords int                    `json:"minWords,omitzero"`
	Pattern  string                 `json:"pattern,omitzero"`
	Minimum  *float64               `json:"minimum,omitzero"`
	Maximum  *float64               `json:"maximum,omitzero"`
}

// EntityValue is one value of a closed entity.
type EntityValue struct {
	Say      string   `json:"say,omitzero"`
	Synonyms []string `json:"synonyms,omitzero"`
}

// Who fills a slot.
const (
	FilledByCaller  = "caller"
	FilledByTool    = "tool"
	FilledByContext = "context"
)

// How long the value of a slot is kept. Without one of these, an open entity is kept for the call and a closed one for the task.
const (
	KeepCall = "call"
	KeepTask = "task"
)

// Slot is a named place for a value.
type Slot struct {
	Entity      string   `json:"entity"`
	Description string   `json:"description,omitzero"`
	Cues        []string `json:"cues,omitzero"`
	FilledBy    string   `json:"filledBy"`
	Keep        string   `json:"keep,omitzero"`
	From        string   `json:"from,omitzero"` // the slot whose value it takes when nobody gave it one
	Sensitive   bool     `json:"sensitive"`
}

// What a tool does outside.
const (
	EffectRead  = "read"
	EffectWrite = "write"
)

// OutcomeError is the outcome every tool has, and none can declare. Handlers cover it.
const OutcomeError = "error"

// Tool is something outside, with a closed list of outcomes.
type Tool struct {
	Description string           `json:"description"`
	Effect      string           `json:"effect"`
	Parameters  Schema           `json:"parameters"`
	Outcomes    Ordered[Outcome] `json:"outcomes"`
	HTTP        *HTTP            `json:"http,omitzero"` // nil when the client runs the tool
}

// Outcome is one answer of a tool.
type Outcome struct {
	Description string           `json:"description,omitzero"`
	Fields      map[string]Field `json:"fields,omitzero"`
	When        *When            `json:"when,omitzero"`
}

// Field says where a field of an answer goes: into Slot, or for a list, Each field of an item into its slot.
type Field struct {
	Slot string
	Enum []any // the only values it can have, or nil for any
	Each map[string]Field
}

type fieldObject struct {
	Slot string           `json:"slot,omitzero"`
	Enum []any            `json:"enum,omitzero"`
	Each map[string]Field `json:"each,omitzero"`
}

// Allows says that a value of an answer is one of Enum. Without an Enum, any is.
func (f Field) Allows(value any) bool { return f.Enum == nil || slices.Contains(f.Enum, value) }

// When is how an HTTP answer becomes an outcome.
type When struct {
	Status []int          `json:"status,omitzero"`
	Match  map[string]any `json:"match,omitzero"` // JSON Pointer to the exact value
}

// HTTP is a request the engine makes to run a tool.
type HTTP struct {
	Method    string            `json:"method"`
	URL       string            `json:"url"`
	Headers   map[string]string `json:"headers,omitzero"`
	TimeoutMs int               `json:"timeoutMs"`
}

// What an intent is for.
const (
	KindFlow    = "flow"
	KindAnswer  = "answer"
	KindControl = "control"
)

// Intent is what a sentence is for.
type Intent struct {
	Kind        string   `json:"kind"`
	Description string   `json:"description"`
	Line        string   `json:"line,omitzero"`
	Replies     []Reply  `json:"replies,omitzero"` // in place of Line
	Clears      []string `json:"clears,omitzero"`
	Drops       *Drops   `json:"drops,omitzero"`
	Confidence  *float64 `json:"confidence,omitzero"`
}

// Who has the word after a reply.
const (
	NextAsk  = "ask"
	NextRoom = "room"
	NextHold = "hold"
	NextEnd  = "end"
)

// Moment is when something fits. The names are flows, other intents, `<tool>.<outcome>` and `slot:<name>`.
type Moment struct {
	At  []string `json:"at,omitzero"`  // one of them is so. nil is always
	Not []string `json:"not,omitzero"` // none of them is
}

// SlotKnown is what the name of a known slot starts with in a Moment.
const SlotKnown = "slot:"

// Reply is what to say to an intent at a moment.
type Reply struct {
	Moment `json:",inline"`
	Line   string         `json:"line"`
	Again  string         `json:"again,omitzero"` // from the second time on
	Live   bool           `json:"live,omitzero"`  // the live model decides, and Line is for when it fails
	Next   string         `json:"next,omitzero"`
	Offer  map[string]any `json:"offer,omitzero"` // slot to value
	Asks   *Asks          `json:"asks,omitzero"`
}

// Asks is a yes or no question. A yes and a no stand for an intent.
type Asks struct {
	Line  string `json:"line"`
	Again string `json:"again,omitzero"`
	Yes   string `json:"yes"`
	No    string `json:"no,omitzero"`
}

// Back is the offer to go on after a hold. A no stands for an intent, or for the reply that made it wait.
type Back struct {
	Line string `json:"line"`
	No   string `json:"no,omitzero"`
}

// Drops ends the open task, and lets none start until one of these intents is heard. nil is never.
type Drops struct {
	Until []string `json:"until,omitzero"`
}

// Flow is the ordered steps of a task.
type Flow struct {
	Steps []Step `json:"steps"`
	Back  *Back  `json:"back,omitzero"`
}

// Step is one of three things, by which of Collect, Confirm and Call is set.
type Step struct {
	ID string `json:"id"`

	Collect string `json:"collect,omitzero"` // the slot
	Ask     string `json:"ask,omitzero"`
	Invalid string `json:"invalid,omitzero"`
	Partial string `json:"partial,omitzero"`

	Confirm string `json:"confirm,omitzero"` // the line

	Again string `json:"again,omitzero"` // of a collect or a confirm

	Call string            `json:"call,omitzero"` // the tool
	With map[string]string `json:"with,omitzero"` // parameter to slot
	On   map[string]Branch `json:"on,omitzero"`   // by outcome

	Handlers Handlers `json:"handlers,omitzero"`
}

// What a branch does.
const (
	ThenNext    = "next"
	ThenFinish  = "finish"
	ThenAsk     = "ask"
	ThenOffer   = "offer"
	ThenChoose  = "choose"
	ThenStay    = "stay"
	ThenRetry   = "retry"
	ThenLive    = "live"
	ThenHandoff = "handoff"
	ThenEnd     = "end"
)

// Branch is what happens on an outcome, or when a handler runs.
type Branch struct {
	Then   string            `json:"then"`
	Say    string            `json:"say,omitzero"`
	Again  string            `json:"again,omitzero"`
	Clear  []string          `json:"clear,omitzero"`
	Set    map[string]string `json:"set,omitzero"`
	From   string            `json:"from,omitzero"`
	Option string            `json:"option,omitzero"`
	More   string            `json:"more,omitzero"`
	Max    int               `json:"max,omitzero"`  // only choose has a default
	Next   string            `json:"next,omitzero"` // of live. "" is ask
	Asks   *Asks             `json:"asks,omitzero"` // of finish
}

// Handlers are what to do when a turn leaves the plan. Each list is the first time, the second time, and so on.
type Handlers struct {
	ToolError []Branch `json:"tool_error,omitzero"`
	No        []Branch `json:"no,omitzero"`
	OffMap    []Branch `json:"off_map,omitzero"`
	Silence   []Branch `json:"silence,omitzero"`
}

// Completed is what happens when a task is over and nothing else is open.
type Completed struct {
	Say     string            `json:"say"`              // the offer of more help
	After   *After            `json:"after,omitzero"`   // nil makes the offer each time
	Times   int               `json:"times,omitzero"`   // the most offers in a call. 0 is any number
	On      map[string]Branch `json:"on"`               // by the control intent of the reply: deny, thanks and affirm
	Unasked map[string]Branch `json:"unasked,omitzero"` // the same, for a reply when no offer was made. nil is On
}

// After is how often the offer is made, in percent.
type After struct {
	Answer  int `json:"answer"` // after an answer or a lookup
	Task    int `json:"task"`   // after any other flow is over
	Silence int `json:"silence"`
}

// Line is something the agent says. {slot} inserts a value.
type Line struct {
	Text    string `json:"text"`
	Ways    []Way  `json:"ways,omitzero"`
	Closing []Way  `json:"closing,omitzero"`
	Cases   []Case `json:"cases,omitzero"`
}

// Case is another line that is said in place of one at a moment.
type Case struct {
	Moment `json:",inline"`
	Line   string `json:"line"`
}

// Way is another wording of a line and how usual it is.
type Way struct {
	Text   string `json:"text"`
	Weight int    `json:"weight"`
}

// Policy is how much the wording varies.
type Policy struct {
	Variety float64 `json:"variety"`
}

var defaultPolicy = Policy{Variety: 0.7}

// The methods below apply the defaults of the schema: set first, so a value in the document replaces them.

// UnmarshalJSONFrom applies the defaults of a slot.
func (s *Slot) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	type plain Slot
	*s = Slot{FilledBy: FilledByCaller}
	return json.UnmarshalDecode(dec, (*plain)(s))
}

// UnmarshalJSONFrom applies the default timeout.
func (h *HTTP) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	type plain HTTP
	*h = HTTP{TimeoutMs: 5000}
	return json.UnmarshalDecode(dec, (*plain)(h))
}

// UnmarshalJSONFrom applies the default variety.
func (p *Policy) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	type plain Policy
	*p = defaultPolicy
	return json.UnmarshalDecode(dec, (*plain)(p))
}

// UnmarshalJSONFrom applies the default number of options of a choose.
func (b *Branch) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	type plain Branch
	*b = Branch{}
	if err := json.UnmarshalDecode(dec, (*plain)(b)); err != nil {
		return err
	}
	if b.Then == ThenChoose && b.Max == 0 {
		b.Max = 3
	}
	return nil
}

// UnmarshalJSONFrom reads a slot id or an object with each.
func (f *Field) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	*f = Field{}
	if dec.PeekKind() == '"' {
		return json.UnmarshalDecode(dec, &f.Slot)
	}
	var o fieldObject
	err := json.UnmarshalDecode(dec, &o)
	*f = Field(o)
	return err
}

// MarshalJSONTo writes a slot id, or an object when there is more to say.
func (f Field) MarshalJSONTo(enc *jsontext.Encoder) error {
	if f.Each != nil || f.Enum != nil {
		return json.MarshalEncode(enc, fieldObject(f))
	}
	return json.MarshalEncode(enc, f.Slot)
}
