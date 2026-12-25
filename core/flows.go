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
	return t.begin(r)
}

// begin starts a flow with these values, so the same request no longer waits.
func (t *turn) begin(r reading) error {
	t.startFlow(r.flow)
	values := t.fit(r)
	has := slices.DeleteFunc(t.known(), func(k slotValue) bool {
		return slices.ContainsFunc(values, func(v slotValue) bool { return v.slot == k.slot })
	})
	t.dropRequests(r.flow, slices.Concat(has, values))
	return t.takeFirst(r, nil)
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
	t.state.Task = spec.Task{Flow: flow, Slots: t.lasting(interrupted.Slots)}
	for slot, value := range t.state.Carried {
		if t.collects(slot) {
			t.fill(slot, value)
		}
	}
	t.state.Carried = nil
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
	t.markOver(done.Flow)
	if t.state.Aside != nil {
		return t.goOn(t.goBack(done.Slots, done.Accepted))
	}
	lookup := t.isLookup(done.Flow)
	t.drop()
	if lookup {
		t.state.Carried = done.Slots
		maps.DeleteFunc(t.state.Carried, func(slot string, _ any) bool { return t.isLasting(slot) }) // the task has those
	}
	t.completed()
	return nil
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
	question := t.state.Task.Waiting
	t.state.Task.Before = &question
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
	t.state.Task = spec.Task{Slots: t.lasting(t.state.Task.Slots)}
	t.startOver(refusal)
}

func (t *turn) lasting(slots spec.Values) spec.Values {
	kept := spec.Values{}
	for slot, value := range slots {
		if t.isLasting(slot) {
			kept[slot] = value
		}
	}
	return kept
}

// isLasting says that the value of a slot outlives its flow: it comes from the context, or it is open, such as a name.
func (t *turn) isLasting(id string) bool {
	slot := t.graph.Slots[id]
	return slot.FilledBy == spec.FilledByContext || t.graph.Entities[slot.Entity].Values == nil
}
