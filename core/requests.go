package core

import (
	"cmp"
	"slices"

	"github.com/fonoster/answr/spec"
)

// hasTask says that a request has something to wait for. A lookup has nothing to lose, unless it interrupted a task.
func (t *turn) hasTask() bool {
	flow := t.state.Task.Flow
	return flow != "" && (!t.isLookup(flow) || t.state.Aside != nil)
}

// waitsForTask says that a flow can't just run in the middle of the task: it is neither a lookup nor that task.
func (t *turn) waitsForTask(flow string) bool { return !t.isLookup(flow) && !t.isAside(flow) }

// waitsBehind says that a request from before a sentence waits for the lookup it asks for. A name for that lookup isn't for it.
func (t *turn) waitsBehind(r reading) bool {
	return t.asksLookup(r) && slices.ContainsFunc(t.state.Requests, func(q spec.Request) bool { return q.At < r.at })
}

// nextRequest finds the request that can start, or -1: one that doesn't wait, else the first once no task is open. One said
// during a lookup that interrupted nothing doesn't wait for more than its call. A lookup that has made no call
// yet comes first, unless they asked for the request in place of its question.
func (t *turn) nextRequest() int {
	flow := t.state.Task.Flow
	replaces := func(q spec.Request) bool { return askedIn(q, t.replied) }
	if step, _ := t.next(); len(t.state.Requests) == 0 ||
		flow != "" && t.isLookup(flow) && step.Collect != "" && !slices.ContainsFunc(t.state.Requests, replaces) {
		return -1
	}
	next := slices.IndexFunc(t.state.Requests, func(q spec.Request) bool { return q.Now > 0 })
	if next < 0 && (flow == "" || flow == t.freed && !t.hasTask()) {
		return 0
	}
	return next
}

// startRequest makes a request the task. A name of its own isn't passed on to those that waited with it.
func (t *turn) startRequest(i int, r reading) error {
	q := t.state.Requests[i]
	t.state.Requests = slices.Delete(t.state.Requests, i, i+1)
	r.flow, r.Values = q.Flow, q.Values
	for j := range t.state.Requests {
		t.state.Requests[j].Now = 0 // they didn't wait for the task before it, and wait for this one
	}
	if t.needsAnswer() || t.asks != nil && t.staysAsked(t.asks.Asks) { // it waits for the answer, as it does when it is said after the question
		r.Intents = []spec.IntentReading{{ID: q.Flow, Confidence: 1}}
		t.holdBack(r, cmp.Or(t.held, t.state.Task.Waiting.Held), q.Now > 0)
		if t.settled = false; t.owed == nil {
			t.owed = t.backToQuestion
		}
		return nil
	}
	if r.kept {
		t.state.Task.Own = nil // that was said since, for a lookup
	}
	var own []string
	for slot, heard := range t.state.Owned {
		if q.At <= heard {
			delete(t.state.Task.Slots, slot)
			own = append(own, slot)
		}
	}
	for _, v := range t.fitIn(q.Flow, q.Values) {
		put(&t.state.Owned, v.slot, t.state.Heard)
		if known, ok := t.state.Known[v.slot]; ok && known != v.value && r.kept {
			own = append(own, v.slot)
		}
	}
	return t.begin(r, own...)
}

// toRequests gives the list of requests what a sentence has for it, and leaves the rest of the sentence. With now, or a no
// or a stop, the request doesn't wait.
func (t *turn) toRequests(r *reading, now bool) bool {
	task := t.state.Task.Flow
	if t.state.Aside != nil {
		task = t.state.Aside.Flow
	}
	if (r.flow == "" || r.flow == task) && r.has(task) && !t.isLookup(task) && t.isTakenBack(r.at) {
		r.flow = task // the task they had isn't there any more, so this is another
	} else if r.flow != "" && !t.waitsForTask(r.flow) {
		return false
	}
	switch {
	case r.flow == "":
		i := t.requestFor(*r)
		if i < 0 {
			return false
		}
		t.addValues(i, *r)
	case !now && t.state.Pending == nil && t.state.Live == nil && !t.hasTask() && len(t.state.Requests) == 0:
		return false // it only comes out of the live model now, and has nothing to wait for
	default:
		insists := !r.has(offMap) && (r.has(deny) || r.has(stopTask)) || r.corrects
		if insists && (t.lastRequest(r.flow) < 0 || t.sameRequest(*r) >= 0) {
			now = true // "no, cancel my visit instead". With another name it corrects the one that waits
		}
		i := t.addRequest(*r)
		if now {
			t.dontWait(i, r.at)
		}
	}
	r.Intents = slices.DeleteFunc(slices.Clone(r.Intents), func(i spec.IntentReading) bool {
		stays := i.ID == offMap || i.ID == deny && r.flow == "" // the no can be about the task, wherever its values go
		return !slices.Contains(r.answers, i.ID) && !stays && !(r.has(offMap) && i.ID == deny)
	})
	r.flow, r.Values = "", nil
	return true
}

