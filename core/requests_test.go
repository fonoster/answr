package core

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/fonoster/answr/internal/jsonpatch"
	"github.com/fonoster/answr/spec"
)

// TestRequestsThatWait wants every call of a conversation, in order and with its arguments, and the last thing said.
func TestRequestsThatWait(t *testing.T) {
	value := func(v string) spec.ValueReading {
		switch v {
		case "monday", "tuesday", "friday":
			return spec.ValueReading{Entity: "weekday", Value: v}
		case "09:00", "10:30", "11:00":
			return spec.ValueReading{Entity: "time", Value: v}
		}
		return spec.ValueReading{Entity: "person_name", Value: v}
	}
	// say is a sentence: its intents, and then its values.
	say := func(intents string, values ...string) spec.Heard {
		var read []spec.ValueReading
		for _, v := range values {
			read = append(read, value(v))
		}
		return sentence(strings.Fields(intents), read...)
	}
	unheard := func(intents string, values ...string) spec.Heard {
		h := say(intents, values...)
		h.Unheard = true
		return h
	}
	handBack := func(intent string, values ...string) spec.LiveDone {
		return spec.LiveDone{Intent: &intent, Values: say("", values...).Reading.Values}
	}
	result := func(call, outcome string) spec.ToolResult { return spec.ToolResult{Call: call, Outcome: outcome} }
	found := func(call string) spec.ToolResult {
		return spec.ToolResult{Call: call, Outcome: "found", Fields: map[string]any{"time": "09:00"}}
	}
	lastOne := func(call string) spec.ToolResult {
		return spec.ToolResult{Call: call, Outcome: "last_one", Fields: map[string]any{"time": "10:30"}}
	}
	text := "It can wait outside."
	answered, failed := spec.LiveDone{Text: &text}, liveFailed()
	invalid := spec.ProblemInvalid
	noTime := sentence([]string{"inform"}, spec.ValueReading{Entity: "time", Problem: &invalid})
	noDay := sentence([]string{"inform"}, spec.ValueReading{Entity: "weekday", Problem: &invalid})

	noName := sentence([]string{"inform"}, spec.ValueReading{Entity: "person_name", Problem: &invalid})

	noConfirm := []jsonpatch.Patch{{Op: "remove", Path: "/flows/book/steps/4"}, {Op: "remove", Path: "/flows/cancel/steps/1"}}
	const ana, leo, sam = "Ana Diaz", "Leo Marsh", "Sam Lee"
	const check, bookAna = "check friday 09:00", "book friday Ana Diaz 09:00"
	booking := say("book", "friday", "09:00", ana)
	yes := say("affirm")

	for _, c := range []struct {
		title  string
		change []jsonpatch.Patch
		events []spec.Event
		calls  []string
		last   []string
	}{
		// What was said last wins.
		{"\"Tuesday\" and then \"no, Monday\" is Monday", nil,
			[]spec.Event{say("cancel", ana), yes, say("book", "friday", "09:00"), say("inform", "tuesday"), say("deny", "monday"), result("c1", "canceled")},
			[]string{"cancel Ana Diaz", "check monday 09:00"}, []string{"cancel.canceled", "check"}},
		{"a no corrects the name of the request", noConfirm,
			[]spec.Event{booking, say("cancel"), say("inform", leo), say("deny", sam), result("c1", "open"), result("c2", "booked")},
			[]string{check, bookAna, "cancel Sam Lee"}, []string{"book.booked", "cancel"}},
		{"also when it names the request", noConfirm,
			[]spec.Event{booking, say("cancel"), say("inform", leo), say("deny cancel", sam), result("c1", "open"), result("c2", "booked")},
			[]string{check, bookAna, "cancel Sam Lee"}, []string{"book.booked", "cancel"}},
		{"a name before the request is for the booking, and one after it for the request", noConfirm,
			[]spec.Event{booking, say("inform", sam), say("cancel"), say("inform", leo), result("c1", "open"), result("c2", "booked")},
			[]string{check, "book friday Sam Lee 09:00", "cancel Leo Marsh"}, []string{"book.booked", "cancel"}},
		{"a name next to a question goes to the request too", noConfirm,
			[]spec.Event{booking, say("cancel"), say("hours", leo), result("c1", "open"), result("c2", "booked")},
			[]string{check, bookAna, "cancel Leo Marsh"}, []string{"book.booked", "cancel"}},
		{"a name for the booking since then keeps the next one away from the request", noConfirm,
			[]spec.Event{say("book", "friday", "09:00"), say("cancel", leo), result("c1", "open"), say("inform", ana), say("inform", sam), result("c2", "booked"), answered},
			[]string{check, bookAna, "cancel Leo Marsh"}, []string{"words", "cancel"}},
		{"a name handed back is for the request before its sentence", noConfirm,
			[]spec.Event{booking, say("cancel"), say("off_map"), result("c1", "open"), handBack("inform", leo), result("c2", "booked")},
			[]string{check, bookAna, "cancel Leo Marsh"}, []string{"book.booked", "cancel"}},
		{"and so is one next to what the live model answered", noConfirm,
			[]spec.Event{booking, say("cancel"), say("off_map", leo), result("c1", "open"), answered, result("c2", "booked")},
			[]string{check, bookAna, "cancel Leo Marsh"}, []string{"book.booked", "cancel"}},

		{"two names said after a sentence move together to the request read in it", noConfirm,
			[]spec.Event{booking, say("off_map"), result("c1", "open"), say("inform", leo), say("inform", sam), handBack("cancel"), result("c2", "booked")},
			[]string{check, bookAna, "cancel Sam Lee"}, []string{"book.booked", "cancel"}},

		{"a request handed back from before the same request, corrected since, is that one", noConfirm,
			[]spec.Event{say("off_map"), say("book", "tuesday"), say("deny", "monday"), handBack("book", "tuesday"), say("inform", "09:00"), result("c1", "open"), say("inform", ana), result("c2", "booked")},
			[]string{"check monday 09:00", "book monday Ana Diaz 09:00"}, []string{"book.booked", "common.anything_else"}},
		{"also while a task goes on", noConfirm[:1],
			[]spec.Event{say("cancel", ana), say("off_map"), say("book", "tuesday"), say("deny", "monday"), handBack("book", "tuesday"), yes, result("c1", "canceled"), say("inform", "09:00"), result("c2", "open"), result("c3", "booked")},
			[]string{"cancel Ana Diaz", "check monday 09:00", "book monday Ana Diaz 09:00"}, []string{"book.booked", "common.anything_else"}},
		{"a write that fails isn't retried after a no, also when that is about the request",
			append(noConfirm[:2:2], jsonpatch.Patch{Op: "replace", Path: "/handlers/tool_error", Value: []any{map[string]any{"then": "retry"}, map[string]any{"then": "finish", "say": "common.tool_error"}}}),
			[]spec.Event{say("cancel", ana), say("book", "friday"), say("deny", "monday"), result("c1", "error")},
			[]string{"cancel Ana Diaz"}, []string{"common.tool_error", "common.anything_else"}},

		// A caller who insists.
		{"asking twice at the same question starts it", nil,
			[]spec.Event{booking, say("cancel"), result("c1", "open"), say("cancel"), say("cancel")},
			[]string{check}, []string{"cancel.confirm"}},
		{"and so does a yes that isn't one, said twice", nil,
			[]spec.Event{booking, result("c1", "open"), say("affirm cancel", leo), say("affirm cancel", leo)},
			[]string{check}, []string{"cancel.confirm"}},
		{"asking once after \"what would you like to change?\" starts it", nil,
			[]spec.Event{booking, say("cancel"), result("c1", "open"), say("deny"), say("cancel")},
			[]string{check}, []string{"cancel.confirm"}},
		{"another name at the question is another cancellation", noConfirm[1:],
			[]spec.Event{booking, say("cancel", leo), result("c1", "open"), say("cancel", sam), yes, result("c2", "booked"), result("c3", "canceled")},
			[]string{check, bookAna, "cancel Leo Marsh", "cancel Sam Lee"}, []string{"cancel.canceled", "cancel"}},
		{"a time next to a request that waits is taken", noConfirm[1:],
			[]spec.Event{booking, say("cancel", leo), result("c1", "open"), say("cancel", "11:00")},
			[]string{check, "check friday 11:00"}, []string{"check"}},

		// Requests that would be lost.
		{"two cancellations said during a lookup both run", noConfirm,
			[]spec.Event{say("opening", "friday"), say("cancel", leo), say("cancel", sam), found("c1"), result("c2", "canceled")},
			[]string{"first_opening friday", "cancel Leo Marsh", "cancel Sam Lee"}, []string{"cancel.canceled", "cancel"}},
		{"a lookup that fails inside a booking loses no request", noConfirm,
			[]spec.Event{say("book", "friday", ana), say("opening", "friday"), say("cancel", leo), result("c1", "error"), say("inform", "09:00"), result("c2", "open"), result("c3", "booked")},
			[]string{"first_opening friday", check, bookAna, "cancel Leo Marsh"}, []string{"book.booked", "cancel"}},
		{"a no starts the first of two, and the second runs after it", noConfirm[1:],
			[]spec.Event{booking, say("cancel", leo), say("cancel", sam), result("c1", "open"), say("deny cancel"), result("c2", "canceled")},
			[]string{check, "cancel Leo Marsh", "cancel Sam Lee"}, []string{"cancel.canceled", "cancel"}},
		{"a no with another name starts in place of the last one", noConfirm[1:],
			[]spec.Event{booking, say("cancel", ana), say("cancel", leo), result("c1", "open"), say("deny cancel", sam), result("c2", "canceled")},
			[]string{check, "cancel Sam Lee", "cancel Ana Diaz"}, []string{"cancel.canceled", "cancel"}},
		{"a lookup asked for with a stop ends before the request starts", nil,
			[]spec.Event{booking, say("cancel"), result("c1", "open"), say("stop_task opening")},
			[]string{check}, []string{"opening.day"}},
		{"and so does one asked for with a no, while something else is sent", noConfirm,
			[]spec.Event{say("cancel", ana), say("book", "friday"), say("deny opening"), result("c1", "canceled"), say("inform", "monday"), found("c2")},
			[]string{"cancel Ana Diaz", "first_opening monday"}, []string{"opening.found", "book.time"}},
		{"a request that comes out of the live model runs after the one before it", noConfirm,
			[]spec.Event{say("opening", "friday"), say("cancel", leo), say("off_map"), found("c1"), handBack("cancel", sam), result("c2", "canceled")},
			[]string{"first_opening friday", "cancel Leo Marsh", "cancel Sam Lee"}, []string{"cancel.canceled", "cancel"}},

		// Without a confirm, nothing is canceled after "forget it", nor twice.
		{"\"forget it\" during the check cancels nothing", noConfirm,
			[]spec.Event{booking, say("cancel"), say("stop_task")}, []string{check}, []string{"common.stopped", "common.anything_else"}},
		{"nor at a question", noConfirm,
			[]spec.Event{say("book", "friday", "09:00"), say("cancel", leo), result("c1", "open"), say("stop_task")}, []string{check}, []string{"common.stopped", "common.anything_else"}},
		{"nor during the booking", noConfirm,
			[]spec.Event{booking, say("cancel"), result("c1", "open"), say("stop_task"), result("c2", "booked")}, []string{check, bookAna}, []string{"book.booked", "common.anything_else"}},
		{"with a confirm, it still asks after the booking", nil,
			[]spec.Event{booking, say("cancel"), result("c1", "open"), yes, say("stop_task"), result("c2", "booked")}, []string{check, bookAna}, []string{"book.booked", "cancel.confirm"}},
		{"\"cancel my visit\" and \"forget it\", both to a busy live model, leave nothing", nil,
			[]spec.Event{say("off_map"), say("cancel"), say("stop_task")}, nil, []string{"common.how_help"}},
		{"a no at the confirm of the booking is about the booking", noConfirm[1:],
			[]spec.Event{booking, say("cancel", leo), result("c1", "open"), say("deny"), yes, yes, result("c2", "booked")},
			[]string{check, bookAna, "cancel Leo Marsh"}, []string{"book.booked", "cancel"}},
		{"a request with a name takes the place of one without", noConfirm,
			[]spec.Event{booking, say("cancel"), say("cancel", leo), result("c1", "open"), result("c2", "booked"), result("c3", "canceled")},
			[]string{check, bookAna, "cancel Leo Marsh"}, []string{"cancel.canceled", "common.anything_else"}},
		{"a cancellation that ends with the name of one that waits ends that one too", nil,
			[]spec.Event{booking, say("cancel", leo), say("cancel", sam), result("c1", "open"), yes, result("c2", "booked"), say("deny", sam), yes, result("c3", "canceled")},
			[]string{check, bookAna, "cancel Sam Lee"}, []string{"cancel.canceled", "common.anything_else"}},

		// A lookup inside a task.
		{"a name given at the question of a lookup is for the booking", noConfirm[:1],
			[]spec.Event{say("book", "friday", "09:00", leo), say("opening"), result("c1", "open"), say("inform", ana), say("inform", "friday"), found("c2")},
			[]string{check, "first_opening friday", bookAna}, []string{"opening.found", "book"}},
		{"of two times said for the booking, the last one counts", noConfirm[:1],
			[]spec.Event{say("book", "friday", ana), say("opening"), say("hours", "11:00"), say("inform", "10:30"), say("inform", "monday"), found("c1")},
			[]string{"first_opening monday", "check friday 10:30"}, []string{"opening.found", "check"}},
		{"also when the first one waited behind a question", noConfirm[:1],
			[]spec.Event{say("book", "friday", ana), say("opening", "monday"), say("hours", "11:00"), say("inform", "09:00"), lastOne("c1"), say("inform", "tuesday"), found("c2")},
			[]string{"first_opening monday", "first_opening tuesday", "check friday 09:00"}, []string{"opening.found", "check"}},
		{"and an offer taken after them counts more", noConfirm[:1],
			[]spec.Event{say("book", "friday", ana), say("opening", "monday"), say("inform", "11:00"), lastOne("c1"), yes},
			[]string{"first_opening monday", "check monday 10:30"}, []string{"check"}},
		{"a no said after that name still stops the write", noConfirm[:1],
			[]spec.Event{say("book", "friday", "09:00", leo), say("opening", "friday"), result("c1", "open"), say("inform", ana), say("deny hours"), found("c2")},
			[]string{check, "first_opening friday"}, []string{"opening.found", "answer.hours", "common.what_change"}},
		{"also when the lookup still had a question", noConfirm[:1],
			[]spec.Event{say("book", "friday", "09:00", leo), say("opening"), say("inform", ana), say("deny hours"), result("c1", "open"), say("inform", "friday"), found("c2")},
			[]string{check, "first_opening friday"}, []string{"opening.found", "common.what_change"}},
		{"also with a name before it that isn't one", noConfirm[:1],
			[]spec.Event{say("book", "friday", "09:00", leo), say("opening"), noName, say("inform", ana), say("deny hours"), result("c1", "open"), say("inform", "friday"), found("c2")},
			[]string{check, "first_opening friday"}, []string{"opening.found", "common.what_change"}},
		{"the last no counts, whichever ran first", noConfirm[:1],
			[]spec.Event{say("book", "friday", "09:00", leo), say("deny opening"), say("deny", ana), say("inform", "friday"), say("deny hours"), result("c1", "open"), found("c2")},
			[]string{check, "first_opening friday"}, []string{"opening.found", "common.what_change"}},
		{"\"stop, just book it\" during the lookup keeps the name for the booking", noConfirm[:1],
			[]spec.Event{say("book", "friday", "09:00", leo), say("opening", "friday"), result("c1", "open"), say("inform", ana), say("stop_task book")},
			[]string{check, "first_opening friday", bookAna}, []string{"book"}},
		{"a no with a lookup that ran since still stops the write", noConfirm[:1],
			[]spec.Event{say("book", "friday", "09:00", leo), say("opening", "friday"), say("deny opening"), result("c1", "open"), found("c2")},
			[]string{check, "first_opening friday"}, []string{"opening.found", "common.what_change"}},
		{"a day for the lookup and a time for the booking go to both", noConfirm[:1],
			[]spec.Event{say("book", "friday", "09:00", leo), say("opening"), result("c1", "open"), say("inform", "friday", "10:30"), found("c2")},
			[]string{check, "first_opening friday", "check friday 10:30"}, []string{"opening.found", "check"}},
		{"also when the lookup gave the booking a day said before the no", noConfirm[:1],
			[]spec.Event{say("book", "friday", "09:00", leo), noDay, say("opening", "friday"), say("deny opening"), result("c1", "open"), found("c2")},
			[]string{check, "first_opening friday"}, []string{"opening.found", "common.what_change"}},
		{"a name said after a task was dropped is the last one", noConfirm,
			[]spec.Event{say("book", "friday", "09:00", leo), result("c1", "open"), result("c2", "booked"), say("hours", ana), say("cancel")},
			[]string{check, "book friday Leo Marsh 09:00", "cancel Ana Diaz"}, []string{"cancel"}},
		{"\"no, it's for Leo Marsh\" corrects the booking, and not a request without a name", noConfirm,
			[]spec.Event{booking, say("cancel"), say("deny", leo), result("c1", "open")},
			[]string{check, "book friday Leo Marsh 09:00"}, []string{"book"}},
		{"\"no, cancel the visit of Sam Lee\" at a question takes the place of the one that waits", nil,
			[]spec.Event{booking, say("cancel", leo), result("c1", "open"), say("deny cancel", sam), yes, result("c2", "canceled")},
			[]string{check, "cancel Sam Lee"}, []string{"cancel.canceled", "common.anything_else"}},
		{"a name that the lookup can't use doesn't count as said for it", noConfirm,
			[]spec.Event{say("opening", "friday"), say("cancel"), say("hours", "monday", leo), say("inform", ana), found("c1")},
			[]string{"first_opening friday", "cancel Ana Diaz"}, []string{"opening.found", "answer.hours", "cancel"}},
		{"two that became the same start once", nil,
			[]spec.Event{booking, say("cancel", leo), say("cancel", sam), say("deny", leo), result("c1", "open"), yes, result("c2", "booked"), say("inform", ana), yes, result("c3", "canceled")},
			[]string{check, bookAna, "cancel Ana Diaz"}, []string{"cancel.canceled", "common.anything_else"}},
		{"a question that comes back after a lookup and an answer is said again", nil,
			[]spec.Event{say("book", "friday", "09:00"), result("c1", "open"), say("opening", "friday"), say("hours"), found("c2")},
			[]string{check, "first_opening friday"}, []string{"opening.found", "answer.hours", "book.name.again"}},
		{"a yes to a reply that nobody heard gets all of it again, also what was booked", nil,
			[]spec.Event{booking, result("c1", "open"), say("affirm cancel"), result("c2", "booked"), unheard("affirm")},
			[]string{check, bookAna}, []string{"book.booked", "cancel.confirm"}},
		{"also with an answer in between", nil,
			[]spec.Event{booking, result("c1", "open"), say("affirm cancel"), say("hours"), result("c2", "booked"), unheard("affirm")},
			[]string{check, bookAna}, []string{"book.booked", "answer.hours", "cancel.confirm"}},
		{"and \"what?\" gets the same", nil,
			[]spec.Event{booking, result("c1", "open"), say("affirm cancel"), say("hours"), result("c2", "booked"), say("repeat")},
			[]string{check, bookAna}, []string{"book.booked", "answer.hours", "cancel.confirm"}},
		{"a yes with a request, to a question that nobody heard, waits for a yes to it", nil,
			[]spec.Event{booking, result("c1", "open"), unheard("affirm cancel", leo), yes, result("c2", "booked")},
			[]string{check, bookAna}, []string{"book.booked", "cancel.confirm"}},
		{"\"forget it, just cancel that visit\" during a write cancels the one that waits", noConfirm,
			[]spec.Event{booking, say("cancel", leo), result("c1", "open"), say("stop_task cancel"), result("c2", "booked")},
			[]string{check, bookAna, "cancel Leo Marsh"}, []string{"book.booked", "cancel"}},
		{"also when the live model finds that they said it", noConfirm,
			[]spec.Event{booking, say("cancel", leo), say("off_map cancel"), result("c1", "open"), handBack("stop_task")},
			[]string{check, "cancel Leo Marsh"}, []string{"cancel"}},
		{"also when they asked for it again at a question", noConfirm,
			[]spec.Event{booking, say("cancel", leo), spec.ToolResult{Call: "c1", Outcome: "taken", Fields: map[string]any{"day": "friday", "time": "10:30"}}, say("off_map cancel"), handBack("stop_task")},
			[]string{check, "cancel Leo Marsh"}, []string{"cancel"}},
		{"a name that the live model finds in the sentence that asked goes with it", noConfirm,
			[]spec.Event{booking, say("off_map cancel"), result("c1", "open"), handBack("inform", leo), result("c2", "booked")},
			[]string{check, bookAna, "cancel Leo Marsh"}, []string{"book.booked", "cancel"}},
		{"and a no that it finds there starts it at once", nil,
			[]spec.Event{booking, say("off_map cancel", leo), spec.ToolResult{Call: "c1", Outcome: "taken", Fields: map[string]any{"day": "friday", "time": "10:30"}}, handBack("deny")},
			[]string{check}, []string{"cancel.confirm"}},
		{"a request that nobody heard the question for starts after the live model too", nil,
			[]spec.Event{booking, result("c1", "open"), unheard("off_map cancel", leo), answered},
			[]string{check}, []string{"words", "cancel.confirm"}},
		{"a request that nobody heard the question for takes the first that waits, and the other stays", nil,
			[]spec.Event{booking, say("cancel", leo), say("cancel", sam), result("c1", "open"), unheard("cancel"), yes, result("c2", "canceled")},
			[]string{check, "cancel Leo Marsh"}, []string{"cancel.canceled", "cancel.confirm"}},
		{"\"no, cancel that visit\" said twice starts it, and is no answer to its question", nil,
			[]spec.Event{booking, say("cancel", leo), say("deny cancel"), say("deny cancel"), result("c1", "open")},
			[]string{check}, []string{"cancel.confirm"}},
		{"after the same was asked for again, \"no, Ana Diaz\" corrects that one", nil,
			[]spec.Event{booking, say("cancel", leo), say("cancel", sam), say("cancel", leo), say("deny", ana), result("c1", "open"), yes, result("c2", "booked"), yes},
			[]string{check, bookAna, "cancel Ana Diaz"}, []string{"cancel"}},
		{"a day and a name whose last ones went to two places are for the booking", noConfirm[:1],
			[]spec.Event{booking, say("cancel", leo), say("inform", "monday"), say("inform", sam), say("inform", "tuesday", ana), result("c1", "open"), result("c2", "open"), result("c3", "booked")},
			[]string{check, "check tuesday 09:00", "book tuesday Ana Diaz 09:00"}, []string{"book.booked", "cancel.confirm"}},
		{"a goodbye drops them", nil,
			[]spec.Event{booking, say("cancel", leo), say("goodbye")}, []string{check}, []string{"goodbye"}},
		{"also next to a yes to what the lookup offers", noConfirm[:1],
			[]spec.Event{say("book", "friday", leo), say("opening", "friday"), lastOne("c1"), say("affirm", ana), result("c2", "open")},
			[]string{"first_opening friday", "check friday 10:30", "book friday Ana Diaz 10:30"}, []string{"book"}},
		{"a name for a booking that is dropped is still known", nil,
			[]spec.Event{say("book", "friday", "09:00"), say("opening"), result("c1", "open"), say("inform", ana), say("stop_task"), say("cancel")},
			[]string{check}, []string{"cancel.confirm"}},
		{"\"yes, book it\" to what a lookup offers goes on with the booking", nil,
			[]spec.Event{say("book", "friday", ana), say("opening", "friday"), lastOne("c1"), say("affirm book"), result("c2", "open"), yes, result("c3", "booked")},
			[]string{"first_opening friday", "check friday 10:30", "book friday Ana Diaz 10:30"}, []string{"book.booked", "common.anything_else"}},

		// Nothing is asked while a sentence waits.
		{"a day that doesn't exist is asked for after the answers", nil,
			[]spec.Event{booking, noDay, say("hours"), result("c1", "open")}, []string{check}, []string{"answer.hours", "book.day.invalid"}},
		{"also after a lookup that failed", nil,
			[]spec.Event{booking, noTime, say("opening", "friday"), result("c1", "open"), result("c2", spec.OutcomeError)},
			[]string{check, "first_opening friday"}, []string{"common.tool_error", "book.time.invalid"}},
		{"and not at all when another one was said since", nil,
			[]spec.Event{booking, noDay, say("inform", "monday"), result("c1", "open")}, []string{check, "check monday 09:00"}, []string{"check"}},
		{"a yes with a lookup at an offer looks before the next question", nil,
			[]spec.Event{say("book", "friday", "09:00"), spec.ToolResult{Call: "c1", Outcome: "taken", Fields: map[string]any{"day": "friday", "time": "10:30"}}, say("affirm opening", "friday"), found("c2")},
			[]string{check, "first_opening friday"}, []string{"opening.found", "book.name"}},
		{"a failed live turn still asks the question at the end", nil,
			[]spec.Event{booking, say("off_map"), say("hours"), result("c1", "open"), failed},
			[]string{check}, []string{"common.not_understood", "answer.hours", "book.confirm"}},
	} {
		t.Run(c.title, func(t *testing.T) {
			g := loadGraph(t, cases+"/graphs/visits.json", c.change...)
			s, _, err := Step(g, spec.State{}, spec.Start{Date: "2026-12-21"})
			if err != nil {
				t.Fatal(err)
			}
			var calls []string
			var last []spec.Effect
			for i, e := range c.events {
				next, effects, err := pureStep(t, g, s, e)
				if err != nil {
					t.Fatalf("event %d: %v", i, err)
				}
				s, last = saveAndLoad(t, next), effects
				calls = append(calls, callsIn(effects)...)
			}
			if s.Ended && len(s.Requests) > 0 {
				t.Errorf("%d requests still wait after the end", len(s.Requests))
			}
			if !slices.Equal(calls, c.calls) {
				t.Errorf("sent %q, want %q", calls, c.calls)
			}
			if got := names(last); !slices.Equal(got, c.last) {
				t.Errorf("got %v, want %v", got, c.last)
			}
		})
	}
}

