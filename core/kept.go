package core

import (
	"maps"
	"slices"

	"github.com/fonoster/answr/spec"
)

// heardMeanwhile keeps a sentence until the pending call or the live model answers. Only goodbye doesn't wait, and stop_task
// when the call can be left behind: a write can't be taken back.
func (t *turn) heardMeanwhile(r reading) error {
	if t.state.Pending != nil && (r.has(deny) || r.has(stopTask)) {
		t.state.Pending.Objected = true
	}
	switch {
	case r.has(goodbye):
		t.beginReply(r)
		t.goodbye()
	case r.has(stopTask) && t.writePending():
		stop := r.Reading
		stop.Intents = slices.DeleteFunc(slices.Clone(r.Intents), func(i spec.IntentReading) bool {
			return i.ID != stopTask && i.ID != r.flow && !slices.Contains(r.answers, i.ID)
		})
		t.state.Kept = []spec.Kept{{Heard: spec.Heard{Text: r.text, Reading: stop}, At: r.at}}
	case r.has(stopTask):
		if !t.hasTask() {
			t.state.Requests = nil // they were asked for next to what the caller stops
		}
		forAside := slices.DeleteFunc(slices.Clone(t.state.Kept), t.canRun)
		t.forgetCall()
		if t.isAside(r.flow) {
			t.state.Kept = forAside // it goes on with what was said for it
		}
		t.startOver(offMap)
		t.beginReply(r)
		switch {
		case r.flow != "":
			return t.enter(r)
		case t.state.Task.Flow != "":
			t.stop()
		default:
			t.backToQuestion()
		}
	default:
		t.keepForLater(r)
	}
	return nil
}

// unheard takes a sentence that was said before the last reply was heard, as one said during a call. The open question then
// comes back in full. What the reply said about a finished task is said again first, or nobody would know it was done.
func (t *turn) unheard(r reading) error {
	last, answered := t.state.Reply, t.state.Answered
	t.state.Reply, t.state.Answered = nil, nil
	if t.isHeld() && len(r.Intents) > 0 && saysNothing(r.Reading, meaningless...) {
		t.puzzled = true // they haven't heard that we didn't understand, so the write stays held
		t.repeat(last, answered)
		return t.goAhead()
	}
	short := t.state.Task.Waiting.Again
	t.askInFull()
	finished := t.state.Task.Waiting.For == spec.WaitingCompleted
	if finished {
		for _, line := range last {
			t.effects = append(t.effects, line)
		}
	} else if n := len(last); n > 0 && last[n-1].Line == short.Line {
		last = append(slices.Clone(last[:n-1]), t.state.Task.Waiting.Again)
	}
	// No call is pending, so a request has nothing to wait for, and a stop is too late for what is finished.
	// "Yes, and cancel the other one" waits: the yes needs the question first.
	r.now = r.flow != "" && !r.has(affirm)
	tooLate := finished && r.has(stopTask)
	if tooLate {
		r.Intents = without(r.Intents, stopTask)
	}
	if !tooLate || !saysNothing(r.Reading) {
		if err := t.heardMeanwhile(r); err != nil {
			return err
		}
	}
	if err := t.goAhead(); err != nil {
		return err
	}
	if finished {
		t.state.Reply = slices.Concat(last, t.state.Reply)
		t.state.Answered = slices.Concat(answered, t.state.Answered)
	} else if len(t.effects) == 0 { // nobody may be left in silence
		t.repeat(last, answered)
	}
	return nil
}

// askInFull makes the open question, and that of a task set aside, come back as it was first asked. One that can't be said
// like that any more, since a value of it was cleared, keeps its `again`.
func (t *turn) askInFull() {
	inFull := func() {
		if waiting := &t.state.Task.Waiting; waiting.Line != "" {
			if full := t.render(waiting.Line); full.Text == waiting.Text {
				waiting.Again = full
			}
		}
	}
	inFull()
	if aside := t.state.Aside; aside != nil {
		t.state.Task, *aside = *aside, t.state.Task
		inFull()
		t.state.Task, *aside = *aside, t.state.Task
	}
}

func (t *turn) writePending() bool {
	return t.state.Pending != nil && t.isWrite(t.step(t.state.Pending.Step))
}

// changesCall says that the pending call would go out differently with the values of a sentence.
func (t *turn) changesCall(r reading) bool {
	r.Values = slices.DeleteFunc(slices.Clone(r.Values), func(v spec.ValueReading) bool { return r.flow != "" && t.canUse(r.flow, v) })
	return slices.ContainsFunc(t.fit(r), t.isNew)
}

// meaningless are the intents that can't be a reply to a question the caller hasn't heard, besides deny.
var meaningless = []string{affirm, thanks, repeat, greet}

