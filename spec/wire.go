package spec

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"reflect"
	"strings"
)

// Event is what goes into the state machine: Start, Heard, ToolResult, LiveDone, Interrupted or Silence.
// Marshaling one adds its "type". An optional string is a pointer, so an empty one is not an absent one.
// The exception is the Line of a Say, which can't be empty.
type Event interface{ event() }

// Effect is what comes out of the state machine: Say, Call, AskLive, Handoff or End. Marshaling one adds its "type".
type Effect interface{ effect() }

// Values are strings, numbers and booleans by slot, parameter or context name.
type Values map[string]any

// Start begins a session.
type Start struct {
	Context Values `json:"context,omitzero"`
	Date    string `json:"date"`
	Seed    int64  `json:"seed"`
}

// Heard is a sentence of the caller and how it was read.
type Heard struct {
	Text    string  `json:"text"`
	Unheard bool    `json:"unheard,omitzero"` // the last reply never reached the caller, so this can't answer it
	Reading Reading `json:"reading"`
}

// Reading is what a sentence means.
type Reading struct {
	Intents  []IntentReading `json:"intents"`
	Values   []ValueReading  `json:"values,omitzero"`
	Complete bool            `json:"complete"`
	Aside    bool            `json:"aside"`
	Left     string          `json:"left,omitzero"`   // the caller's words that the intents and values don't explain
	Remark   bool            `json:"remark,omitzero"` // nobody has to answer `left`: it surely asks, needs and limits nothing
}

// IntentReading is an intent and how sure the matcher is.
type IntentReading struct {
	ID         string  `json:"id"`
	Confidence float64 `json:"confidence"`
}

// What can be wrong with a value.
const (
	ProblemInvalid = "invalid"
	ProblemPartial = "partial"
)

// ValueReading is a value in a sentence, or why there is none. A partial one can have both.
type ValueReading struct {
	Entity  string  `json:"entity"`
	Slot    *string `json:"slot,omitzero"` // when a cue names one
	Value   any     `json:"value,omitzero"`
	Problem *string `json:"problem,omitzero"`
}

// ToolResult answers a Call.
type ToolResult struct {
	Call    string         `json:"call"`
	Outcome string         `json:"outcome"`
	Fields  map[string]any `json:"fields,omitzero"` // any JSON, since a choose reads lists
}

// LiveDone is the Text the live model answered, the Intent and Values it hands the turn back with, or both. Or it has only
// Failed when it couldn't answer. Failed is a pointer because only true is valid.
type LiveDone struct {
	Text   *string        `json:"text,omitzero"`
	Intent *string        `json:"intent,omitzero"`
	Values []ValueReading `json:"values,omitzero"`
	Failed *bool          `json:"failed,omitzero"`
	Asks   bool           `json:"asks,omitzero"` // with only a text: it asks something, so the live model hears the next sentence
}

// Interrupted says how much of the last reply was really played.
type Interrupted struct {
	Heard string `json:"heard"`
}

// Silence is the host's idle timer.
type Silence struct{}

// Say speaks a line. Text is final, with its values filled in. The words of the live model have no Line.
type Say struct {
	Line   string `json:"line,omitzero"`
	Values Values `json:"values,omitzero"`
	Text   string `json:"text"`
}

// Call asks the host to have a tool run. A retry has the same call id.
type Call struct {
	Call      string `json:"call"`
	Tool      string `json:"tool"`
	Arguments Values `json:"arguments"`
}

// AskLive gives a sentence to the live model. The host answers each one with one LiveDone, in order.
type AskLive struct {
	Text string   `json:"text"`
	Flow *string  `json:"flow,omitzero"` // the active one
	Said []string `json:"said,omitzero"` // what the agent already said in this turn
	Asks *string  `json:"asks,omitzero"` // what the program says right after the live model. Without it the caller speaks next
}

// Handoff passes the call to a person.
type Handoff struct{}

// End hangs up.
type End struct{}

func (Start) event()       {}
func (Heard) event()       {}
func (ToolResult) event()  {}
func (LiveDone) event()    {}
func (Interrupted) event() {}
func (Silence) event()     {}

func (Say) effect()     {}
func (Call) effect()    {}
func (AskLive) effect() {}
func (Handoff) effect() {}
func (End) effect()     {}

