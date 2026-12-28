package core

import (
	"slices"

	"github.com/fonoster/answr/spec"
)

// slotValue is a value of a sentence and the slot of the active flow it is for.
type slotValue struct {
	slot    string
	value   any
	problem string // "", invalid or partial
}

// fit gives the values of a sentence their slots. A value the active flow can't use is left out, and the last of two for
// one slot wins.
func (t *turn) fit(r reading) []slotValue {
	waiting := t.state.Task.Waiting
	offered := func(v slotValue) bool {
		offer, ok := waiting.Offer[v.slot]
		return ok && v.problem == "" && v.value == offer
	}
	var fitted []slotValue
	for _, v := range r.Values {
		slot := t.slotFor(v, fitted)
		if slot == "" {
			continue
		}
		value := slotValue{slot: slot, value: v.Value}
		if v.Problem != nil {
			value.problem = *v.Problem
		}
		same := func(earlier slotValue) bool { return earlier.slot == slot }
		if r.has(deny) && offered(value) && slices.ContainsFunc(fitted, same) {
			continue // "no, Monday, not Tuesday" is Monday
		}
		fitted = append(slices.DeleteFunc(fitted, same), value)
	}
	if !r.has(deny) {
		return fitted
	}
	for _, v := range fitted {
		if _, ok := waiting.Offer[v.slot]; ok && !offered(v) {
			return fitted // "no, Thursday at ten thirty" is another day at the time that was offered
		}
	}
	return slices.DeleteFunc(fitted, offered) // "no, not ten thirty" is only a no
}

// slotFor is the slot a value goes to: the one with a cue, the one just asked, or the first empty one. "" is none.
func (t *turn) slotFor(v spec.ValueReading, fitted []slotValue) string {
	var slots []string
	for _, step := range t.steps() {
		if step.Collect != "" && t.graph.Slots[step.Collect].Entity == v.Entity && !slices.Contains(slots, step.Collect) {
			slots = append(slots, step.Collect)
		}
	}
	asked := t.state.Task.Waiting.Slot
	switch {
	case v.Slot != nil:
		if slices.Contains(slots, *v.Slot) {
			return *v.Slot
		}
		half := v.Problem != nil && *v.Problem == spec.ProblemPartial && v.Value != nil
		for _, slot := range slots { // the rest of the caller's name is asked where the name is needed
			if half && t.graph.Slots[slot].From == *v.Slot && !t.state.Cut[slot] {
				return slot
			}
		}
		return ""
	case len(slots) == 1:
		return slots[0]
	case slices.Contains(slots, asked):
		return asked
	}
	for _, slot := range slots {
		_, filled := t.state.Task.Slots[slot]
		if !filled && !slices.ContainsFunc(fitted, func(v slotValue) bool { return v.slot == slot }) {
			return slot
		}
	}
	return ""
}

// isNew says that a value isn't just what we already have.
func (t *turn) isNew(v slotValue) bool {
	kept, ok := t.state.Task.Slots[v.slot]
	return v.problem != "" || !ok || v.value != kept || t.answersOffer(v)
}

// answersOffer says that the caller chose something else than the offer, for a slot its call doesn't take. That is an
// answer even when it is the value we had before the offer.
func (t *turn) answersOffer(v slotValue) bool {
	waiting := t.state.Task.Waiting
	offered, ok := waiting.Offer[v.slot]
	return ok && v.value != offered && !takes(t.step(waiting.Step), v.slot)
}

// accepts says that a sentence agrees to the open confirm or offer. It does with a yes, or by naming what was offered,
// unless it has a different value for something the question was about.
func (t *turn) accepts(r reading, values []slotValue) bool {
	waiting := t.state.Task.Waiting
	if r.kept || r.held || r.rest || waiting.Room || waiting.For != spec.WaitingConfirm && waiting.For != spec.WaitingOffer {
		return false
	}
	about := t.valuesOf(t.step(waiting.Step))
	for slot, offered := range waiting.Offer {
		about[slot] = offered
	}
	named := false
	for _, v := range values {
		value, ok := about[v.slot]
		if !ok {
			continue
		}
		if v.problem != "" || v.value != value {
			return false
		}
		named = named || t.isNew(v)
	}
	return named && !r.unnamed || r.has(affirm)
}