// keepForLater keeps what a sentence has besides a yes or a thank-you: "yes, book it" has nothing else. A no is kept, in case
// a write comes next.
func (t *turn) keepForLater(r reading) {
	if t.state.Live != nil && r.has(deny) {
		t.state.Live.Denied = true
	}
	left := without(r.Intents, append(meaningless, deny)...)
	if len(left) < len(r.Intents) && saysNothing(spec.Reading{Intents: left, Values: r.Values}, t.state.Task.Flow) {
		if !r.has(deny) {
			return
		}
		r.Intents = []spec.IntentReading{{ID: deny, Confidence: 1}}
	}
	objects := t.state.Pending != nil && t.changesCall(r)
	r.given = t.givenSoFar()
	r.forTask = r.flow == "" && len(r.Values) > 0 && t.requestFor(r) < 0
	if r.has(offMap) {
		t.addKnown(&r)
	} else if t.toRequests(&r) {
		if r.flow == "" && len(r.answers) == 0 {
			return
		}
	}
	if objects && len(r.Values) > 0 {
		t.state.Pending.Objected = true
	}
	r.now = r.now || r.flow != "" && r.has(deny) && t.waitsForTask(r.flow)
	if r.flow != "" { // the active flow's own intent says nothing next to it, and would once another flow is active
		r.Intents = without(r.Intents, t.state.Task.Flow)
	}
	t.state.Kept = append(t.state.Kept, spec.Kept{Heard: spec.Heard{Text: r.text, Reading: r.Reading}, At: r.at, Given: r.given, Task: r.forTask, Now: r.now})
}

// givenSoFar is what the task got, and will get from the sentences that still wait.
func (t *turn) givenSoFar() map[string]int {
	given := maps.Clone(t.state.Task.Given)
	for _, k := range t.state.Kept {
		if t.read(k.Heard).flow != "" {
			continue
		}
		for _, v := range k.Heard.Reading.Values {
			if t.canUse(t.state.Task.Flow, v) || t.state.Aside != nil && t.canUse(t.state.Aside.Flow, v) {
				put(&given, v.Entity, k.At)
			}
		}
	}
	return given
}

// runKept takes one of the sentences that waited.
func (t *turn) runKept(i int) error {
	k := t.state.Kept[i]
	r := t.read(k.Heard)
	t.state.Kept = slices.Delete(t.state.Kept, i, i+1)
	r.kept, r.corrects, r.over, r.at = true, r.has(deny), k.Over, k.At
	r.given, r.forTask, r.now = k.Given, k.Task, k.Now
	if k.Now && !t.waitsForTask(r.flow) { // what they asked for has started since
		r.corrects, r.Intents = false, without(r.Intents, deny)
	}
	t.noteNo(r)
	left := without(r.Intents, append(meaningless, deny)...)
	stripped := len(left) < len(r.Intents)
	r.Intents = left
	if stripped && saysNothing(r.Reading) {
		return nil
	}
	return t.reply(r)
}

// canRun says that a kept sentence doesn't have to wait for the flow set aside.
func (t *turn) canRun(k spec.Kept) bool {
	r := t.read(k.Heard)
	return !r.only(inform, deny) || len(r.Values) == 0 || len(t.forAside(r)) < len(r.Values)
}

// forAside are the values of a sentence that the active lookup can't use, and the task it interrupted can.
func (t *turn) forAside(r reading) []spec.ValueReading {
	aside := t.state.Aside
	if aside == nil || r.flow != "" || r.has(stopTask) || r.has(goodbye) {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(r.Values), func(v spec.ValueReading) bool {
		return t.canUse(t.state.Task.Flow, v) || !t.canUse(aside.Flow, v)
	})
}

// keepForAside keeps the values for the task that a lookup interrupted until the lookup is over.
func (t *turn) keepForAside(r *reading) bool {
	forAside := t.forAside(*r)
	if len(forAside) == 0 {
		return false
	}
	values := spec.Reading{Intents: []spec.IntentReading{{ID: inform, Confidence: 1}}, Values: forAside, Complete: true}
	i := slices.IndexFunc(t.state.Kept, func(k spec.Kept) bool { return k.At > r.at })
	if i < 0 {
		i = len(t.state.Kept)
	}
	t.state.Kept = slices.Insert(t.state.Kept, i, spec.Kept{Heard: spec.Heard{Text: r.text, Reading: values}, At: r.at})
	r.Values = slices.DeleteFunc(slices.Clone(r.Values), func(v spec.ValueReading) bool { return !t.canUse(t.state.Task.Flow, v) })
	return true
}

// renew replaces a name that outlived its task with one said since.
func (t *turn) renew(values []spec.ValueReading) {
	for _, v := range values {
		for slot := range t.lasting(t.state.Task.Slots) {
			if v.Problem == nil && v.Entity == t.graph.Slots[slot].Entity && (v.Slot == nil || *v.Slot == slot) {
				t.state.Task.Slots[slot] = v.Value
			}
		}
	}
}

// forgetOlder takes the values for a slot out of the sentences that wait and were said before the caller accepted another.
func (t *turn) forgetOlder(slot string, accepted int) {
	for i, k := range t.state.Kept {
		if k.At >= accepted || t.read(k.Heard).flow != "" {
			continue
		}
		t.state.Kept[i].Heard.Reading.Values = slices.DeleteFunc(slices.Clone(k.Heard.Reading.Values), func(v spec.ValueReading) bool {
			return v.Entity == t.graph.Slots[slot].Entity && (v.Slot == nil || *v.Slot == slot)
		})
	}
	t.state.Kept = slices.DeleteFunc(t.state.Kept, func(k spec.Kept) bool { return saysNothing(k.Heard.Reading) })
}

