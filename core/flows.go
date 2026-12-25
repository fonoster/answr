package core

import (
	"slices"

	"github.com/fonoster/answr/spec"
)

// enter starts the flow a sentence asks for, or goes back to it when it was set aside, and takes the values.
func (t *turn) enter(r reading) error {
	if !r.kept {
		r.Values = slices.Concat(t.takeRequest(r.flow), r.Values)
	}
	var changed map[string]bool
	if t.state.Aside != nil && t.state.Aside.Flow == r.flow {
		changed = t.goBack(t.lasting(t.state.Task.Slots), false)
	} else {
		if r.has(stopTask) {
			t.drop() // or a lookup would come back to the task the caller stopped
		}
		t.startFlow(r.flow)
	}
	return t.take(r, t.fit(r), changed)
}

func (t *turn) startFlow(flow string) {
	interrupted := t.state.Task
	switch {
	case !t.isLookup(flow):
		t.state.Aside = nil
	case interrupted.Flow != "" && !t.isLookup(interrupted.Flow):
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
	t.forgetRequests(done.Flow)
	for i, k := range t.state.Kept {
		t.state.Kept[i].Over = append(slices.Clone(k.Over), done.Flow)
	}
	if t.state.Aside != nil {
		return t.goOn(t.goBack(done.Slots, done.Accepted))
	}
	lookup := t.isLookup(done.Flow)
	t.drop()
	if lookup {
		t.state.Carried = done.Slots
	}
	t.completed()
	return nil
}

// goBack returns to the flow set aside with what was learned since, and tells which of its slots changed. Without
// replace, only empty slots take a value.
func (t *turn) goBack(learned spec.Values, replace bool) map[string]bool {
	t.state.Task, t.state.Aside = *t.state.Aside, nil
	t.startOver(refusal)
	question := t.state.Task.Waiting
	t.state.Task.Before = &question
	changed := map[string]bool{}
	for slot, value := range learned {
		if !t.collects(slot) && !t.isLasting(slot) {
			continue
		}
		if replace && !t.isLasting(slot) {
			t.state.Task.Refused = false // they took an offer about this flow
		}
		if kept, filled := t.state.Task.Slots[slot]; filled && (!replace || kept == value) {
			continue
		}
		t.fill(slot, value)
		changed[slot] = true
		t.valuesChanged()
	}
	return changed
}

// drop leaves the active flow and one set aside. The values that outlive a flow stay.
func (t *turn) drop() {
	t.state.Task = spec.Task{Slots: t.lasting(t.state.Task.Slots)}
	t.state.Aside = nil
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