// UnmarshalEvent reads one event. An unknown type, an unknown key or a missing key fails.
func UnmarshalEvent(data []byte) (Event, error) {
	return unmarshalTyped(data, "event", map[string]func([]byte) (Event, error){
		"start":       decodeAs[Event, Start],
		"heard":       decodeAs[Event, Heard],
		"tool_result": decodeAs[Event, ToolResult],
		"live_done":   decodeAs[Event, LiveDone],
		"interrupted": decodeAs[Event, Interrupted],
		"silence":     decodeAs[Event, Silence],
	})
}

// UnmarshalEffect reads one effect. An unknown type, an unknown key or a missing key fails.
func UnmarshalEffect(data []byte) (Effect, error) {
	return unmarshalTyped(data, "effect", map[string]func([]byte) (Effect, error){
		"say":      decodeSay,
		"call":     decodeAs[Effect, Call],
		"ask_live": decodeAs[Effect, AskLive],
		"handoff":  decodeAs[Effect, Handoff],
		"end":      decodeAs[Effect, End],
	})
}

// decodeSay refuses an empty line, which isn't an absent one.
func decodeSay(data []byte) (Effect, error) {
	var keys struct {
		Line *string `json:"line"`
	}
	if err := json.Unmarshal(data, &keys); err != nil {
		return nil, err
	}
	if keys.Line != nil && *keys.Line == "" {
		return nil, errors.New(`"line" is empty`)
	}
	return decodeAs[Effect, Say](data)
}

func unmarshalTyped[I any](data []byte, what string, decoders map[string]func([]byte) (I, error)) (I, error) {
	var none I
	var keys map[string]jsontext.Value
	if err := json.Unmarshal(data, &keys); err != nil {
		return none, fmt.Errorf("decode %s: %w", what, err)
	}
	var name string
	if err := json.Unmarshal(keys["type"], &name); err != nil {
		return none, fmt.Errorf("%s has no type", what)
	}
	decode, ok := decoders[name]
	if !ok {
		return none, fmt.Errorf("unknown %s type %q", what, name)
	}
	delete(keys, "type")
	rest, err := json.Marshal(keys)
	if err != nil {
		return none, fmt.Errorf("decode %s: %w", name, err)
	}
	v, err := decode(rest)
	if err != nil {
		return none, fmt.Errorf("decode %s: %w", name, err)
	}
	return v, nil
}

func decodeAs[I, T any](data []byte) (I, error) {
	var v T
	if err := strict(data, &v); err != nil {
		var none I
		return none, err
	}
	if v, ok := any(v).(interface{ valid() error }); ok {
		if err := v.valid(); err != nil {
			var none I
			return none, err
		}
	}
	return any(v).(I), nil
}

// strict decodes an object into the struct v points to. A key without omitzero must be there, and none can be null.
func strict(data []byte, v any) error {
	var keys map[string]jsontext.Value
	if err := json.Unmarshal(data, &keys); err != nil {
		return err
	}
	for _, key := range sortedKeys(keys) {
		if keys[key].Kind() == 'n' {
			return fmt.Errorf("%q is null", key)
		}
	}
	for _, field := range reflect.VisibleFields(reflect.TypeOf(v).Elem()) {
		key, options, _ := strings.Cut(field.Tag.Get("json"), ",")
		if _, ok := keys[key]; !ok && options != "omitzero" {
			return fmt.Errorf("%q is missing", key)
		}
	}
	return json.Unmarshal(data, v, json.RejectUnknownMembers(true))
}

func strictFrom(dec *jsontext.Decoder, v any) error {
	data, err := dec.ReadValue()
	if err != nil {
		return err
	}
	return strict(data, v)
}

// UnmarshalJSONFrom is strict, as in UnmarshalEvent.
func (r *Reading) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	type plain Reading
	return strictFrom(dec, (*plain)(r))
}

// UnmarshalJSONFrom is strict, as in UnmarshalEvent.
func (i *IntentReading) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	type plain IntentReading
	return strictFrom(dec, (*plain)(i))
}

