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
	left := without(r.Intents, affirm, deny, thanks)
	if len(left) < len(r.Intents) && saysNothing(spec.Reading{Intents: left, Values: r.Values}, t.state.Task.Flow) {
		return
	}
	if !t.joinRequest(r) {
		t.state.Kept = append(t.state.Kept, spec.Heard{Reading: r.Reading})
	}
}

// joinRequest gives the values of a sentence to the last waiting request that collects them all: after "cancel my other
// visit", "it's for Leo Marsh" is about that one. "No, it's for Leo Marsh" corrects the active flow.
func (t *turn) joinRequest(r reading) bool {
	if len(r.Values) == 0 || !r.only(inform, affirm, thanks) {
		return false
	}
	for i, h := range slices.Backward(t.state.Kept) {
		flow := t.read(h.Reading).flow
		if t.canRun(h) || slices.ContainsFunc(r.Values, func(v spec.ValueReading) bool { return !t.canUse(flow, v) }) {
			continue
		}
		t.state.Kept[i].Reading.Values = slices.Concat(h.Reading.Values, r.Values)
		return true
	}
	return false
}

// runKept takes the sentences that waited, until one of them starts another call.
func (t *turn) runKept() error {
	for t.state.Pending == nil {
		i := slices.IndexFunc(t.state.Kept, t.canRun)
		if i < 0 {
			return nil
		}
		r := t.read(t.state.Kept[i].Reading)
		t.state.Kept = slices.Delete(t.state.Kept, i, i+1)
		r.kept, r.corrects = true, r.has(deny)
		r.Intents = without(r.Intents, affirm, deny, thanks)
		if err := t.reply(r); err != nil {
			return err
		}
		if t.isHeld() {
			if err := t.walk(); err != nil {
				return err
			}
		}
	}
	return nil
}

// canRun says that a kept sentence doesn't have to wait for the active flow. "Cancel my other visit" does, and "no, cancel
// my visit instead" doesn't. A lookup has nothing to lose, unless it interrupted another task.
func (t *turn) canRun(h spec.Heard) bool {
	r := t.read(h.Reading)
	active, aside := t.state.Task.Flow, t.state.Aside
	freeLookup := t.isLookup(active) && (aside == nil || aside.Flow == r.flow)
	return active == "" || freeLookup || r.flow == "" || t.isLookup(r.flow) || r.has(deny) || r.has(stopTask)
}

// hold stops the walk before a write, so that what the caller said meanwhile runs first. No question is open then.
func (t *turn) hold() { t.wait(spec.Waiting{}) }

func (t *turn) isHeld() bool {
	return t.state.Task.Flow != "" && t.state.Task.Waiting.For == "" && t.state.Pending == nil && !t.state.Ended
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
		if !saysNothing(h.Reading, affirm, deny, thanks) {
			kept = append(kept, h)
		}
	}
	t.state.Kept = kept
}

// takeRequest ends the wait of a request that is made again, and returns the values it had.
func (t *turn) takeRequest(flow string) []spec.ValueReading {
	var values []spec.ValueReading
	for _, h := range t.state.Kept {
		if t.read(h.Reading).flow == flow {
			values = append(values, h.Reading.Values...)
		}
	}
	t.forgetRequests(flow)
	return values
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