func callsIn(effects []spec.Effect) []string {
	var calls []string
	for _, e := range effects {
		if call, ok := e.(spec.Call); ok {
			text := call.Tool
			for _, name := range slices.Sorted(maps.Keys(call.Arguments)) {
				text += fmt.Sprint(" ", call.Arguments[name])
			}
			calls = append(calls, text)
		}
	}
	return calls
}

// TestBothCitiesGoToTheTrip has two values of one entity, for two slots of a request.
func TestBothCitiesGoToTheTrip(t *testing.T) {
	g := loadGraph(t, cases+"/graphs/trips.json",
		jsonpatch.Patch{Op: "add", Path: "/tools/remind", Value: map[string]any{"description": "Send a reminder.", "effect": "write",
			"parameters": map[string]any{"type": "object", "properties": map[string]any{}}, "outcomes": map[string]any{"sent": map[string]any{}}}},
		jsonpatch.Patch{Op: "add", Path: "/intents/remind", Value: map[string]any{"kind": "flow", "description": "Get a reminder."}},
		jsonpatch.Patch{Op: "add", Path: "/flows/remind", Value: map[string]any{"steps": []any{
			map[string]any{"id": "remind", "call": "remind", "with": map[string]any{}, "on": map[string]any{"sent": map[string]any{"then": "finish"}}}}}})
	from, to := "from", "to"
	var s spec.State
	var calls []string
	for _, e := range []spec.Event{spec.Start{Date: "2026-12-21", Context: spec.Values{"account": "4417"}}, sentence([]string{"remind"}),
		sentence([]string{"trip"}, spec.ValueReading{Entity: "city", Slot: &from, Value: "boston"}),
		sentence([]string{"inform"}, spec.ValueReading{Entity: "city", Slot: &to, Value: "austin"}),
		spec.ToolResult{Call: "c1", Outcome: "sent"}, sentence([]string{"inform"}, spec.ValueReading{Entity: "time", Value: "09:00"})} {
		next, effects, err := pureStep(t, g, s, e)
		if err != nil {
			t.Fatal(err)
		}
		s, calls = saveAndLoad(t, next), append(calls, callsIn(effects)...)
	}
	if want := []string{"remind", "check_route boston 09:00 austin"}; !slices.Equal(calls, want) {
		t.Errorf("sent %q, want %q", calls, want)
	}
}