// forgetAside drops the task a lookup interrupted. A name that was given for it still outlives it.
func (t *turn) forgetAside() {
	aside := t.state.Aside
	if aside == nil {
		return
	}
	t.state.Kept = slices.DeleteFunc(t.state.Kept, func(k spec.Kept) bool {
		if t.canRun(k) {
			return false
		}
		for _, v := range t.fitIn(aside.Flow, k.Heard.Reading.Values) {
			if v.problem == "" && t.isLasting(v.slot) {
				put(&t.state.Task.Slots, v.slot, v.value)
			}
		}
		return true
	})
	t.state.Aside = nil
}

// hold stops the walk, so that what the caller said meanwhile runs first. No question is open then.
func (t *turn) hold() {
	before := t.state.Task.Before
	t.wait(spec.Waiting{})
	t.state.Task.Before = before
}

func (t *turn) isHeld() bool {
	return t.state.Task.Flow != "" && t.state.Task.Waiting.For == "" && t.state.Pending == nil && t.state.Live == nil && !t.state.Ended
}

// forgetFlow takes a flow that is over out of the sentences that still wait: asking for it, or to stop it, was about that.
func (t *turn) forgetFlow(flow string) {
	var kept []spec.Kept
	for _, k := range t.state.Kept {
		before := len(k.Heard.Reading.Intents)
		k.Heard.Reading = t.withoutOver(k.Heard, flow)
		if len(k.Heard.Reading.Intents) == before || !saysNothing(k.Heard.Reading, meaningless...) {
			kept = append(kept, k)
		}
	}
	t.state.Kept = kept
}

// markOver notes that the active flow finished, or failed: the same request no longer waits, and the sentences that still do
// were said before it.
func (t *turn) markOver(flow string) {
	t.dropRequests(flow, t.known())
	t.forgetFlow(flow)
	for i, k := range t.state.Kept {
		t.state.Kept[i].Over = append(slices.Clone(k.Over), flow)
	}
}

// withoutOver takes flows that are over out of a sentence that was said before that, with the values for them.
func (t *turn) withoutOver(h spec.Heard, over ...string) spec.Reading {
	r := h.Reading
	r.Intents = without(r.Intents, append(over, stopTask)...)
	if len(r.Intents) < len(h.Reading.Intents) && t.read(spec.Heard{Reading: r}).flow == "" {
		r.Values = nil
	}
	return r
}

// forgetUnconfirmed drops the requests that wait and have no confirm before their write, with what was said for them. The
// caller said "no" or "forget it", or something failed, and a write must not follow that by itself. Only the one that the
// caller names with it stays: "forget it, just cancel that visit".
func (t *turn) forgetUnconfirmed(r *reading) {
	t.gather(func(flow string) bool {
		return t.isUnconfirmed(flow) || r != nil && flow == r.flow && t.waitsForTask(flow)
	})
	if r != nil && r.flow != "" {
		t.takeRequest(r)
	}
	t.state.Requests = slices.DeleteFunc(t.state.Requests, func(q spec.Request) bool {
		if !t.isUnconfirmed(q.Flow) {
			return false
		}
		t.state.Kept = slices.DeleteFunc(t.state.Kept, func(k spec.Kept) bool { return askedIn(q, k.At) })
		return true
	})
}

// gather moves the requests that still wait inside a sentence to the list, where the values said for them later are.
func (t *turn) gather(picks func(flow string) bool) {
	var waits []reading
	move := func(k *spec.Kept) bool {
		r := t.read(k.Heard)
		if r.flow == "" || !picks(r.flow) {
			return false
		}
		r.at, r.given = k.At, k.Given
		waits = append(waits, r)
		k.Heard.Reading.Intents, k.Heard.Reading.Values = without(r.Intents, r.flow), nil
		return true
	}
	if t.state.Live != nil {
		move(&t.state.Live.Rest)
	}
	t.state.Kept = slices.DeleteFunc(t.state.Kept, func(k spec.Kept) bool { return move(&k) })
	for _, r := range waits {
		t.addRequest(r)
	}
}

func (t *turn) isUnconfirmed(flow string) bool {
	steps := t.graph.Flows[flow].Steps
	return slices.ContainsFunc(steps, func(s spec.Step) bool { return t.isWrite(s) && closestConfirm(steps, s) == "" })
}

func without(intents []spec.IntentReading, ids ...string) []spec.IntentReading {
	return slices.DeleteFunc(slices.Clone(intents), func(i spec.IntentReading) bool { return slices.Contains(ids, i.ID) })
}

// saysNothing says that a reading has no value, and no intent besides inform and these.
func saysNothing(r spec.Reading, ids ...string) bool {
	return len(r.Values) == 0 && len(without(r.Intents, append(ids, inform)...)) == 0
}