// dontWait makes a request start as soon as no sentence waits, in place of the task.
func (t *turn) dontWait(i, at int) {
	if t.state.Requests[i].Now == 0 {
		t.state.Requests[i].Now = at
		t.moveLater(at) // "book" after it isn't about the task any more
	}
}

// isTakenBack says that the caller gave the task up before a sentence, for a request that starts as soon as it can.
func (t *turn) isTakenBack(at int) bool {
	return slices.ContainsFunc(t.state.Requests, func(q spec.Request) bool { return q.Now > 0 && q.Now < at })
}

// addRequest puts the request of a sentence in the list, where the sentence was said, and returns its index. The values said
// for it since go with it. A flow is there twice only when a slot has another value, and with a no that corrects the last one.
func (t *turn) addRequest(r reading) int {
	if r.has(offMap) {
		r.Values = slices.DeleteFunc(slices.Clone(r.Values), func(v spec.ValueReading) bool {
			return v.Problem != nil && *v.Problem == spec.ProblemInvalid
		})
	}
	i := slices.IndexFunc(t.state.Requests, func(q spec.Request) bool { return q.Flow == r.flow && askedIn(q, r.at) })
	if i < 0 && r.has(deny) && !r.has(offMap) && t.requestThat(r, agree) < 0 {
		i = t.lastRequest(r.flow)
	}
	if i >= 0 {
		t.addValues(i, r)
		return i
	}
	i = slices.IndexFunc(t.state.Requests, func(q spec.Request) bool { return q.At >= r.at })
	if i < 0 {
		i = len(t.state.Requests)
	}
	t.state.Requests = slices.Insert(t.state.Requests, i, spec.Request{Flow: r.flow, At: r.at})
	t.addValues(i, r)
	t.state.Requests[i].Own = len(r.Values)
	t.join(i)
	t.moveLater(r.at)
	return slices.IndexFunc(t.state.Requests, func(q spec.Request) bool { return q.Flow == r.flow && askedIn(q, r.at) })
}

// join adds a request to one from before it, when they didn't differ yet at the time it was made.
func (t *turn) join(j int) {
	mine := t.state.Requests[j]
	i := slices.IndexFunc(t.state.Requests[:j], func(q spec.Request) bool {
		return q.Flow == mine.Flow && agree(t.fitIn(q.Flow, q.Values), t.fitIn(q.Flow, mine.Values[:mine.Own]))
	})
	if i < 0 {
		return
	}
	first, again := &t.state.Requests[i], mine
	first.Own = len(first.Values) + again.Own
	first.Values = slices.Concat(first.Values, again.Values)
	for entity, at := range again.Given {
		put(&first.Given, entity, max(first.Given[entity], at))
	}
	first.Again = append(slices.Concat(first.Again, again.Again), again.At)
	first.Now = max(first.Now, again.Now)
	t.state.Requests = slices.Delete(t.state.Requests, j, j+1)
}

// addValues gives a request more values. The last ones said win, also over some that come out of the live model later.
func (t *turn) addValues(i int, r reading) {
	q := &t.state.Requests[i]
	if slices.ContainsFunc(r.Values, func(v spec.ValueReading) bool { return q.Given[v.Entity] > r.at }) {
		q.Values, q.Own = slices.Concat(r.Values, q.Values), q.Own+len(r.Values)
	} else {
		q.Values = slices.Concat(q.Values, r.Values)
	}
	for _, v := range r.Values {
		put(&q.Given, v.Entity, max(q.Given[v.Entity], r.at))
	}
	if !askedIn(*q, r.at) && r.flow != "" {
		q.Again = append(slices.Clone(q.Again), r.at)
	}
}

// askedIn says that a sentence asked for a request, by its number.
func askedIn(q spec.Request, at int) bool { return q.At == at || slices.Contains(q.Again, at) }

// askedSince says that a sentence, or a later one, asked for a request.
func askedSince(q spec.Request, at int) bool {
	return slices.Max(append([]int{q.At}, q.Again...)) >= at
}

// requestFor finds the request that the values of a sentence without a flow are for, or -1 when they are for the active flow.
// What was said last wins: "no, Sam Lee" goes where the name before it went, since the last request was made.
func (t *turn) requestFor(r reading) int {
	if len(r.Values) == 0 || r.has(t.state.Task.Flow) || r.has(stopTask) {
		return -1
	}
	since, last := 0, -1
	for i, q := range t.state.Requests {
		if askedIn(q, r.at) && t.canUseAll(q.Flow, r.Values) {
			return i // the live model found them in the same sentence
		}
		if q.At < r.at {
			since = max(since, q.At)
			if t.canUseAll(q.Flow, r.Values) {
				last = i
			}
		}
	}
	if since == 0 {
		return -1
	}
	got := -1
	for _, v := range r.Values {
		i, at := t.lastWith(v.Entity, since, r.at)
		if r.given[v.Entity] > at || i >= 0 && got >= 0 && i != got {
			return -1
		}
		got = max(got, i)
	}
	switch {
	case got >= 0 && t.canUseAll(t.state.Requests[got].Flow, r.Values):
		return got
	case got >= 0 || r.has(deny) && !t.isTakenBack(r.at) && t.canUseAll(t.state.Task.Flow, r.Values):
		return -1
	}
	return last
}