// TestNoAfterTheLiveModel has a no that was about the task: its day doesn't go to a request once the live model is done.
func TestNoAfterTheLiveModel(t *testing.T) {
	g := withoutConfirms(t, dentalGraph)
	friday, tuesday := spec.ValueReading{Entity: "weekday", Value: "friday"}, spec.ValueReading{Entity: "weekday", Value: "tuesday"}
	time := spec.ValueReading{Entity: "time", Value: "10:30"}
	text := "It can wait outside."
	s, _, err := Step(g, spec.State{}, spec.Start{Date: "2026-12-21"})
	if err != nil {
		t.Fatal(err)
	}
	var calls []string
	for _, e := range []spec.Event{
		sentence([]string{"book_visit"}, spec.ValueReading{Entity: "service", Value: "checkup"}, tuesday, time, spec.ValueReading{Entity: "person_name", Value: "Ana Diaz"}),
		spec.ToolResult{Call: "c1", Outcome: "open"}, sentence([]string{"move_visit"}, friday, time), sentence([]string{"cancel_visit"}), sentence([]string{"deny"}, tuesday),
		spec.ToolResult{Call: "c2", Outcome: "booked"}, spec.LiveDone{Text: &text},
		spec.ToolResult{Call: "c3", Outcome: "found", Fields: map[string]any{"current_day": "monday", "current_time": "09:00", "current_service": "checkup"}},
	} {
		next, effects, err := pureStep(t, g, s, e)
		if err != nil {
			t.Fatal(err)
		}
		s, calls = saveAndLoad(t, next), append(calls, callsIn(effects)...)
	}
	if want := "check_availability friday 10:30"; calls[len(calls)-1] != want {
		t.Errorf("sent %q, want %q at the end", calls, want)
	}
}