// accept carries out a yes to the open question. An offer leaves alone the slots the caller chose for themselves.
func (t *turn) accept(chosen map[string]bool) {
	waiting := t.state.Task.Waiting
	step := t.step(waiting.Step)
	t.startOver(refusal)
	t.state.Task.Waiting, t.state.Task.Refused = spec.Waiting{}, 0
	if waiting.For == spec.WaitingConfirm {
		t.remember(step)
		return
	}
	earlier := t.doneBefore(step)
	t.state.Task.Accepted = t.at
	for slot, value := range waiting.Offer {
		if !chosen[slot] {
			t.fill(slot, value)
		}
	}
	// The caller just agreed to these values, so no step repeats because of them.
	for _, done := range earlier {
		t.remember(done)
	}
	if !t.wasRefused(step, waiting.Offer) {
		t.remember(step)
	}
}

// wasRefused says that a write offered other values for itself. Nothing was booked, so after a yes it goes out again.
func (t *turn) wasRefused(step spec.Step, offer spec.Values) bool {
	if !t.isWrite(step) {
		return false
	}
	for slot := range offer {
		if takes(step, slot) {
			return true
		}
	}
	return false
}

// takes says that a call has the slot among its arguments.
func takes(call spec.Step, slot string) bool {
	for _, from := range call.With {
		if from == slot {
			return true
		}
	}
	return false
}

// andRequest takes what a sentence says about the open question, and then the other flow it asks for: "yes, and cancel my other
// visit". A lookup comes back by itself, so it runs once the yes has sent its call. Any other flow waits for the task.
func (t *turn) andRequest(r reading, values []slotValue) error {
	answer, request := r, r
	answer.flow, answer.Intents = "", without(r.Intents, r.flow)
	request.Intents = []spec.IntentReading{{ID: r.flow, Confidence: 1}}
	answer.Values = slices.DeleteFunc(slices.Clone(r.Values), func(v spec.ValueReading) bool { return t.canUse(r.flow, v) })
	request.Values = slices.DeleteFunc(slices.Clone(r.Values), func(v spec.ValueReading) bool { return !t.canUse(r.flow, v) })

	own, accepted, waits := t.fit(answer), t.accepts(r, values), t.waitsForTask(r.flow)
	if !accepted && !slices.ContainsFunc(own, t.isNew) {
		if !waits || t.insists(r) {
			return t.enter(r)
		}
		t.addRequest(request)
		t.noteQuestion(request)
		t.backToQuestion()
		return nil
	}
	if waits {
		t.addRequest(request)
	} else {
		t.afterYes = &spec.Kept{Heard: spec.Heard{Text: r.text, Reading: spec.Reading{Intents: request.Intents, Values: request.Values, Complete: true}}, At: r.at}
	}
	if accepted {
		t.accept(nil)
	}
	t.given(answer, own)
	err := t.take(answer, own, nil)
	if t.afterYes != nil {
		t.state.Kept = slices.Concat([]spec.Kept{*t.afterYes}, t.state.Kept)
		t.afterYes = nil
	}
	return err
}

// given notes which values the active flow got, and from which sentence.
func (t *turn) given(r reading, values []slotValue) {
	for _, v := range values {
		put(&t.state.Task.Given, t.graph.Slots[v.slot].Entity, r.at)
	}
}

// canUse says that a flow collects a slot a value can go to.
func (t *turn) canUse(flow string, v spec.ValueReading) bool {
	return slices.ContainsFunc(t.graph.Flows[flow].Steps, func(s spec.Step) bool {
		return s.Collect != "" && t.graph.Slots[s.Collect].Entity == v.Entity && (v.Slot == nil || *v.Slot == s.Collect)
	})
}

