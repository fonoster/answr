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
	case !t.waitsForTask(r.flow) || r.has(stopTask) || r.now:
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
	}
	r.Intents = slices.DeleteFunc(slices.Clone(r.Intents), func(i spec.IntentReading) bool { return !slices.Contains(r.answers, i.ID) })
	r.flow, r.Values = "", nil
	return true
}

// addRequest adds a request to the list where its sentence was said, with the values said for it since.
func (t *turn) addRequest(r reading) {
	i := slices.IndexFunc(t.state.Requests, func(q spec.Request) bool { return q.At > r.at })
	if i < 0 {
		i = len(t.state.Requests)
	}
	t.state.Requests = slices.Insert(t.state.Requests, i, spec.Request{Flow: r.flow, At: r.at})
	t.addValues(i, r)
	t.state.Requests[i].Own = len(r.Values)
	t.moveLater(r.at)
	t.joinRepeated()
}

// joinRepeated makes one of two requests when the caller only repeated the first: one was made with values the other has.
func (t *turn) joinRepeated() {
	for i := 0; i < len(t.state.Requests); i++ {
		for j := i + 1; j < len(t.state.Requests); {
			first, again := &t.state.Requests[i], t.state.Requests[j]
			had, own := t.fitIn(first.Flow, first.Values), t.fitIn(again.Flow, again.Values[:again.Own])
			if first.Flow != again.Flow || !within(own, had) && !within(had, own) {
				j++
				continue
			}
			if !within(own, had) {
				first.Own = len(first.Values) + again.Own
			}
			first.Values = slices.Concat(first.Values, again.Values)
			for entity, at := range again.Given {
				put(&first.Given, entity, max(first.Given[entity], at))
			}
			first.Again = append(slices.Concat(first.Again, again.Again), again.At)
			t.state.Requests = slices.Delete(t.state.Requests, j, j+1)
		}
	}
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
}

// addKnown gives the list the request in a sentence off the map. The live model only looks for what else is in it, and a name
// said meanwhile is for that request.
func (t *turn) addKnown(r *reading) {
	known := *r
	known.Intents = without(r.Intents, offMap, deny)
	known.Values = slices.DeleteFunc(slices.Clone(r.Values), func(v spec.ValueReading) bool {
		return v.Problem != nil && *v.Problem == spec.ProblemInvalid
	})
	if r.flow == "" || !t.toRequests(&known) {
		return
	}
	r.Intents = slices.DeleteFunc(slices.Clone(r.Intents), func(i spec.IntentReading) bool {
		return i.ID != offMap && i.ID != deny && !slices.Contains(r.answers, i.ID)
	})
	r.flow, r.Values = "", nil
}

// askedIn says that a sentence asked for a request, by its number.
func askedIn(q spec.Request, at int) bool { return q.At == at || slices.Contains(q.Again, at) }

// takeBack returns the request of a sentence to it, when the live model finds that the caller won't wait: "no, cancel it".
func (t *turn) takeBack(k *spec.Kept) {
	i := slices.IndexFunc(t.state.Requests, func(q spec.Request) bool { return askedIn(q, k.At) })
	if r := t.read(k.Heard); i < 0 || !r.has(deny) && !r.has(stopTask) {
		return
	}
	q := t.state.Requests[i]
	t.state.Requests = slices.Delete(t.state.Requests, i, i+1)
	said := &k.Heard.Reading
	said.Intents = append(slices.Clone(said.Intents), spec.IntentReading{ID: q.Flow, Confidence: 1})
	said.Values = slices.Concat(said.Values, q.Values)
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
	case got >= 0 || r.has(deny):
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
	if r.has(deny) || r.has(stopTask) || r.now || question.For == spec.WaitingChange {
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
