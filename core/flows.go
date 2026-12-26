package core

import (
	"maps"
	"slices"

	"github.com/fonoster/answr/spec"
)

// enter starts the flow a sentence asks for, or goes back to it when it was set aside, and takes the values.
func (t *turn) enter(r reading) error {
	if t.isAside(r.flow) {
		changed := t.goBack(t.lasting(t.state.Task.Slots), 0)
		for _, v := range t.fit(r) {
			t.forgetOlder(v.slot, r.at)
		}
		return t.takeFirst(r, changed)
	}
	if t.waitsForTask(r.flow) {
		i := t.addRequest(r)
		if !slices.ContainsFunc(t.state.Kept, t.canRun) {
			return t.startRequest(i, r)
		}
		t.dontWait(i, r.at) // for the task. What was said since comes first
		return nil
	}
	if r.has(stopTask) {
		t.drop() // or a lookup would come back to the task the caller stopped
	}
	if t.waitsBehind(r) {
		var own []string
		for _, v := range t.fitIn(r.flow, r.Values) {
			own = append(own, v.slot)
		}
		return t.begin(r, own...)
	}
	return t.begin(r)
}

// begin starts a flow with these values, so the same request no longer waits. The slots in own don't start with what the call
// knows, and what they get is only for this flow.
func (t *turn) begin(r reading, own ...string) error {
	t.forgetFound(r)
	t.startFlow(r.flow)
	if len(t.state.Reply) == 0 {
		t.sayReply(r.flow)
	}
	for _, slot := range own {
		t.disown(slot)
	}
	values := t.fit(r)
	has := slices.DeleteFunc(t.known(), func(k slotValue) bool {
		return slices.ContainsFunc(values, func(v slotValue) bool { return v.slot == k.slot })
	})
	t.dropRequests(r.flow, slices.Concat(has, values))
	return t.takeFirst(r, nil)
}

// forgetFound leaves out what a lookup found when the next request is about something else: an opening on Friday says nothing
// about a visit on Monday.
func (t *turn) forgetFound(r reading) {
	if slices.ContainsFunc(t.fitIn(r.flow, r.Values), func(v slotValue) bool {
		had, ok := t.state.Carried[v.slot]
		return ok && had != v.value && !slices.Contains(t.state.Found, v.slot)
	}) {
		t.state.Carried = maps.Clone(t.state.Carried)
		maps.DeleteFunc(t.state.Carried, func(slot string, _ any) bool { return slices.Contains(t.state.Found, slot) })
	}
}

// takeFirst takes the values of the sentence that started a flow, or went back to it.
func (t *turn) takeFirst(r reading, changed map[string]bool) error {
	values := t.fit(r)
	t.given(r, values)
	return t.take(r, values, changed)
}

func (t *turn) isAside(flow string) bool { return t.state.Aside != nil && t.state.Aside.Flow == flow }

func (t *turn) startFlow(flow string) {
	if !t.isLookup(flow) {
		t.forgetAside()
	}
	interrupted := t.state.Task
	if t.isLookup(flow) && interrupted.Flow != "" && !t.isLookup(interrupted.Flow) {
		t.state.Aside = &interrupted
	}
	next := spec.Task{Slots: t.lasting(interrupted.Slots), Own: maps.Clone(interrupted.Own), Cleared: maps.Clone(interrupted.Cleared)}
	if t.state.Aside == nil {
		next = t.leftBy(interrupted)
	}
	next.Flow = flow
	t.state.Task = next
	for slot, value := range t.state.Carried {
		if t.collects(slot) {
			t.fill(slot, value)
		}
	}
	t.state.Carried, t.state.Found = nil, nil
	t.startOver(refusal)
}

// isLookup says that a flow changes nothing outside, so it can run in the middle of another.
func (t *turn) isLookup(flow string) bool {
	for _, step := range t.graph.Flows[flow].Steps {
		if step.Confirm != "" || step.Call != "" && t.graph.Tools[step.Call].Effect != spec.EffectRead {
			return false
		}
	}
	return true
}

// finish closes the active flow. What a lookup learned goes to the flow it interrupted, or to the next one.
func (t *turn) finish() error {
	t.state.Helped = true
	done := t.state.Task
	t.markOver(done.Flow, false)
	if t.state.Aside != nil {
		learned := done.Slots
		if done.Accepted == 0 {
			learned = t.toldTo(done)
		}
		return t.goOn(t.goBack(learned, done.Accepted))
	}
	lookup := t.isLookup(done.Flow)
	t.drop()
	ending := afterTask
	if lookup {
		ending = afterAnswer
		t.state.Carried = done.Slots
		maps.DeleteFunc(t.state.Carried, func(slot string, _ any) bool { return t.isLasting(slot) }) // the task has those
		t.state.Found = nil
		if told := t.toldTo(done); done.Accepted == 0 {
			t.state.Found = slices.DeleteFunc(slices.Sorted(maps.Keys(done.Slots)), func(slot string) bool { _, ok := told[slot]; return ok })
		}
	}
	t.completed(ending)
	return nil
}

