package core

import (
	"maps"
	"slices"

	"github.com/fonoster/answr/spec"
)

// walk goes to the first step that needs the caller or a tool. Without one, the flow is finished.
func (t *turn) walk() error {
	step, ok := t.next()
	switch {
	case !ok:
		t.pass("")
		return t.finish()
	case t.comesFirst(step):
		t.hold()
		return nil
	case step.Collect != "":
		t.pass(step.ID)
		t.move(step.ID, Next)
		question, ok := t.fitting(step)
		if !ok {
			question = t.slotQuestion(step)
		}
		t.ask(question, step.Ask)
		return nil
	case t.isWrite(step) && t.state.Task.Refused > 0:
		return t.refuse(step)
	case t.isWrite(step) && t.puzzled:
		t.hold()
		return nil
	}
	t.pass(step.ID)
	if _, before := t.state.Task.Done[step.ID]; before {
		t.move(step.ID, Changed)
	} else {
		t.move(step.ID, Next)
	}
	delete(t.state.Task.Done, step.ID)
	if step.Confirm != "" {
		t.ask(t.question(spec.WaitingConfirm, step, step.Confirm, step.Again), step.Confirm)
		return nil
	}
	return t.call(step)
}

// next is the first step from the top that isn't done.
func (t *turn) next() (spec.Step, bool) {
	t.inherit()
	for _, step := range t.steps() {
		if step.Collect != "" {
			if _, ok := t.state.Task.Slots[step.Collect]; !ok {
				return step, true
			}
		} else if !t.isDone(step) {
			return step, true
		}
	}
	return spec.Step{}, false
}

// walkAgain walks after "what would you like to change?". A write only goes out when one of its values changed: a yes there
// agrees to nothing, so the confirm before it is asked again, or without one the open question.
func (t *turn) walkAgain(changed map[string]bool) error {
	step, ok := t.next()
	if !ok || !t.isWrite(step) {
		return t.walk()
	}
	for slot := range changed {
		if takes(step, slot) {
			return t.walk()
		}
	}
	if !t.confirmAgain(step) {
		t.backToQuestion()
		return nil
	}
	return t.walk()
}

// walkAnyway is for "book it" after "what would you like to change?". The confirm is asked again, and without one the write
// goes out.
func (t *turn) walkAnyway() error {
	if step, ok := t.next(); ok && t.isWrite(step) && t.confirmBefore(step) == "" {
		return t.walk()
	}
	return t.walkAgain(nil)
}

// confirmAgain makes the closest confirm before a step not done. It says if there is one.
func (t *turn) confirmAgain(step spec.Step) bool {
	confirm := t.confirmBefore(step)
	if _, ok := t.state.Task.Done[confirm]; ok {
		t.move(confirm, Undone)
	}
	delete(t.state.Task.Done, confirm)
	return confirm != ""
}

func (t *turn) confirmBefore(step spec.Step) string { return closestConfirm(t.steps(), step) }

func closestConfirm(steps []spec.Step, step spec.Step) string {
	confirm := ""
	for _, s := range steps {
		if s.ID == step.ID {
			break
		}
		if s.Confirm != "" {
			confirm = s.ID
		}
	}
	return confirm
}

// question is what we wait for after a line, and how to ask it again.
func (t *turn) question(waitingFor string, step spec.Step, first, again string) spec.Waiting {
	if again == "" {
		again = first
	}
	return spec.Waiting{For: waitingFor, Step: step.ID, Line: first, Text: t.render(first).Text, Again: t.render(again)}
}

func (t *turn) slotQuestion(step spec.Step) spec.Waiting {
	waiting := t.question(spec.WaitingSlot, step, step.Ask, step.Again)
	waiting.Slot = step.Collect
	return waiting
}

// wait opens a question. An offer still open then was turned down, so what the caller confirmed before it no longer counts.
func (t *turn) wait(w spec.Waiting) {
	if left := t.state.Task.Waiting; left.For == spec.WaitingOffer {
		t.confirmAgain(t.step(left.Step))
	}
	t.state.Task.Waiting, t.state.Task.Before = w, nil
	t.state.LiveAsked = false // the last question that they hear is ours
	t.owed = nil
}

// ask opens the question of a step. When it was already open before a detour, it is asked with its `again`.
func (t *turn) ask(w spec.Waiting, line string) {
	before := t.state.Task.Before
	if t.word == spec.NextHold {
		w.Unasked, w.Room = line, true
		t.wait(w)
		return
	}
	t.state.Task.Hold = ""
	if before == nil || !sameQuestion(*before, w) {
		t.wait(w)
		t.say(line)
		return
	}
	if unasked := before.Unasked; unasked != "" {
		t.wait(w)
		t.say(unasked)
		return
	}
	if before.Step != w.Step {
		w = *before // a branch asked for the slot, in its own words
	} else if before.Again.Line == w.Line {
		w.Again = t.render(w.Line) // nobody heard it in full
	}
	t.wait(w)
	t.sayAgain()
}

// sayAgain asks the open question once more.
func (t *turn) sayAgain() {
	w := &t.state.Task.Waiting
	w.Room, t.state.Task.Hold = false, ""
	t.state.LiveAsked = false
	if other := t.caseOf(w.Again.Line); other != w.Again.Line {
		t.say(w.Again.Line)
		return
	}
	t.speak(w.Again)
}