// UnmarshalJSONFrom is strict, as in UnmarshalEvent.
func (v *ValueReading) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	type plain ValueReading
	if err := strictFrom(dec, (*plain)(v)); err != nil {
		return err
	}
	if v.Value != nil && !isValue(v.Value) {
		return fmt.Errorf("the value of %q is not a string, number or boolean", v.Entity)
	}
	switch {
	case v.Problem == nil && v.Value != nil:
		return nil
	case v.Problem != nil && (*v.Problem == ProblemPartial || *v.Problem == ProblemInvalid && v.Value == nil):
		return nil
	}
	return fmt.Errorf("%q needs a value, or the problem invalid or partial, and only partial can have both", v.Entity)
}

// UnmarshalJSONFrom takes only strings, numbers and booleans.
func (v *Values) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	type plain Values
	if err := json.UnmarshalDecode(dec, (*plain)(v)); err != nil {
		return err
	}
	for _, name := range sortedKeys(*v) {
		if !isValue((*v)[name]) {
			return fmt.Errorf("%q is not a string, number or boolean", name)
		}
	}
	return nil
}

func isValue(v any) bool {
	switch v.(type) {
	case string, float64, bool:
		return true
	}
	return false
}

func (l LiveDone) valid() error {
	handsBack := l.Intent != nil || l.Values != nil
	switch {
	case l.Failed != nil && (!*l.Failed || l.Text != nil || handsBack || l.Asks), l.Failed == nil && l.Text == nil && !handsBack:
		return errors.New("live_done has a text, or an intent and values, or both, or only failed")
	case l.Asks && (l.Text == nil || handsBack):
		return errors.New("live_done has asks only next to a text alone")
	}
	return nil
}

func marshalTyped[T any](enc *jsontext.Encoder, name string, body T) error {
	// The first encoding/json writes a nil map or slice as null, which doesn't decode here.
	return json.MarshalEncode(enc, struct {
		Type string `json:"type"`
		Body T      `json:",embed"`
	}{name, body}, json.FormatNilMapAsNull(false), json.FormatNilSliceAsNull(false))
}

// MarshalJSONTo adds the type.
func (e Start) MarshalJSONTo(enc *jsontext.Encoder) error {
	type plain Start
	return marshalTyped(enc, "start", plain(e))
}

// MarshalJSONTo adds the type.
func (e Heard) MarshalJSONTo(enc *jsontext.Encoder) error {
	type plain Heard
	return marshalTyped(enc, "heard", plain(e))
}

// MarshalJSONTo adds the type.
func (e ToolResult) MarshalJSONTo(enc *jsontext.Encoder) error {
	type plain ToolResult
	return marshalTyped(enc, "tool_result", plain(e))
}

// MarshalJSONTo adds the type.
func (e LiveDone) MarshalJSONTo(enc *jsontext.Encoder) error {
	type plain LiveDone
	if err := e.valid(); err != nil {
		return err
	}
	return marshalTyped(enc, "live_done", plain(e))
}

// MarshalJSONTo adds the type.
func (e Interrupted) MarshalJSONTo(enc *jsontext.Encoder) error {
	type plain Interrupted
	return marshalTyped(enc, "interrupted", plain(e))
}

// MarshalJSONTo adds the type.
func (e Silence) MarshalJSONTo(enc *jsontext.Encoder) error {
	type plain Silence
	return marshalTyped(enc, "silence", plain(e))
}

// MarshalJSONTo adds the type.
func (e Say) MarshalJSONTo(enc *jsontext.Encoder) error {
	type plain Say
	return marshalTyped(enc, "say", plain(e))
}

// MarshalJSONTo adds the type.
func (e Call) MarshalJSONTo(enc *jsontext.Encoder) error {
	type plain Call
	return marshalTyped(enc, "call", plain(e))
}

// MarshalJSONTo adds the type.
func (e AskLive) MarshalJSONTo(enc *jsontext.Encoder) error {
	type plain AskLive
	return marshalTyped(enc, "ask_live", plain(e))
}

// MarshalJSONTo adds the type.
func (e Handoff) MarshalJSONTo(enc *jsontext.Encoder) error {
	type plain Handoff
	return marshalTyped(enc, "handoff", plain(e))
}

// MarshalJSONTo adds the type.
func (e End) MarshalJSONTo(enc *jsontext.Encoder) error {
	type plain End
	return marshalTyped(enc, "end", plain(e))
}
