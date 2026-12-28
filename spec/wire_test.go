package spec

import (
	jsonv1 "encoding/json"
	"encoding/json/v2"
	"reflect"
	"testing"
)

func TestWire(t *testing.T) {
	event := func(data []byte) (any, error) { return UnmarshalEvent(data) }
	effect := func(data []byte) (any, error) { return UnmarshalEffect(data) }

	for _, c := range []struct {
		name   string
		decode func([]byte) (any, error)
		json   string
	}{
		{"start", event, `{ "type": "start", "context": { "caller_phone": "+15551234567" }, "date": "2026-12-21", "seed": 1 }`},
		{"start without context, seed 0", event, `{ "type": "start", "date": "2026-12-21", "seed": 0 }`},
		{"heard", event, `{ "type": "heard", "text": "Friday at nine", "reading": {
			"intents": [{ "id": "book_visit", "confidence": 0.93 }],
			"values":  [{ "entity": "weekday", "value": "friday" },
			            { "entity": "time", "problem": "invalid" }],
			"complete": true, "aside": false } }`},
		{"heard with a slot, a partial value, a number and a false", event, `{ "type": "heard", "text": "x", "reading": {
			"intents": [],
			"values":  [{ "entity": "city", "slot": "from", "value": "Boston" },
			            { "entity": "person_name", "problem": "partial", "value": "Ana" },
			            { "entity": "guests", "value": 2 },
			            { "entity": "insured", "value": false }],
			"complete": false, "aside": true } }`},
		{"heard without values", event, `{ "type": "heard", "text": "yes", "reading": {
			"intents": [{ "id": "affirm", "confidence": 0.99 }], "complete": true, "aside": false } }`},
		{"tool_result", event, `{ "type": "tool_result", "call": "c1", "outcome": "taken", "fields": { "offer_day": "friday", "offer_time": "10:30" } }`},
		{"tool_result with a list", event, `{ "type": "tool_result", "call": "c1", "outcome": "full", "fields": { "openings": [{ "day": "friday", "seats": 2, "note": null }] } }`},
		{"tool_result error", event, `{ "type": "tool_result", "call": "c1", "outcome": "error" }`},
		{"live_done answered", event, `{ "type": "live_done", "text": "We don't allow pets." }`},
		{"live_done hands back", event, `{ "type": "live_done", "intent": "book_visit", "values": [] }`},
		{"live_done with an empty intent", event, `{ "type": "live_done", "intent": "" }`},
		{"live_done with empty text", event, `{ "type": "live_done", "text": "" }`},
		{"live_done failed", event, `{ "type": "live_done", "failed": true }`},
		{"live_done with both", event, `{ "type": "live_done", "text": "x", "intent": "book_visit" }`},
		{"live_done with text and an empty intent", event, `{ "type": "live_done", "text": "x", "intent": "" }`},
		{"live_done with text and no values", event, `{ "type": "live_done", "text": "x", "values": [] }`},
		{"live_done asks", event, `{ "type": "live_done", "text": "How big is it?", "asks": true }`},
		{"heard with an empty slot", event, `{ "type": "live_done", "values": [{ "entity": "time", "slot": "", "value": "" }] }`},
		{"interrupted", event, `{ "type": "interrupted", "heard": "Good news, nine is" }`},
		{"interrupted before anything played", event, `{ "type": "interrupted", "heard": "" }`},
		{"silence", event, `{ "type": "silence" }`},
		{"say", effect, `{ "type": "say", "line": "book_visit.day", "values": { "day": "friday" }, "text": "What day works for you?" }`},
		{"say of the live model", effect, `{ "type": "say", "text": "Parrots can wait outside." }`},
		{"say without values", effect, `{ "type": "say", "line": "greeting", "text": "Hi" }`},
		{"call", effect, `{ "type": "call", "call": "c1", "tool": "check_availability", "arguments": { "day": "friday", "time": "09:00" } }`},
		{"ask_live", effect, `{ "type": "ask_live", "text": "can I bring my parrot?", "flow": "book_visit", "said": ["We open at nine."], "asks": "So, what day?" }`},
		{"ask_live outside a flow", effect, `{ "type": "ask_live", "text": "can I bring my parrot?" }`},
		{"ask_live with an empty flow and texts", effect, `{ "type": "ask_live", "text": "x", "flow": "", "asks": "" }`},
		{"handoff", effect, `{ "type": "handoff" }`},
		{"end", effect, `{ "type": "end" }`},
	} {
		t.Run(c.name, func(t *testing.T) {
			v, err := c.decode([]byte(c.json))
			if err != nil {
				t.Fatal(err)
			}
			out, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			var got, want any
			if err := json.Unmarshal(out, &got); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(c.json), &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got %s", out)
			}
		})
	}

	for _, c := range []struct {
		name   string
		decode func([]byte) (any, error)
		json   string
	}{
		{"unknown event type", event, `{ "type": "hello" }`},
		{"unknown effect type", effect, `{ "type": "silence" }`},
		{"no type", event, `{ "text": "x" }`},
		{"unknown key", event, `{ "type": "silence", "after": 3 }`},
		{"key of another type", event, `{ "type": "silence", "text": "x" }`},
		{"key in another case", event, `{ "type": "interrupted", "Heard": "x" }`},
		{"missing key", event, `{ "type": "start", "date": "2026-12-21" }`},
		{"null for a key", event, `{ "type": "interrupted", "heard": null }`},
		{"missing key in the reading", event, `{ "type": "heard", "text": "x", "reading": { "intents": [], "values": [], "complete": true } }`},
		{"unknown key in an intent", event, `{ "type": "heard", "text": "x", "reading": { "intents": [{ "id": "a", "confidence": 1, "why": "" }], "values": [], "complete": true, "aside": false } }`},
		{"value with neither value nor problem", event, `{ "type": "live_done", "values": [{ "entity": "time" }] }`},
		{"invalid with a value", event, `{ "type": "live_done", "values": [{ "entity": "time", "problem": "invalid", "value": "25:00" }] }`},
		{"unknown problem", event, `{ "type": "live_done", "values": [{ "entity": "time", "problem": "odd" }] }`},
		{"value that is a list", event, `{ "type": "live_done", "values": [{ "entity": "time", "value": ["09:00"] }] }`},
		{"argument that is an object", effect, `{ "type": "call", "call": "c1", "tool": "t", "arguments": { "day": {} } }`},
		{"value with an empty problem", event, `{ "type": "live_done", "values": [{ "entity": "time", "value": "09:00", "problem": "" }] }`},
		{"live_done failed with text", event, `{ "type": "live_done", "failed": true, "text": "" }`},
		{"live_done failed with an intent", event, `{ "type": "live_done", "failed": true, "intent": "" }`},
		{"live_done failed with values", event, `{ "type": "live_done", "failed": true, "values": [] }`},
		{"live_done with failed false", event, `{ "type": "live_done", "failed": false }`},
		{"live_done with text and failed false", event, `{ "type": "live_done", "text": "x", "failed": false }`},
		{"live_done with neither", event, `{ "type": "live_done" }`},
		{"live_done that asks and hands back", event, `{ "type": "live_done", "text": "x", "intent": "book_visit", "asks": true }`},
		{"live_done that asks nothing", event, `{ "type": "live_done", "asks": true }`},
	} {
		t.Run(c.name, func(t *testing.T) {
			if v, err := c.decode([]byte(c.json)); err == nil {
				t.Errorf("decoded as %#v", v)
			}
		})
	}
}

// Callers may still use the first encoding/json, which writes nil maps as null.
func TestWireWithEncodingJSON(t *testing.T) {
	got, err := jsonv1.Marshal([]Effect{Call{Call: "c1", Tool: "list_doctors"}, End{}})
	if err != nil {
		t.Fatal(err)
	}
	if want := `[{"type":"call","call":"c1","tool":"list_doctors","arguments":{}},{"type":"end"}]`; string(got) != want {
		t.Errorf("got %s", got)
	}
}

func TestSayWithAnEmptyLine(t *testing.T) {
	if _, err := UnmarshalEffect([]byte(`{ "type": "say", "line": "", "text": "Hi" }`)); err == nil {
		t.Error("an empty line isn't an absent one, but it decodes")
	}
}
