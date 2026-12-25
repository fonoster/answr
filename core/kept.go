package core

import (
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
		t.state.Kept = []spec.Kept{{Heard: spec.Heard{Text: r.text, Reading: stop}}}
	case r.has(stopTask):
		t.forgetCall()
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
	// No call is pending, so a request has nothing to wait for, and a stop is too late for what is finished. With a no, the
	// one starts now and the other does nothing. "Yes, and cancel the other one" waits: the yes needs the question first.
	starts := r.flow != "" && !r.has(affirm)
	if starts {
		r.Values = slices.Concat(t.takeRequest(r.flow), r.Values)
	}
	if starts && !t.canRun(spec.Kept{Heard: spec.Heard{Reading: r.Reading}}) || finished && r.has(stopTask) {
		r.Intents = append(without(r.Intents, stopTask), spec.IntentReading{ID: deny, Confidence: 1})
	}
	if err := t.heardMeanwhile(r); err != nil {
		return err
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
	if t.joinRequest(r) {
		return
	}
	if t.state.Pending != nil && t.changesCall(r) {
		t.state.Pending.Objected = true
	}
	if r.flow != "" { // the active flow's own intent says nothing next to it, and would once another flow is active
		r.Intents = without(r.Intents, t.state.Task.Flow)
	}
	t.state.Kept = append(t.state.Kept, spec.Kept{Heard: spec.Heard{Text: r.text, Reading: r.Reading}})
}

// joinRequest gives the values of a sentence to the last waiting request that collects them all: after "cancel my other
// visit", "it's for Leo Marsh" is about that one. "No, it's for Leo Marsh" corrects the active flow.
func (t *turn) joinRequest(r reading) bool {
	if len(r.Values) == 0 || !r.only(append(meaningless, inform)...) {
		return false
	}
	for i, k := range slices.Backward(t.state.Kept) {
		flow := t.read(k.Heard).flow
		if t.canRun(k) || slices.ContainsFunc(r.Values, func(v spec.ValueReading) bool { return !t.canUse(flow, v) }) {
			continue
		}
		t.state.Kept[i].Heard.Reading.Values = slices.Concat(k.Heard.Reading.Values, r.Values)
		return true
	}
	return false
}

// keepInPlace lets a request wait that only came out of the live model now. It goes where its sentence was said, so the
// values said after that can still join it.
func (t *turn) keepInPlace(k spec.Kept, place int) {
	k.Heard.Reading.Intents = without(k.Heard.Reading.Intents, t.state.Task.Flow)
	place = min(place, len(t.state.Kept))
	later := slices.Clone(t.state.Kept[place:])
	t.state.Kept = append(t.state.Kept[:place], k)
	for _, l := range later {
		if !t.joinRequest(t.read(l.Heard)) {
			t.state.Kept = append(t.state.Kept, l)
		}
	}
}

// runKept takes the sentences that waited, until one of them starts another call or goes to the live model.
func (t *turn) runKept() error {
	for t.state.Pending == nil && t.state.Live == nil {
		i := slices.IndexFunc(t.state.Kept, t.canRun)
		if i < 0 {
			return nil
		}
		k := t.state.Kept[i]
		r := t.read(k.Heard)
		t.state.Kept = slices.Delete(t.state.Kept, i, i+1)
		r.kept, r.corrects, r.over, r.place = true, r.has(deny), k.Over, i
		t.noteNo(r)
		left := without(r.Intents, append(meaningless, deny)...)
		stripped := len(left) < len(r.Intents)
		r.Intents = left
		if !stripped || !saysNothing(r.Reading) {
			if err := t.reply(r); err != nil {
				return err
			}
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
func (t *turn) canRun(k spec.Kept) bool {
	r := t.read(k.Heard)
	active, aside := t.state.Task.Flow, t.state.Aside
	freeLookup := t.isLookup(active) && (aside == nil || aside.Flow == r.flow)
	return active == "" || freeLookup || r.flow == "" || t.isLookup(r.flow) || r.has(deny) || r.has(stopTask)
}

// hold stops the walk before a write, so that what the caller said meanwhile runs first. No question is open then.
func (t *turn) hold() { t.wait(spec.Waiting{}) }

func (t *turn) isHeld() bool {
	return t.state.Task.Flow != "" && t.state.Task.Waiting.For == "" && t.state.Pending == nil && t.state.Live == nil && !t.state.Ended
}

// forgetRequests takes a flow out of the sentences that still wait, once it finished or was asked for again: asking for it,
// or to stop it, was about that.
func (t *turn) forgetRequests(flow string) {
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

// markOver notes in the sentences that still wait that a flow finished, or failed, after they were said.
func (t *turn) markOver(flow string) {
	t.forgetRequests(flow)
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

// forgetUnconfirmed drops the requests that wait and have no confirm before their write. The caller said "no" or "forget
// it", or something failed, and a write must not follow that by itself.
func (t *turn) forgetUnconfirmed() {
	if live := t.state.Live; live != nil {
		live.Place = len(slices.DeleteFunc(slices.Clone(t.state.Kept[:live.Place]), t.isUnconfirmed))
		if t.isUnconfirmed(live.Rest) {
			rest := &live.Rest.Heard
			rest.Reading.Intents = without(rest.Reading.Intents, t.read(*rest).flow)
			rest.Reading.Values = nil
		}
	}
	t.state.Kept = slices.DeleteFunc(t.state.Kept, t.isUnconfirmed)
}

func (t *turn) isUnconfirmed(k spec.Kept) bool {
	steps := t.graph.Flows[t.read(k.Heard).flow].Steps
	return slices.ContainsFunc(steps, func(s spec.Step) bool { return t.isWrite(s) && closestConfirm(steps, s) == "" })
}

// takeRequest ends the wait of a request that is made again, and returns the values it had.
func (t *turn) takeRequest(flow string) []spec.ValueReading {
	var values []spec.ValueReading
	for _, k := range t.state.Kept {
		if t.read(k.Heard).flow == flow {
			values = append(values, k.Heard.Reading.Values...)
		}
	}
	t.forgetRequests(flow)
	return values
}

// stopWaits says that the caller asked to stop while a write was pending.
func (t *turn) stopWaits() bool {
	return len(t.state.Kept) > 0 && reading{Reading: t.state.Kept[0].Heard.Reading}.has(stopTask)
}

func without(intents []spec.IntentReading, ids ...string) []spec.IntentReading {
	return slices.DeleteFunc(slices.Clone(intents), func(i spec.IntentReading) bool { return slices.Contains(ids, i.ID) })
}

// saysNothing says that a reading has no value, and no intent besides inform and these.
func saysNothing(r spec.Reading, ids ...string) bool {
	return len(r.Values) == 0 && len(without(r.Intents, append(ids, inform)...)) == 0
}
