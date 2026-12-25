package core

import (
	"encoding/json/jsontext"
	"slices"
	"testing"

	"github.com/fonoster/answr/internal/jsonpatch"
	"github.com/fonoster/answr/spec"
)

// TestTurns has turns the numbered cases don't show. Each one wants the lines and tools of its last event.
func TestTurns(t *testing.T) {
	day := func(v string) spec.ValueReading { return spec.ValueReading{Entity: "weekday", Value: v} }
	at := func(v string) spec.ValueReading { return spec.ValueReading{Entity: "time", Value: v} }
	result := func(call, outcome string, fields map[string]any) spec.ToolResult {
		return spec.ToolResult{Call: call, Outcome: outcome, Fields: fields}
	}
	start := spec.Start{Date: "2026-12-21"}
	bookFriday := sentence([]string{"book"}, day("friday"), at("09:00"))
	offerMonday := result("c1", "taken", map[string]any{"day": "monday", "time": "10:30"})

	// The write of book can be refused, and nothing confirms it.
	refusable := []jsonpatch.Patch{
		{Op: "remove", Path: "/flows/book/steps/4"},
		{Op: "add", Path: "/tools/book/outcomes/taken", Value: map[string]any{"fields": map[string]any{"time": "offer_time", "day": "offer_day"}}},
		{Op: "add", Path: "/flows/book/steps/4/on/taken", Value: map[string]any{"then": "offer", "say": "book.taken", "set": map[string]any{"time": "offer_time"}}},
	}
	invalid := spec.ProblemInvalid
	noDay := spec.ValueReading{Entity: "weekday", Problem: &invalid}
	name := sentence([]string{"inform"}, spec.ValueReading{Entity: "person_name", Value: "Ana Diaz"})
	leo := sentence([]string{"inform"}, spec.ValueReading{Entity: "person_name", Value: "Leo Marsh"})
	refused := []spec.Event{start, bookFriday, result("c1", "open", nil), name,
		result("c2", "taken", map[string]any{"day": "friday", "time": "10:30"}), sentence([]string{"deny"})}
	confirmed := []spec.Event{start, bookFriday, result("c1", "open", nil), name, sentence([]string{"affirm"})}
	// Nobody asks for a name, so only the caller's own words can give one.
	confirmAfterCheck := []jsonpatch.Patch{
		{Op: "remove", Path: "/flows/book/steps/3"},
		{Op: "remove", Path: "/flows/book/steps/4/with/name"},
		{Op: "remove", Path: "/tools/book/parameters/properties/name"},
		{Op: "replace", Path: "/tools/book/parameters/required", Value: []any{"day", "time"}},
		{Op: "replace", Path: "/lines/book.confirm/text", Value: "Shall I book it?"},
	}
	waited := []spec.Event{start, sentence([]string{"book"}, day("friday"), at("09:00"), name.Reading.Values[0]),
		sentence([]string{"cancel"}), result("c1", "open", nil)}

	set := func(path string, list ...any) jsonpatch.Patch {
		return jsonpatch.Patch{Op: "replace", Path: jsontext.Pointer(path), Value: list}
	}
	retry := set("/handlers/tool_error", map[string]any{"then": "retry", "say": "common.still_there"}, map[string]any{"then": "finish", "say": "common.tool_error"})
	twoNos := set("/handlers/no", map[string]any{"then": "ask", "say": "common.what_change"}, map[string]any{"then": "ask", "say": "common.still_there"})
	onlyRetry := set("/handlers/tool_error", map[string]any{"then": "retry"})
	failed, wrong := liveFailed(), func(call string) spec.ToolResult { return spec.ToolResult{Call: call, Outcome: "error"} }
	answered := func() spec.LiveDone { text := "Parrots can wait outside."; return spec.LiveDone{Text: &text} }()
	handBack := func(intent string, values ...spec.ValueReading) spec.LiveDone {
		if intent == "" {
			return spec.LiveDone{Values: values}
		}
		return spec.LiveDone{Intent: &intent, Values: values}
	}
	unconfirmed := []jsonpatch.Patch{{Op: "remove", Path: "/flows/book/steps/4"}, {Op: "remove", Path: "/flows/cancel/steps/1"}}
	parrot := sentence([]string{"off_map"})
	// Without a confirm, everything is known during the check, so the write comes right after it.
	checking := []spec.Event{start, sentence([]string{"book"}, day("friday"), at("09:00"), name.Reading.Values[0])}
	then := func(before []spec.Event, more ...spec.Event) []spec.Event { return slices.Concat(before, more) }
	asking := then(checking, parrot, result("c1", "open", nil))

	for _, c := range []struct {
		title  string
		change []jsonpatch.Patch
		events []spec.Event
		want   []string
	}{
		{"naming what was offered accepts the whole offer", nil,
			[]spec.Event{start, bookFriday, offerMonday, sentence([]string{"inform"}, at("10:30"))},
			[]string{"book.name"}},
		{"a yes with the refused time isn't a yes", nil,
			[]spec.Event{start, bookFriday, offerMonday, sentence([]string{"affirm"}, at("09:00"))},
			[]string{"book.taken.again"}},
		{"the time we already had answers an offer that would replace it",
			[]jsonpatch.Patch{{Op: "add", Path: "/flows/opening/steps/0", Value: map[string]any{"id": "time", "collect": "time", "ask": "book.time", "invalid": "book.time.invalid"}}},
			[]spec.Event{start, sentence([]string{"opening"}, day("friday"), at("11:00")),
				result("c1", "last_one", map[string]any{"time": "09:00"}), sentence([]string{"inform"}, at("11:00"))},
			[]string{"common.anything_else"}},
		{"after a lookup, a question of a branch comes back in its own words", nil,
			[]spec.Event{start, bookFriday, result("c1", "full", nil), sentence([]string{"opening"}),
				sentence([]string{"book"})},
			[]string{"book.full"}},
		{"after a lookup, an open offer is asked again without a new call", nil,
			[]spec.Event{start, bookFriday, offerMonday, sentence([]string{"opening"}, day("tuesday")),
				result("c2", "found", map[string]any{"time": "09:00"})},
			[]string{"opening.found", "book.taken.again"}},
		{"a lookup asked for while stopping a task doesn't come back to it", nil,
			[]spec.Event{start, bookFriday, sentence([]string{"stop_task", "opening"}, day("friday")),
				result("c2", "found", map[string]any{"time": "09:00"})},
			[]string{"opening.found", "common.anything_else"}},
		{"a repeat with nothing to repeat asks the open question",
			[]jsonpatch.Patch{{Op: "remove", Path: "/completed/on/affirm/say"}},
			[]spec.Event{start, sentence([]string{"hours"}), sentence([]string{"affirm"}), sentence([]string{"repeat"})},
			[]string{"common.anything_else"}},
		{"a yes after refusing a write, without a confirm to ask again, asks the open question", refusable,
			append(refused, sentence([]string{"affirm"})), []string{"common.what_change"}},
		{"and so does a lookup that changed nothing", refusable,
			append(refused, sentence([]string{"opening"}, day("friday")), result("c3", "found", map[string]any{"time": "09:00"})),
			[]string{"opening.found", "common.what_change"}},
		{"after refusing a write, another time sends it", refusable,
			append(refused, sentence([]string{"inform"}, at("11:00")), result("c3", "open", nil)), []string{"book"}},
		{"a time said during a write doesn't accept the offer of that time", refusable,
			append(refused[:len(refused)-2:len(refused)-2], sentence([]string{"inform"}, at("10:30")), refused[len(refused)-2]),
			[]string{"book.taken", "check"}},
		{"a stop during a write that is refused drops the task", refusable,
			append(refused[:len(refused)-2:len(refused)-2], sentence([]string{"stop_task"}), refused[len(refused)-2]),
			[]string{"book.taken", "common.stopped", "common.anything_else"}},
		{"a stop during a write that goes on sends no other call",
			append(refusable, jsonpatch.Patch{Op: "add", Path: "/flows/book/steps/-", Value: map[string]any{"id": "more", "call": "cancel", "with": map[string]any{"name": "name"}, "on": map[string]any{"canceled": map[string]any{"then": "finish"}}}},
				jsonpatch.Patch{Op: "replace", Path: "/flows/book/steps/4/on/booked/then", Value: "next"}),
			append(refused[:len(refused)-2:len(refused)-2], sentence([]string{"stop_task"}), result("c2", "booked", nil)),
			[]string{"book.booked", "common.stopped", "common.anything_else"}},
		{"another request with a stop during a write starts after its result", nil,
			append(confirmed, sentence([]string{"stop_task", "cancel"}), result("c2", "booked", nil)),
			[]string{"book.booked", "common.anything_else", "cancel.confirm"}},
		{"a question next to a repeated request is still answered", nil,
			append(confirmed, sentence([]string{"book", "hours"}, day("friday")), result("c2", "booked", nil)),
			[]string{"book.booked", "common.anything_else", "answer.hours", "common.anything_else"}},
		{"a yes with another time and another request takes the time first", nil,
			append(confirmed[:len(confirmed)-1:len(confirmed)-1], sentence([]string{"affirm", "cancel"}, at("11:00"))),
			[]string{"check"}},
		{"a yes with a lookup of another day sends no write, and the confirm comes back", nil,
			append(confirmed[:len(confirmed)-1:len(confirmed)-1], sentence([]string{"affirm", "opening"}, day("monday")), result("c2", "found", map[string]any{"time": "09:00"})),
			[]string{"opening.found", "book.confirm.again"}},
		{"a yes with a request for another name asks the confirm again", nil,
			append(confirmed[:len(confirmed)-1:len(confirmed)-1], sentence([]string{"affirm", "cancel"}, spec.ValueReading{Entity: "person_name", Value: "Leo Marsh"})),
			[]string{"book.confirm.again"}},
		{"a refused write offered again after an invalid day needs a new confirm",
			[]jsonpatch.Patch{refusable[1], {Op: "add", Path: "/flows/book/steps/5/on/taken", Value: refusable[2].Value}},
			append(confirmed, refused[len(refused)-2], sentence([]string{"inform"}, noDay), sentence([]string{"inform"}, day("friday"))),
			[]string{"book.confirm"}},
		{"after a refused write, going back to its values needs a new confirm",
			[]jsonpatch.Patch{refusable[1], {Op: "add", Path: "/flows/book/steps/5/on/taken", Value: refusable[2].Value}},
			append(confirmed, refused[len(refused)-2], sentence([]string{"inform"}, at("11:00")), result("c3", "full", nil),
				sentence([]string{"inform"}, day("friday"), at("09:00")), result("c4", "open", nil)),
			[]string{"book.confirm"}},
		{"so does a write that asks for a value and gets the same one",
			[]jsonpatch.Patch{{Op: "add", Path: "/tools/book/outcomes/full", Value: map[string]any{}},
				{Op: "add", Path: "/flows/book/steps/5/on/full", Value: map[string]any{"then": "ask", "say": "book.full", "clear": []any{"day"}}}},
			append(confirmed, result("c2", "full", nil), sentence([]string{"inform"}, day("friday"))),
			[]string{"book.confirm"}},
		{"another value for a slot a refused write doesn't take leaves its offer open",
			append(refusable[:2:2],
				jsonpatch.Patch{Op: "replace", Path: "/tools/book/parameters/required", Value: []any{"time", "name"}},
				jsonpatch.Patch{Op: "remove", Path: "/flows/book/steps/4/with/day"},
				jsonpatch.Patch{Op: "add", Path: "/flows/book/steps/4/on/taken", Value: map[string]any{"then": "offer", "say": "book.taken", "set": map[string]any{"day": "offer_day", "time": "offer_time"}}}),
			append(refused[:len(refused)-1:len(refused)-1], sentence([]string{"inform"}, day("monday"))),
			[]string{"book.taken"}},
		{"a correction during a call reaches the write after it, past a confirm that doesn't read the value out",
			[]jsonpatch.Patch{{Op: "replace", Path: "/lines/book.confirm/text", Value: "Shall I book it?"}},
			append(confirmed[:len(confirmed)-1:len(confirmed)-1], sentence([]string{"affirm"}, at("11:00")),
				sentence([]string{"deny", "hours"}, day("monday")), result("c2", "open", nil)),
			[]string{"answer.hours", "check"}},
		{"a request that waited runs when the flow is stopped", nil,
			append(waited[:len(waited):len(waited)], sentence([]string{"stop_task"})),
			[]string{"common.stopped", "common.anything_else", "cancel.confirm"}},
		{"a request that waited runs after the flow that took over", nil,
			append(waited[:len(waited):len(waited)], sentence([]string{"opening"}, day("friday")), result("c2", "found", map[string]any{"time": "09:00"}),
				sentence([]string{"stop_task"})),
			[]string{"common.stopped", "common.anything_else", "cancel.confirm"}},
		{"values that a waiting request doesn't collect are for the booking", nil,
			append(waited[:len(waited)-1:len(waited)-1], sentence([]string{"inform"}, day("monday"), name.Reading.Values[0]), result("c1", "open", nil)),
			[]string{"book.confirm", "check"}},
		{"a request made in a lookup that interrupted a booking waits for the booking", nil,
			[]spec.Event{start, sentence([]string{"book"}, day("friday"), name.Reading.Values[0]), sentence([]string{"opening"}, day("monday")),
				sentence([]string{"cancel"}), result("c1", "last_one", map[string]any{"time": "10:30"})},
			[]string{"opening.last_one"}},
		{"a request for the booking that a lookup interrupted doesn't wait", nil,
			[]spec.Event{start, sentence([]string{"book"}, day("friday"), name.Reading.Values[0]), sentence([]string{"opening"}, day("monday")),
				sentence([]string{"book"}, at("11:00")), result("c1", "last_one", map[string]any{"time": "10:30"})},
			[]string{"opening.last_one", "check"}},
		{"a request that waited and is made again runs once", nil,
			append(waited[:len(waited):len(waited)], sentence([]string{"cancel"})),
			[]string{"cancel.confirm"}},
		{"a request made again keeps the name it was given while it waited", nil,
			[]spec.Event{start, bookFriday, sentence([]string{"cancel"}, name.Reading.Values[0]), result("c1", "open", nil), sentence([]string{"cancel"})},
			[]string{"cancel.confirm"}},
		{"a yes with a request made again keeps the name it was given while it waited", confirmAfterCheck,
			[]spec.Event{start, bookFriday, sentence([]string{"cancel"}, name.Reading.Values[0]), result("c1", "open", nil),
				sentence([]string{"affirm", "cancel"}), result("c2", "booked", nil)},
			[]string{"book.booked", "common.anything_else", "cancel.confirm"}},
		{"a no with another request goes before the write", refusable[:1],
			append(waited[:len(waited)-2:len(waited)-2], sentence([]string{"deny", "cancel"}), result("c1", "open", nil)),
			[]string{"cancel.confirm"}},
		{"a repeat during a call is followed by the write", refusable[:1],
			append(refused[:2:2], name, sentence([]string{"repeat"}), result("c1", "open", nil)),
			[]string{"book.name", "book"}},
		{"a write that fails after a no isn't retried", []jsonpatch.Patch{retry},
			then(confirmed, sentence([]string{"deny"}), wrong("c2")), []string{"common.tool_error", "common.anything_else"}},
		{"nor after a stop", []jsonpatch.Patch{retry},
			then(confirmed, sentence([]string{"stop_task"}), wrong("c2")), []string{"common.tool_error", "common.anything_else"}},
		{"nor after an invalid day", []jsonpatch.Patch{retry},
			then(confirmed, sentence([]string{"inform"}, noDay), wrong("c2")), []string{"common.tool_error", "common.anything_else", "ask_live"}},
		{"a write that fails after a question is retried", []jsonpatch.Patch{retry},
			then(confirmed, sentence([]string{"hours"}), wrong("c2")), []string{"common.still_there", "book"}},
		{"and after the same day", []jsonpatch.Patch{retry},
			then(confirmed, sentence([]string{"inform"}, day("friday")), wrong("c2")), []string{"common.still_there", "book"}},
		{"and after a request with a name of its own", []jsonpatch.Patch{retry},
			then(confirmed, sentence([]string{"cancel"}, spec.ValueReading{Entity: "person_name", Value: "Leo Marsh"}), wrong("c2")),
			[]string{"common.still_there", "book"}},
		{"a list with only a retry sends a call again", []jsonpatch.Patch{onlyRetry},
			then(confirmed, wrong("c2")), []string{"book"}},
		{"and then finishes", []jsonpatch.Patch{onlyRetry},
			then(confirmed, wrong("c2"), wrong("c2")), []string{"common.anything_else"}},
		{"a stay with no line finishes a flow that failed", []jsonpatch.Patch{set("/handlers/tool_error", map[string]any{"then": "stay"})},
			then(confirmed, wrong("c2")), []string{"common.anything_else"}},
		{"without a confirm, a request that waits is dropped when the booking fails", unconfirmed,
			then(checking, sentence([]string{"cancel"}), result("c1", "open", nil), wrong("c2")), []string{"common.tool_error", "common.anything_else"}},
		{"and after a stop", unconfirmed,
			[]spec.Event{start, bookFriday, name, sentence([]string{"cancel"}), result("c1", "full", nil), sentence([]string{"stop_task"})},
			[]string{"common.stopped", "common.anything_else"}},
		{"and after a stop with another question", unconfirmed,
			[]spec.Event{start, bookFriday, name, sentence([]string{"cancel"}), result("c1", "full", nil), sentence([]string{"stop_task", "opening"}, day("friday")),
				result("c2", "found", map[string]any{"time": "09:00"})},
			[]string{"opening.found", "common.anything_else"}},
		{"and after a no", unconfirmed,
			then(checking, sentence([]string{"cancel"}), sentence([]string{"deny"}), result("c1", "open", nil), sentence([]string{"book"}), result("c2", "booked", nil)),
			[]string{"book.booked", "common.anything_else"}},
		{"and after a no handed back", unconfirmed,
			then(checking, sentence([]string{"cancel"}), parrot, result("c1", "open", nil), handBack("deny"), sentence([]string{"book"}), result("c2", "booked", nil)),
			[]string{"book.booked", "common.anything_else"}},
		{"also when the live model has the sentence that asks for it", unconfirmed,
			[]spec.Event{start, sentence([]string{"cancel", "off_map"}, name.Reading.Values[0]), sentence([]string{"deny"}), failed},
			[]string{"common.not_understood", "common.how_help"}},
		{"a request after the no still runs", unconfirmed,
			then(checking, sentence([]string{"deny"}), sentence([]string{"cancel"}), result("c1", "open", nil), sentence([]string{"book"}), result("c2", "booked", nil)),
			[]string{"book.booked", "common.anything_else", "cancel"}},
		{"\"book, cancel, Monday\" is about the cancellation, also when another flow is active by then", nil,
			append(refused[:2:2], sentence([]string{"book", "cancel"}, day("monday")), result("c1", "full", nil), sentence([]string{"opening"})),
			[]string{"opening.day"}},
		{"with a confirm, it still runs when the booking fails", nil,
			then(confirmed, sentence([]string{"cancel"}), wrong("c2")), []string{"common.tool_error", "common.anything_else", "cancel.confirm"}},
		{"a no during a live turn stops the write", refusable[:1],
			then(asking, sentence([]string{"deny"}), answered), []string{"words", "common.what_change"}},
		{"a no handed back stops the write", refusable[:1],
			then(asking, handBack("deny")), []string{"common.what_change"}},
		{"a no in the sentence off the map stops the write", refusable[:1],
			then(checking, sentence([]string{"deny", "off_map"}), result("c1", "open", nil), answered), []string{"words", "common.what_change"}},
		{"also when the live model fails", refusable[:1],
			then(checking, sentence([]string{"deny", "off_map"}), result("c1", "open", nil), failed), []string{"common.not_understood", "common.what_change"}},
		{"a no next to a lookup stops the write after it", refusable[:1],
			then(checking, sentence([]string{"deny", "opening"}, day("friday")), result("c1", "open", nil), result("c2", "found", map[string]any{"time": "09:00"})),
			[]string{"opening.found", "common.what_change"}},
		{"a no by itself during a lookup stops the write after it", refusable[:1],
			then(checking, sentence([]string{"opening"}, day("friday")), result("c1", "open", nil), sentence([]string{"deny"}), result("c2", "found", map[string]any{"time": "09:00"})),
			[]string{"opening.found", "common.what_change"}},
		{"a question asked since replaces the no", refusable[:1],
			then(checking, sentence([]string{"deny", "opening"}, day("friday")), result("c1", "open", nil), result("c2", "last_one", map[string]any{"time": "09:00"}),
				sentence([]string{"affirm"})),
			[]string{"book"}},
		{"but not one about the other flow", refusable[:1],
			then(checking, sentence([]string{"deny", "opening"}), result("c1", "open", nil), sentence([]string{"inform"}, day("friday")), result("c2", "found", map[string]any{"time": "09:00"})),
			[]string{"opening.found", "common.what_change"}},
		{"a stop handed back after its flow finished doesn't stop anything", nil,
			then(confirmed, parrot, result("c2", "booked", nil), handBack("stop_task")), []string{"common.anything_else"}},
		{"and with another flow active, it does stop that one", nil,
			then(confirmed, parrot, sentence([]string{"cancel"}), parrot, result("c2", "booked", nil), answered, handBack("stop_task")),
			[]string{"common.stopped", "common.anything_else"}},
		{"a request handed back with a question, after it was carried out, still answers the question", nil,
			then(confirmed, sentence([]string{"off_map", "hours"}), result("c2", "booked", nil), handBack("book")),
			[]string{"answer.hours", "common.anything_else"}},
		{"a goodbye handed back while a write is held ends the call", refusable[:1],
			then(asking, handBack("goodbye")), []string{"goodbye"}},
		{"a thank-you handed back while a write is held lets it go out", refusable[:1],
			then(asking, handBack("thanks")), []string{"book"}},
		{"a no said while a lookup waited to ask its day stops the write too", refusable[:1],
			then(checking, sentence([]string{"opening"}), sentence([]string{"deny"}), result("c1", "open", nil), sentence([]string{"inform"}, day("friday")), result("c2", "found", map[string]any{"time": "09:00"})),
			[]string{"opening.found", "common.what_change"}},
		{"a no to the lookup's own question doesn't", refusable[:1],
			then(checking, sentence([]string{"opening"}), result("c1", "open", nil), sentence([]string{"deny"}, day("friday")), result("c2", "found", map[string]any{"time": "09:00"})),
			[]string{"opening.found", "book"}},
		{"a name said after a request that the live model didn't get is for that request", nil,
			then(checking, sentence([]string{"off_map", "deny", "cancel"}), leo, result("c1", "open", nil), failed),
			[]string{"common.not_understood", "book.confirm.again"}},
		{"also when a no dropped the requests before it", unconfirmed[1:],
			then(checking, sentence([]string{"cancel"}), sentence([]string{"cancel"}), parrot, result("c1", "open", nil), sentence([]string{"deny"}), leo, handBack("cancel")),
			[]string{"book.confirm.again"}},
		{"a request that waits next to the active one runs when that is stopped", nil,
			then(checking, sentence([]string{"off_map", "deny", "cancel"}), result("c1", "open", nil), handBack("book"), sentence([]string{"stop_task"})),
			[]string{"common.stopped", "common.anything_else", "cancel.confirm"}},
		{"a no at a confirm, where a no stays, asks the question again",
			[]jsonpatch.Patch{set("/handlers/no", map[string]any{"then": "stay", "say": "common.still_there"})},
			then(confirmed[:len(confirmed)-1], sentence([]string{"deny"})), []string{"common.still_there", "book.confirm.again"}},
		{"another day for the booking is an objection, also while a request waits", []jsonpatch.Patch{retry},
			then(confirmed, sentence([]string{"cancel"}), sentence([]string{"inform"}, day("monday")), wrong("c2")),
			[]string{"common.tool_error", "common.anything_else", "cancel.confirm", "ask_live"}},
		{"a second no takes the second entry", []jsonpatch.Patch{twoNos},
			then(confirmed[:len(confirmed)-1], sentence([]string{"deny"}), sentence([]string{"deny"})), []string{"common.still_there"}},
		{"and the count starts over after a yes", []jsonpatch.Patch{twoNos, refusable[1],
			{Op: "add", Path: "/flows/book/steps/5/on/taken", Value: refusable[2].Value}},
			then(confirmed[:len(confirmed)-1], sentence([]string{"deny"}), sentence([]string{"affirm"}), sentence([]string{"affirm"}),
				result("c2", "taken", map[string]any{"day": "friday", "time": "10:30"}), sentence([]string{"deny"})),
			[]string{"common.what_change"}},
		{"a no while the write is held stops it", refusable[:1],
			then(asking, failed, sentence([]string{"deny"})), []string{"common.what_change"}},
		{"a no and another day checks that day", refusable[:1],
			then(asking, sentence([]string{"deny"}, day("monday")), answered), []string{"words", "check"}},
		{"a yes after a no that nothing answered doesn't send the write", refusable[:1],
			then(asking, handBack("deny"), sentence([]string{"affirm"})), []string{"common.what_change"}},
		{"with no line for a sentence off the map, a held write isn't silent",
			append(refusable[:1:1], set("/handlers/off_map", map[string]any{"then": "stay"})), asking, []string{"common.how_help"}},
		{"a time handed back that repeats the offer after a no doesn't accept it", nil,
			[]spec.Event{start, bookFriday, offerMonday, parrot, sentence([]string{"deny"}), handBack("", at("10:30"))},
			[]string{"book.taken.again"}},
		{"a time handed back that repeats the offer accepts it", nil,
			[]spec.Event{start, bookFriday, offerMonday, parrot, handBack("", at("10:30"))},
			[]string{"book.name"}},
		{"a time the caller named themselves doesn't accept the offer when only the intent is handed back", nil,
			[]spec.Event{start, bookFriday, offerMonday, sentence([]string{"off_map"}, at("10:30")), handBack("inform")},
			[]string{"check"}},
		{"nor in the rest of a sentence off the map", nil,
			[]spec.Event{start, bookFriday, offerMonday, sentence([]string{"off_map"}, at("10:30")), failed},
			[]string{"common.not_understood", "check"}},
		{"a no handed back for a sentence that had waited doesn't answer a newer question", nil,
			then(checking, parrot, result("c1", "open", nil), handBack("deny")), []string{"book.confirm.again"}},
		{"an unknown intent handed back is a failure, whatever its values", nil,
			[]spec.Event{start, sentence([]string{"book"}), parrot, handBack("sell_house", day("friday"))},
			[]string{"common.not_understood", "book.day.again"}},
		{"another flow handed back for a sentence that had waited waits for the booking", nil,
			then(checking, parrot, result("c1", "open", nil), handBack("cancel")), []string{"book.confirm.again"}},
		{"the live model has answered the questions of the sentence", nil,
			[]spec.Event{start, sentence([]string{"off_map", "hours"}), answered}, []string{"words", "common.anything_else"}},
		{"a yes with another request, off the map at a confirm, has no rest", nil,
			then(confirmed[:len(confirmed)-1], sentence([]string{"affirm", "cancel", "off_map"}), failed),
			[]string{"common.not_understood", "book.confirm.again"}},
		{"\"no, not eleven\" off the map at an offer of eleven sends nothing", refusable,
			then(refused[:len(refused)-2], result("c2", "taken", map[string]any{"day": "friday", "time": "11:00"}), sentence([]string{"deny", "off_map"}, at("11:00")), failed),
			[]string{"common.not_understood", "book.taken"}},
	} {
		t.Run(c.title, func(t *testing.T) {
			g := loadGraph(t, cases+"/graphs/visits.json", c.change...)
			var s spec.State
			var last []spec.Effect
			for i, e := range c.events {
				next, effects, err := pureStep(t, g, s, e)
				if err != nil {
					t.Fatalf("event %d: %v", i, err)
				}
				s, last = saveAndLoad(t, next), effects
			}
			if got := names(last); !slices.Equal(got, c.want) {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

// TestStepsRunAgain goes from nine to eleven and back. A step that ran again since has to run once more.
func TestStepsRunAgain(t *testing.T) {
	g := loadGraph(t, cases+"/graphs/trips.json")
	from, to := "from", "to"
	at := func(v string) spec.ValueReading { return spec.ValueReading{Entity: "time", Value: v} }
	runs := func(call string) spec.ToolResult { return spec.ToolResult{Call: call, Outcome: "runs"} }
	var s spec.State
	for _, turn := range []struct {
		event spec.Event
		want  string
	}{
		{spec.Start{Date: "2026-12-21", Context: spec.Values{"account": "4417"}}, "greeting"},
		{sentence([]string{"trip"}, spec.ValueReading{Entity: "city", Slot: &from, Value: "boston"},
			spec.ValueReading{Entity: "city", Slot: &to, Value: "austin"}, at("09:00")), "check_route"},
		{runs("c1"), "trip.confirm"},
		{sentence([]string{"affirm"}), "reserve"},
		{spec.ToolResult{Call: "c2", Outcome: "sold_out", Fields: map[string]any{"next": "10:30"}}, "trip.sold_out"},
		{sentence([]string{"inform"}, at("11:00")), "check_route"},
		{runs("c3"), "trip.confirm"},
		{sentence([]string{"deny"}, at("09:00")), "check_route"},
		{runs("c4"), "trip.confirm"},
	} {
		next, effects, err := pureStep(t, g, s, turn.event)
		if err != nil {
			t.Fatal(err)
		}
		if got := names(effects); !slices.Equal(got, []string{turn.want}) {
			t.Fatalf("got %v, want %s", got, turn.want)
		}
		s = saveAndLoad(t, next)
	}
}

func TestHandedBackRequestKeepsItsPlace(t *testing.T) {
	g := loadGraph(t, dentalGraph)
	s, _, err := Step(g, spec.State{}, spec.Start{Context: contextOf(g), Date: "2026-12-21"})
	if err != nil {
		t.Fatal(err)
	}
	service := spec.ValueReading{Entity: "service", Value: "cleaning"}
	day, at := spec.ValueReading{Entity: "weekday", Value: "friday"}, spec.ValueReading{Entity: "time", Value: "09:00"}
	move, cancel := "move_visit", "cancel_visit"
	for _, e := range []spec.Event{sentence([]string{"book_visit"}, service, day, at), sentence([]string{move}),
		sentence([]string{"off_map"}), spec.ToolResult{Call: "c1", Outcome: "open"}, spec.LiveDone{Intent: &cancel}} {
		if s, _, err = Step(g, s, e); err != nil {
			t.Fatal(err)
		}
	}
	var waiting []string
	for _, k := range s.Kept {
		waiting = append(waiting, k.Heard.Reading.Intents[0].ID)
	}
	if want := []string{move, cancel}; !slices.Equal(waiting, want) {
		t.Errorf("these wait: %v, want %v", waiting, want)
	}
}
