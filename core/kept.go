package core

import (
	"slices"

	"github.com/fonoster/answr/spec"
)

// heardDuringCall keeps a sentence until the result comes. Only goodbye doesn't wait, and stop_task when the call can be
// left behind: a write can't be taken back.
func (t *turn) heardDuringCall(r reading) error {
	switch {
	case r.has(goodbye):
		t.beginReply(r)
		t.goodbye()
	case r.has(stopTask) && t.writePending():
		stop := r.Reading
		stop.Intents = slices.DeleteFunc(slices.Clone(r.Intents), func(i spec.IntentReading) bool {
			return i.ID != stopTask && i.ID != r.flow && !slices.Contains(r.answers, i.ID)
		})
		t.state.Kept = []spec.Heard{{Reading: stop}}
	case r.has(stopTask):
		t.forgetCall()
		t.beginReply(r)
		if r.flow != "" {
			return t.enter(r)
		}
		t.stop()
	default:
		t.keepForLater(r)
	}
	return nil
}

func (t *turn) writePending() bool { return t.isWrite(t.step(t.state.Pending.Step)) }

// keepForLater keeps what a sentence has besides a yes, a no or a thank-you. Those can't be a reply to a question the
// caller hasn't heard, and "yes, book it" has nothing else.
func (t *turn) keepForLater(r reading) {
	left := r.Reading
	left.Intents = without(r.Intents, affirm, deny, thanks)
	if len(left.Intents) < len(r.Intents) && saysNothing(left, t.state.Task.Flow) {
		return
	}
	t.state.Kept = append(t.state.Kept, spec.Heard{Reading: left})
}

// forgetRequests takes a finished flow out of the sentences that still wait: asking for it again, or to stop it, was about
// what was just done.
func (t *turn) forgetRequests(flow string) {
	var kept []spec.Heard
	for _, h := range t.state.Kept {
		before := h.Reading.Intents
		h.Reading.Intents = without(before, flow, stopTask)
		if len(h.Reading.Intents) < len(before) && t.read(h.Reading).flow == "" {
			h.Reading.Values = nil
		}
		if !saysNothing(h.Reading) {
			kept = append(kept, h)
		}
	}
	t.state.Kept = kept
}

// stopWaits says that the caller asked to stop while a write was pending.
func (t *turn) stopWaits() bool {
	return len(t.state.Kept) > 0 && reading{Reading: t.state.Kept[0].Reading}.has(stopTask)
}

func without(intents []spec.IntentReading, ids ...string) []spec.IntentReading {
	return slices.DeleteFunc(slices.Clone(intents), func(i spec.IntentReading) bool { return slices.Contains(ids, i.ID) })
}

// saysNothing says that a reading has no value, and no intent besides inform and these.
func saysNothing(r spec.Reading, ids ...string) bool {
	return len(r.Values) == 0 && len(without(r.Intents, append(ids, inform)...)) == 0
}