// lastWith finds the request, made before a sentence, that got a value of an entity last, and when. Without one it is -1.
func (t *turn) lastWith(entity string, since, before int) (last, at int) {
	last, at = -1, since
	for i, q := range t.state.Requests {
		if q.At <= before && q.Given[entity] >= at {
			last, at = i, q.Given[entity]
		}
	}
	return last, at
}

func (t *turn) canUseAll(flow string, values []spec.ValueReading) bool {
	return !slices.ContainsFunc(values, func(v spec.ValueReading) bool { return !t.canUse(flow, v) })
}

// waitsAgain says that a flow which already waits is asked for again at an open question, and that it goes on waiting.
func (t *turn) waitsAgain(r reading) bool {
	return r.flow != "" && t.hasTask() && t.waitsForTask(r.flow) && t.lastRequest(r.flow) >= 0 && !t.insists(r)
}

// insists says that the caller won't wait: they said no or stop, they answer "what would you like to change?", or they ask
// for the same again after the question already came back for it.
func (t *turn) insists(r reading) bool {
	question := t.state.Task.Waiting
	if r.has(deny) || r.has(stopTask) || question.For == spec.WaitingChange {
		return true
	}
	i := t.sameRequest(r)
	if i < 0 {
		return false
	}
	behind := t.state.Requests[i].Behind
	return behind != nil && sameQuestion(*behind, question)
}

// noteQuestion notes that the open question comes back in place of a request.
func (t *turn) noteQuestion(r reading) {
	question := t.state.Task.Waiting
	if i := t.sameRequest(r); i >= 0 && question.For != "" {
		t.state.Requests[i].Behind = &question
	}
}

// dropRequests drops the requests for a flow that has all their values.
func (t *turn) dropRequests(flow string, has []slotValue) {
	t.state.Requests = slices.DeleteFunc(t.state.Requests, func(q spec.Request) bool {
		return q.Flow == flow && within(t.fitIn(flow, q.Values), has)
	})
}

// forgetUnconfirmed takes back the requests that have no confirm before their write, with what was said for them. The caller
// said "no" or "forget it", and a write must not follow that by itself. It is the same when the task fails, with at 0. What
// they asked for in that sentence, or after it, stays: "forget it, just cancel that visit".
func (t *turn) forgetUnconfirmed(at int) {
	t.state.Requests = slices.DeleteFunc(t.state.Requests, func(q spec.Request) bool {
		if !t.isUnconfirmed(q.Flow) || at > 0 && askedSince(q, at) || at == 0 && q.Now > 0 {
			return false
		}
		t.state.Kept = slices.DeleteFunc(t.state.Kept, func(k spec.Kept) bool { return askedIn(q, k.At) })
		return true
	})
}

// sameRequest finds a request for the same flow that already has all the values of this one, or -1.
func (t *turn) sameRequest(r reading) int { return t.requestThat(r, within) }

// requestThat finds the first request for the same flow whose values fit with those of this one, or -1.
func (t *turn) requestThat(r reading, fit func(values, others []slotValue) bool) int {
	values := t.fitIn(r.flow, r.Values)
	return slices.IndexFunc(t.state.Requests, func(q spec.Request) bool {
		return q.Flow == r.flow && fit(values, t.fitIn(q.Flow, q.Values))
	})
}

func (t *turn) lastRequest(flow string) int {
	for i, q := range slices.Backward(t.state.Requests) {
		if q.Flow == flow {
			return i
		}
	}
	return -1
}

// fitIn gives values the slots they would have in a flow that starts with them. A partial one counts as none.
func (t *turn) fitIn(flow string, values []spec.ValueReading) []slotValue {
	alone := turn{graph: t.graph, state: spec.State{Task: spec.Task{Flow: flow}}}
	fitted := alone.fit(reading{Reading: spec.Reading{Values: values}})
	return slices.DeleteFunc(fitted, func(v slotValue) bool { return v.problem == spec.ProblemPartial })
}

// known are the values of the active flow.
func (t *turn) known() []slotValue {
	var known []slotValue
	for slot, value := range t.state.Task.Slots {
		known = append(known, slotValue{slot: slot, value: value})
	}
	return known
}

// within says that every one of these values is among the others.
func within(values, others []slotValue) bool {
	return !slices.ContainsFunc(values, func(v slotValue) bool { return !slices.Contains(others, v) })
}

// agree says that no slot has another value in the others.
func agree(values, others []slotValue) bool {
	return !slices.ContainsFunc(values, func(v slotValue) bool {
		return slices.ContainsFunc(others, func(o slotValue) bool { return o.slot == v.slot && o != v })
	})
}
