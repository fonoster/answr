package core

import (
	"maps"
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

// canStart says that the first request can start. One said during a lookup that interrupted nothing doesn't wait for more
// than its call.
func (t *turn) canStart() bool {
	flow := t.state.Task.Flow
	return len(t.state.Requests) > 0 && (flow == "" || flow == t.freed && !t.hasTask())
}

func (t *turn) startRequest() error {
	q := t.state.Requests[0]
	t.state.Requests = slices.Delete(t.state.Requests, 0, 1)
	return t.begin(reading{Reading: spec.Reading{Values: q.Values}, flow: q.Flow, kept: true, at: q.At})
}

// toRequests gives the list of requests what a sentence that waited has for it, and leaves the rest of the sentence.
func (t *turn) toRequests(r *reading) bool {
	switch {
	case r.flow == "":
		i := t.requestFor(*r)
		if i < 0 {
			return false
		}
		t.addValues(i, *r)
	case !t.waitsForTask(r.flow) || r.has(stopTask):
		return false
	case r.has(deny):
		i := t.lastRequest(r.flow)
		if i < 0 || within(t.fitIn(r.flow, r.Values), t.fitIn(r.flow, t.state.Requests[i].Values)) {
			return false // "no, cancel my visit instead" doesn't wait
		}
		t.addValues(i, *r)
	case t.state.Pending == nil && t.state.Live == nil && !t.hasTask() && len(t.state.Requests) == 0:
		return false // it only comes out of the live model now, and has nothing to wait for
	default:
		t.addRequest(*r)
		t.moveLater(r.at)
	}
	r.Intents = slices.DeleteFunc(slices.Clone(r.Intents), func(i spec.IntentReading) bool { return !slices.Contains(r.answers, i.ID) })
	r.flow, r.Values = "", nil
	return true
}

// addRequest adds a request to the list where its sentence was said, unless it is there already. One with a value takes the
// place of one that had none.
func (t *turn) addRequest(r reading) {
	if t.sameRequest(r) >= 0 {
		return
	}
	bare := slices.IndexFunc(t.state.Requests, func(q spec.Request) bool {
		return q.Flow == r.flow && len(t.fitIn(q.Flow, q.Values)) == 0
	})
	if bare >= 0 {
		t.addValues(bare, r)
		t.state.Requests[bare].Own = len(t.state.Requests[bare].Values)
		return
	}
	i := slices.IndexFunc(t.state.Requests, func(q spec.Request) bool { return q.At > r.at })
	if i < 0 {
		i = len(t.state.Requests)
	}
	t.state.Requests = slices.Insert(t.state.Requests, i, spec.Request{Flow: r.flow, At: r.at})
	t.addValues(i, r)
	t.state.Requests[i].Own = len(r.Values)
}

func (t *turn) addValues(i int, r reading) {
	q := &t.state.Requests[i]
	q.Values = slices.Concat(q.Values, r.Values)
	for _, v := range r.Values {
		put(&q.Given, v.Entity, max(q.Given[v.Entity], r.at))
	}
}

// moveLater looks again at the sentences said after a request that only came out of the live model now. One that moves no
// longer counts as said about the task.
func (t *turn) moveLater(at int) {
	var kept []spec.Kept
	moved := map[int]bool{}
	for _, k := range t.state.Kept {
		if k.At > at && k.Given != nil {
			k.Given = maps.Clone(k.Given)
			maps.DeleteFunc(k.Given, func(_ string, at int) bool { return moved[at] })
		}
		r := t.read(k.Heard)
		r.at, r.given = k.At, k.Given
		if k.At > at && r.flow == "" && !r.has(offMap) && t.toRequests(&r) {
			moved[k.At] = true
			if len(r.answers) == 0 {
				continue
			}
			k.Heard.Reading = r.Reading
		}
		kept = append(kept, k)
	}
	t.state.Kept = kept
}

// requestFor finds the request that the values of a sentence without a flow are for, or -1 when they are for the active flow.
// What was said last wins: "no, Sam Lee" goes where the name before it went, since the last request was made.
func (t *turn) requestFor(r reading) int {
	if len(r.Values) == 0 || r.has(t.state.Task.Flow) || r.has(stopTask) {
		return -1
	}
	since := 0
	for _, q := range t.state.Requests {
		if q.At < r.at {
			since = max(since, q.At)
		}
	}
	if since == 0 {
		return -1
	}
	var got []int
	last := -1
	for i, q := range t.state.Requests {
		if q.At > r.at {
			continue
		}
		if slices.ContainsFunc(r.Values, func(v spec.ValueReading) bool { return q.Given[v.Entity] >= since }) {
			got = append(got, i)
		}
		if t.canUseAll(q.Flow, r.Values) {
			last = i
		}
	}
	taskGot := slices.ContainsFunc(r.Values, func(v spec.ValueReading) bool { return r.given[v.Entity] > since })
	switch {
	case taskGot || len(got) > 1:
		return -1
	case len(got) == 1 && t.canUseAll(t.state.Requests[got[0]].Flow, r.Values):
		return got[0]
	case len(got) == 1 || r.has(deny):
		return -1
	}
	return last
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

// takeRequest ends the wait of a request that starts now, and gives the sentence the values it had. The last ones said win.
func (t *turn) takeRequest(r *reading) {
	values := t.fitIn(r.flow, r.Values)
	i := t.sameRequest(*r)
	if i < 0 {
		i = slices.IndexFunc(t.state.Requests, func(q spec.Request) bool {
			return q.Flow == r.flow && !conflict(values, t.fitIn(q.Flow, q.Values))
		})
	}
	if i < 0 && r.has(deny) {
		i = t.lastRequest(r.flow)
	}
	if i < 0 {
		return
	}
	q := t.state.Requests[i]
	t.state.Requests = slices.Delete(t.state.Requests, i, i+1)
	if q.At > r.at {
		r.Values = slices.Concat(r.Values, q.Values)
	} else {
		r.Values = slices.Concat(q.Values, r.Values)
	}
}

// dropRequests drops the requests for a flow that has all their values.
func (t *turn) dropRequests(flow string, has []slotValue) {
	t.state.Requests = slices.DeleteFunc(t.state.Requests, func(q spec.Request) bool {
		return q.Flow == flow && within(t.fitIn(flow, q.Values), has)
	})
}

// sameRequest finds a request for the same flow that has all the values of this one, or -1. One that was made later may have
// been corrected since.
func (t *turn) sameRequest(r reading) int {
	values := t.fitIn(r.flow, r.Values)
	return slices.IndexFunc(t.state.Requests, func(q spec.Request) bool {
		return q.Flow == r.flow && (within(values, t.fitIn(q.Flow, q.Values)) || q.At > r.at && within(values, t.fitIn(q.Flow, q.Values[:q.Own])))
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

// conflict says that a slot has another value in the others.
func conflict(values, others []slotValue) bool {
	return slices.ContainsFunc(values, func(v slotValue) bool {
		return slices.ContainsFunc(others, func(o slotValue) bool { return o.slot == v.slot && o != v })
	})
}
