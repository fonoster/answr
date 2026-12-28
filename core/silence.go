package core

import (
	"errors"

	"github.com/fonoster/answr/spec"
)

const silence = "silence"

// silence runs the `silence` handler, as `off_map` for a sentence with nothing else in it.
func (t *turn) silence() error {
	if t.state.Pending != nil || t.state.Live != nil {
		return errors.New("the caller waits for the agent")
	}
	if task := t.state.Task; task.Flow != "" && (task.Waiting.Room || task.Hold != "") && task.Waiting.For != spec.WaitingQuestion && !t.offeredBack() && !t.moreToDo() {
		t.puzzled = true
		t.ranOut()
		return nil
	}
	last := t.state.Reply
	idle := t.state.Task.Flow == "" && !t.state.Task.Waiting.Stays && t.state.Dropped == "" && t.state.Helped && !t.offered(last) && !isLive(last) // the live model may have asked something
	idle = idle && !t.state.LiveAsked && len(t.state.Requests) == 0
	if after := t.graph.Completed.After; after != nil && idle && t.mayOffer(after.Silence) {
		t.puzzled = true
		t.wait(spec.Waiting{For: spec.WaitingCompleted, Line: t.graph.Completed.Say})
		t.offer()
		return nil
	}
	step := t.step(t.state.Task.Waiting.Step)
	list, n := t.count(silence, step.Handlers.Silence, t.graph.Handlers.Silence)
	b := list[min(n, len(list))-1]
	inFlow := t.state.Task.Flow != ""
	t.puzzled = true // nobody spoke, so nothing goes out that waits for the caller
	switch {
	case b.Then == spec.ThenHandoff || b.Then == spec.ThenEnd:
		return t.branch(b, step)
	case b.Then == spec.ThenAsk && inFlow && !t.asksNothing(b):
		t.branchAsk(b, step)
		return nil
	case b.Then == spec.ThenFinish && inFlow:
		t.sayIfAny(b.Say)
		if err := t.failedFinish(); err != nil {
			return err
		}
		return t.goAhead()
	}
	t.sayIfAny(b.Say)
	if b.Say == "" || b.Then == spec.ThenFinish || t.asksYes() {
		t.backToQuestion()
	}
	if len(t.effects) == 0 {
		t.say(spec.LineHowHelp)
	}
	return nil
}