// take keeps the values of a sentence and goes on, or asks about one that is invalid or partial. Changed has the slots
// that already changed in this turn.
func (t *turn) take(r reading, values []slotValue, changed map[string]bool) error {
	if changed == nil {
		changed = map[string]bool{}
	}
	for _, v := range values {
		if t.isNew(v) {
			changed[v.slot] = true
			t.keep(v)
			t.startOver(refusal)
			if v.problem == "" && r.at >= t.state.Task.Refused && r.at > t.state.Task.Unclear {
				t.state.Task.Refused = 0 // the caller said it for this flow, after the no or with it
			}
		}
	}
	if t.askAboutProblem(r, values) {
		return nil
	}
	return t.goOn(changed)
}

func (t *turn) keep(v slotValue) {
	task := &t.state.Task
	switch v.problem {
	case "":
		t.fill(v.slot, v.value)
		return
	case spec.ProblemInvalid:
		if had, ok := task.Slots[v.slot]; ok {
			put(&task.Rejected, v.slot, had)
		}
	case spec.ProblemPartial:
		if v.value != nil {
			put(&task.Partial, v.slot, v.value)
		} else {
			t.disown(v.slot)
		}
	}
	delete(task.Slots, v.slot)
}

// askAboutProblem says at most one `invalid` or `partial` line, for the first step in the flow's order that needs it.
func (t *turn) askAboutProblem(r reading, values []slotValue) bool {
	nothingElse := len(values) == 1 && r.only(inform)
	for _, step := range t.steps() {
		i := slices.IndexFunc(values, func(v slotValue) bool { return v.slot == step.Collect })
		if i < 0 {
			continue
		}
		switch values[i].problem {
		case spec.ProblemInvalid:
			t.askNow(t.slotQuestion(step), step.Invalid)
			return true
		case spec.ProblemPartial:
			if step.Partial == "" || values[i].value == nil || !nothingElse && t.state.Task.Waiting.Slot != step.Collect {
				continue
			}
			t.state.Task.Asked = step.Collect
			t.askNow(t.slotQuestion(step), step.Partial)
			return true
		}
	}
	return false
}

// askNow opens a question with a line of its own, which is said once nothing waits.
func (t *turn) askNow(w spec.Waiting, line string) {
	w.Unasked = line
	t.wait(w)
	t.backToQuestion()
}

// goOn continues the flow after some of its values changed. An offer stays open until something answers it.
func (t *turn) goOn(changed map[string]bool) error {
	waiting := t.state.Task.Waiting
	if waiting.For == spec.WaitingChange {
		return t.walkAgain(changed)
	}
	if waiting.For != spec.WaitingOffer {
		return t.walk()
	}
	call, answered := t.step(waiting.Step), false
	for slot := range changed {
		if takes(call, slot) {
			if t.wasRefused(call, waiting.Offer) {
				t.confirmAgain(call) // the yes before it was for a write that is spent
			}
			return t.walk() // which runs the call again
		}
		_, offered := waiting.Offer[slot]
		answered = answered || offered
	}
	if !answered || t.wasRefused(call, waiting.Offer) {
		t.backToQuestion()
		return nil
	}
	t.accept(changed)
	return t.walk()
}

// fill gives a slot its value, which settles what was wrong with it.
func (t *turn) fill(slot string, value any) {
	task := &t.state.Task
	had, filled := task.Slots[slot]
	for id, other := range t.graph.Slots {
		if _, own := t.state.Known[id]; other.From == slot && filled && !own && task.Slots[id] == had {
			t.walkFrom(id)
			task.Slots[id] = value
		}
	}
	put(&task.Slots, slot, value)
	delete(t.state.Fitting, slot)
	delete(t.state.About, slot)
	if t.isForCall(slot) && !task.Own[slot] {
		put(&t.state.Known, slot, value)
	}
	delete(task.Partial, slot)
	delete(task.Rejected, slot)
	if task.Asked == slot {
		task.Asked = ""
	}
}

func put[M ~map[string]V, V any](m *M, key string, value V) {
	if *m == nil {
		*m = M{}
	}
	(*m)[key] = value
}