func sameQuestion(a, b spec.Waiting) bool {
	if a.For != b.For || a.Slot != b.Slot {
		return false
	}
	return a.For == spec.WaitingSlot || a.Step == b.Step && a.Text == b.Text
}

// valuesOf are the values a confirm or a call uses, by slot.
func (t *turn) valuesOf(step spec.Step) spec.Values {
	slots := slices.Collect(maps.Values(step.With))
	if step.Confirm != "" {
		slots = slotsIn(t.graph.Lines[step.Confirm].Text)
		for _, other := range t.graph.Lines[step.Confirm].Cases { // any of them may have said more
			slots = append(slots, slotsIn(t.graph.Lines[other.Line].Text)...)
		}
	}
	used := spec.Values{}
	for _, slot := range slots {
		if value, ok := t.state.Task.Slots[slot]; ok {
			used[slot] = value
		}
	}
	return used
}

// remember marks a confirm or a call as done, for as long as its values are the same.
func (t *turn) remember(step spec.Step) {
	if t.state.Task.Done == nil {
		t.state.Task.Done = map[string]spec.Values{}
	}
	t.state.Task.Done[step.ID] = t.valuesOf(step)
}

func (t *turn) isDone(step spec.Step) bool {
	used, ok := t.state.Task.Done[step.ID]
	return ok && maps.Equal(used, t.valuesOf(step))
}

func (t *turn) doneBefore(last spec.Step) []spec.Step {
	var done []spec.Step
	for _, step := range t.steps() {
		if step.ID == last.ID {
			break
		}
		if t.isDone(step) {
			done = append(done, step)
		}
	}
	return done
}

// branch does what a step says for an outcome, or a handler for a reply.
func (t *turn) branch(b spec.Branch, step spec.Step) error {
	switch b.Then {
	case spec.ThenNext:
		t.sayIfAny(b.Say)
		t.remember(step)
		return t.walk()
	case spec.ThenFinish:
		t.sayIfAny(b.Say)
		if b.Asks != nil {
			t.asks = &spec.Asking{Asks: *b.Asks}
		}
		return t.finish()
	case spec.ThenAsk:
		if t.isWrite(step) {
			t.confirmAgain(step) // one yes sends one write, and that one is spent
		}
		t.branchAsk(b, step)
		return nil
	case spec.ThenOffer:
		return t.branchOffer(b, step)
	case spec.ThenHandoff:
		t.sayIfAny(b.Say)
		t.endSession(spec.Handoff{})
		return nil
	case spec.ThenEnd:
		t.sayIfAny(b.Say)
		t.endSession(spec.End{})
		return nil
	}
	return notSupported("the branch " + b.Then)
}

func (t *turn) branchAsk(b spec.Branch, step spec.Step) {
	slots := slices.DeleteFunc(slices.Clone(b.Clear), func(slot string) bool { return !t.collects(slot) })
	if len(slots) == 0 {
		if b.Say == "" {
			t.backToQuestion()
			return
		}
		t.wait(t.question(spec.WaitingChange, step, b.Say, b.Again))
		t.say(b.Say)
		return
	}
	first, again := b.Say, b.Again
	if first == "" {
		collect := t.collector(slots[0])
		first = collect.Ask
		if again == "" {
			again = collect.Again
		}
	}
	waiting := t.question(spec.WaitingSlot, step, first, again)
	waiting.Slot = slots[0]
	t.wait(waiting)
	t.say(first) // before the clear, since it can use those values
	for _, slot := range slots {
		delete(t.state.Task.Slots, slot)
		if t.graph.Slots[slot].From != "" {
			put(&t.state.Task.Own, slot, true) // the other value didn't work
		}
	}
}

func (t *turn) branchOffer(b spec.Branch, step spec.Step) error {
	waiting := t.question(spec.WaitingOffer, step, b.Say, b.Again)
	waiting.Offer = spec.Values{}
	for slot, from := range b.Set {
		value, ok := t.state.Task.Slots[from]
		if !ok {
			return t.failed(step, nil) // nobody can accept an offer without one of its values
		}
		waiting.Offer[slot] = value
	}
	t.wait(waiting)
	t.say(b.Say)
	return nil
}

func (t *turn) isWrite(step spec.Step) bool {
	return t.graph.Tools[step.Call].Effect == spec.EffectWrite
}

func (t *turn) steps() []spec.Step { return t.graph.Flows[t.state.Task.Flow].Steps }

// step finds a step of the active flow.
func (t *turn) step(id string) spec.Step {
	return t.find(func(s spec.Step) bool { return s.ID == id })
}

// collector finds the step that asks for a slot.
func (t *turn) collector(slot string) spec.Step {
	return t.find(func(s spec.Step) bool { return s.Collect == slot })
}

func (t *turn) collects(slot string) bool { return t.collector(slot).ID != "" }

func (t *turn) find(is func(spec.Step) bool) spec.Step {
	if i := slices.IndexFunc(t.steps(), is); i >= 0 {
		return t.steps()[i]
	}
	return spec.Step{}
}
