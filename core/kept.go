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
		t.state.Kept = nil
		if r.flow != "" && t.toRequests(&r, true) && saysNothing(r.Reading) {
			return nil
		}
		r.Intents = slices.DeleteFunc(slices.Clone(r.Intents), func(i spec.IntentReading) bool {
			return i.ID != stopTask && i.ID != r.flow && !slices.Contains(r.answers, i.ID)
		})
		t.state.Kept = []spec.Kept{{Heard: spec.Heard{Text: r.text, Reading: r.Reading}, At: r.at}}
	case r.has(stopTask):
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
		case t.state.Task.Flow != "", t.state.Task.Waiting.Stays:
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
	repeated := t.forgetRepeated(&r)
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
	} else if n := len(last); n > 0 && short.Line != "" && last[n-1].Line == short.Line {
		last = append(slices.Clone(last[:n-1]), t.state.Task.Waiting.Again)
	}
	// No call is pending, so a request has nothing to wait for, and a stop is too late for what is finished.
	// "Yes, and cancel the other one" waits: the yes needs the question first.
	handled := repeated
	if t.mustAnswer() && !repeated && !r.has(affirm) && (r.flow != "" || len(r.Values) > 0 && !r.has(stopTask)) {
		r, handled = t.holdBack(r), true
		r.Intents = without(r.Intents, stopTask) // it was about what waited, and they haven't heard the question
		t.settled, t.owed = false, t.backToQuestion
	} else if r.flow != "" && !r.has(affirm) {
		handled = handled || t.toRequests(&r, true)
	}
	if finished && r.has(stopTask) {
		r.Intents, handled = without(r.Intents, stopTask), true
	}
	if !handled || !saysNothing(r.Reading) {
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
	own := t.state.Task.Flow
	if t.isTakenBack(r.at) {
		own = "" // so it is asked for again
	}
	if len(left) < len(r.Intents) && saysNothing(spec.Reading{Intents: left, Values: r.Values}, own) {
		if !r.has(deny) {
			return
		}
		r.Intents = []spec.IntentReading{{ID: deny, Confidence: 1}}
	}
	objects := t.state.Pending != nil && t.changesCall(r)
	r.given = t.givenSoFar()
	r.forTask = r.flow == "" && len(r.Values) > 0 && t.requestFor(r) < 0
	if (!r.has(offMap) || r.flow != "") && t.toRequests(&r, false) && saysNothing(r.Reading) {
		return
	}
	if objects && len(r.Values) > 0 {
		t.state.Pending.Objected = true
	}
	if r.flow != "" { // the active flow's own intent says nothing next to it, and would once another flow is active
		r.Intents = without(r.Intents, t.state.Task.Flow)
	}
	t.state.Kept = append(t.state.Kept, spec.Kept{Heard: spec.Heard{Text: r.text, Reading: r.Reading}, At: r.at, During: t.state.Task.Flow, Given: r.given, Task: r.forTask})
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
	r.given, r.forTask, r.during, r.goesOn = k.Given, k.Task, k.During, k.Part
	r = t.aboutOver(r)
	t.noteNo(r)
	if r.flow != "" || r.has(t.state.Task.Flow) {
		t.replied = 0 // they asked for a lookup since
	}
	left := without(r.Intents, append(meaningless, deny)...)
	r.Intents = left
	if saysNothing(r.Reading) {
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
	if r.has(t.state.Task.Flow) {
		t.state.Aside.Unclear = r.at
	}
	i := slices.IndexFunc(t.state.Kept, func(k spec.Kept) bool { return k.At > r.at })
	if i < 0 {
		i = len(t.state.Kept)
	}
	t.state.Kept = slices.Insert(t.state.Kept, i, spec.Kept{Heard: spec.Heard{Text: r.text, Reading: values}, At: r.at})
	r.Values = slices.DeleteFunc(slices.Clone(r.Values), func(v spec.ValueReading) bool { return !t.canUse(t.state.Task.Flow, v) })
	return true
}

// renew replaces a name that outlived its task with one said since, or forgets it when they only say that it is for
// somebody else. What is kept for the call by its graph is for learn.
func (t *turn) renew(values []spec.ValueReading) {
	for _, v := range values {
		for slot := range t.lasting(t.state.Task.Slots) {
			switch {
			case t.isForCall(slot) || t.graph.Slots[slot].FilledBy == spec.FilledByContext || v.Entity != t.graph.Slots[slot].Entity || v.Slot != nil && *v.Slot != slot:
			case v.Problem == nil:
				t.state.Task.Slots[slot] = v.Value
			case v.Value == nil:
				delete(t.state.Task.Slots, slot)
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
				if t.isForCall(v.slot) && !aside.Own[v.slot] {
					put(&t.state.Known, v.slot, v.value)
				}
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

// withoutOver takes flows that are over out of a sentence that was said before that, with the values for them.
func (t *turn) withoutOver(h spec.Heard, over ...string) spec.Reading {
	r := h.Reading
	r.Intents = without(r.Intents, append(over, stopTask)...)
	if len(r.Intents) < len(h.Reading.Intents) && t.read(spec.Heard{Reading: r}).flow == "" {
		r.Values = nil
	}
	return r
}

func without(intents []spec.IntentReading, ids ...string) []spec.IntentReading {
	return slices.DeleteFunc(slices.Clone(intents), func(i spec.IntentReading) bool { return slices.Contains(ids, i.ID) })
}

// moveLater goes through what was said after a request that is only known now, in the order it was said. A sentence can be for
// that request, and no longer counts as said about the task then. A later request can be the same one.
func (t *turn) moveLater(at int) {
	for at++; at <= t.state.Heard; at++ {
		if j := slices.IndexFunc(t.state.Requests, func(q spec.Request) bool { return q.At == at }); j >= 0 {
			t.join(j)
		}
		i := slices.IndexFunc(t.state.Kept, func(k spec.Kept) bool { return k.At == at })
		if i < 0 {
			continue
		}
		k := t.state.Kept[i]
		r := t.read(k.Heard)
		r.at, r.given = k.At, k.Given
		if slices.ContainsFunc(k.Over, func(o spec.Over) bool { return r.has(o.Flow) }) {
			continue // a request for what was just done
		}
		if r.has(offMap) || !t.toRequests(&r, false) {
			continue
		}
		for j, later := range t.state.Kept {
			t.state.Kept[j].Given = maps.Clone(later.Given)
			maps.DeleteFunc(t.state.Kept[j].Given, func(_ string, given int) bool { return given == at })
		}
		i = slices.IndexFunc(t.state.Kept, func(k spec.Kept) bool { return k.At == at })
		if t.state.Kept[i].Heard.Reading = r.Reading; len(r.answers) == 0 {
			t.state.Kept = slices.Delete(t.state.Kept, i, i+1)
		}
	}
}

// saysNothing says that a reading has no value, and no intent besides inform and these.
func saysNothing(r spec.Reading, ids ...string) bool {
	return len(r.Values) == 0 && len(without(r.Intents, append(ids, inform)...)) == 0
}