// toldTo are the values of a flow that the caller gave it. The others come from its tools.
func (t *turn) toldTo(done spec.Task) spec.Values {
	told := maps.Clone(done.Slots)
	maps.DeleteFunc(told, func(slot string, _ any) bool {
		return !t.isLasting(slot) && !slices.ContainsFunc(t.graph.Flows[done.Flow].Steps, func(s spec.Step) bool { return s.Collect == slot })
	})
	return told
}

// goBack returns to the flow set aside with what was learned since, and tells which of its slots changed. Unless the caller
// accepted an offer, only empty slots take a value, and that doesn't end a no: it was said for the lookup, as may be a value in
// a sentence that still waits.
func (t *turn) goBack(learned spec.Values, accepted int) map[string]bool {
	replace := accepted > 0
	lookup := t.state.Task.Flow
	t.state.Task, t.state.Aside = *t.state.Aside, nil
	if slices.ContainsFunc(t.state.Kept, func(k spec.Kept) bool {
		return slices.ContainsFunc(k.Heard.Reading.Values, func(v spec.ValueReading) bool { return t.canUse(lookup, v) })
	}) {
		t.state.Task.Unclear = t.state.Heard
	}
	t.startOver(refusal)
	if question := t.state.Task.Waiting; question.For != "" || t.state.Task.Before == nil {
		t.state.Task.Before = &question
	}
	changed := map[string]bool{}
	for slot, value := range learned {
		if !t.collects(slot) && !t.isLasting(slot) {
			continue
		}
		if replace && !t.isLasting(slot) {
			if accepted > t.state.Task.Refused {
				t.state.Task.Refused = 0 // they took an offer about this flow, after the no
			}
			t.forgetOlder(slot, accepted)
		}
		if kept, filled := t.state.Task.Slots[slot]; filled && (!replace || kept == value) {
			continue
		}
		t.fill(slot, value)
		changed[slot] = true
	}
	return changed
}

// drop leaves the active flow and one set aside. The values that outlive a flow stay.
func (t *turn) drop() {
	t.forgetAside()
	t.state.Task = t.leftBy(t.state.Task)
	t.startOver(refusal)
}

// leftBy is what a task leaves for the next one: the values that outlive it, and what the call knows. What was only for that
// task goes with it. A lookup, or a sentence before any task, comes before the task that it is about.
func (t *turn) leftBy(done spec.Task) spec.Task {
	next := spec.Task{Slots: t.lasting(done.Slots)}
	if done.Flow == "" || t.isLookup(done.Flow) {
		next.Own, next.Cleared = maps.Clone(done.Own), maps.Clone(done.Cleared)
	}
	for slot := range next.Slots {
		if t.isForCall(slot) && !next.Own[slot] {
			delete(next.Slots, slot)
		}
	}
	for slot, value := range t.state.Known {
		if !next.Own[slot] {
			put(&next.Slots, slot, value)
		}
	}
	return next
}

// learn takes the values for the whole call that no flow is going to take. It says if those were all
// of them.
func (t *turn) learn(r reading) bool {
	learned := 0
	for _, v := range r.Values {
		slot := t.callSlotFor(v)
		if slot == "" || t.canUse(t.state.Task.Flow, v) || t.canUse(r.flow, v) || t.state.Aside != nil && t.canUse(t.state.Aside.Flow, v) {
			continue
		}
		switch {
		case v.Problem == nil:
			delete(t.state.Task.Own, slot)
			t.fill(slot, v.Value)
			learned++
		case *v.Problem == spec.ProblemPartial && v.Value == nil:
			t.disown(slot)
			learned++
		}
	}
	return learned > 0 && learned == len(r.Values)
}

// callSlotFor is the slot kept for the call that a value can only be for, or "".
func (t *turn) callSlotFor(v spec.ValueReading) string {
	found := ""
	for id, slot := range t.graph.Slots {
		if t.isForCall(id) && slot.Entity == v.Entity && (v.Slot == nil || *v.Slot == id) {
			switch {
			case found == "" || t.graph.Slots[found].From == id: // a bare name is the caller's own
				found = id
			case slot.From != found:
				return ""
			}
		}
	}
	return found
}

// disown empties a slot kept for the call, in this task. The value it gets next is for somebody else, so the call doesn't learn it.
func (t *turn) disown(slot string) {
	if t.isForCall(slot) {
		delete(t.state.Task.Slots, slot)
		put(&t.state.Task.Own, slot, true)
	}
}

func (t *turn) isForCall(slot string) bool { return t.graph.Slots[slot].Keep == spec.KeepCall }

func (t *turn) lasting(slots spec.Values) spec.Values {
	kept := spec.Values{}
	for slot, value := range slots {
		if t.isLasting(slot) {
			kept[slot] = value
		}
	}
	return kept
}

// isLasting says that the value of a slot outlives its flow, as its keep says. Without one, it does when it is open, such as a
// name. What comes from the context always does.
func (t *turn) isLasting(id string) bool {
	slot := t.graph.Slots[id]
	if slot.FilledBy == spec.FilledByContext || slot.Keep != "" {
		return slot.Keep != spec.KeepTask
	}
	return t.graph.Entities[slot.Entity].Values == nil
}
