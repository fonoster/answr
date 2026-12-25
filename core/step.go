// Package core is the state machine: it runs a graph, one event at a time. See "How it runs" in spec/answr.md.
package core

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/fonoster/answr/spec"
)

// Step runs one event. It never changes its arguments. An error means the event can't happen in this state,
// such as a result for a call nobody made; the state it returns is then the one it got.
func Step(g *spec.Graph, s spec.State, e spec.Event) (spec.State, []spec.Effect, error) {
	t := &turn{graph: g, state: s.Clone()}
	if err := t.run(e); err != nil {
		return s, nil, err
	}
	return t.state, t.effects, nil
}

// turn is one Step in progress.
type turn struct {
	graph   *spec.Graph
	state   spec.State
	effects []spec.Effect
	puzzled bool // we just said that we didn't understand, so no write goes out in this event
}

var errNoLive = errors.New("nobody asked the live model")

func (t *turn) run(e spec.Event) error {
	_, isStart := e.(spec.Start)
	_, isResult := e.(spec.ToolResult)
	_, isLiveDone := e.(spec.LiveDone)
	switch {
	case isStart && t.state.Started:
		return errors.New("the session already started")
	case !isStart && !t.state.Started:
		return errors.New("the session hasn't started")
	case t.state.Ended && !isResult && !isLiveDone:
		return errors.New("the session is over")
	}
	switch e := e.(type) {
	case spec.Start:
		t.start(e)
		return nil
	case spec.Heard:
		return t.heard(e)
	case spec.ToolResult:
		return t.result(e)
	case spec.LiveDone:
		return t.liveDone(e)
	}
	return notSupported(fmt.Sprintf("the event %T", e))
}

func notSupported(what string) error { return fmt.Errorf("%s is not supported yet", what) }

func (t *turn) start(e spec.Start) {
	t.state.Started, t.state.Date, t.state.Seed = true, e.Date, e.Seed
	for name, value := range e.Context {
		if t.graph.Slots[name].FilledBy == spec.FilledByContext {
			t.fill(name, value)
		}
	}
	t.say(spec.LineGreeting)
}

// result takes the answer of a tool, and then the sentences that waited for it.
func (t *turn) result(e spec.ToolResult) error {
	if i := slices.Index(t.state.Late, e.Call); i >= 0 {
		t.state.Late = slices.Delete(t.state.Late, i, i+1)
		return nil
	}
	if t.state.Pending == nil || t.state.Pending.ID != e.Call {
		return fmt.Errorf("no call %q is waiting for a result", e.Call)
	}
	call := *t.state.Pending
	step := t.step(call.Step)
	t.state.Pending = nil
	outcome, ok := t.graph.Tools[step.Call].Outcomes.Get(e.Outcome)
	worked := ok && hasFields(outcome, e.Fields)
	t.settle(call, step, worked)
	var err error
	if worked {
		t.startOver(toolError)
		t.fillFields(outcome, e.Fields)
		err = t.branch(step.On[e.Outcome], step)
	} else {
		err = t.failed(step, &call)
	}
	if err != nil {
		return err
	}
	return t.goAhead()
}

// goAhead takes the sentences that waited, and goes on to a write they held back.
func (t *turn) goAhead() error {
	for {
		if err := t.runKept(); err != nil || !t.isHeld() {
			return err
		}
		if err := t.walk(); err != nil {
			return err
		}
		if t.isHeld() && t.puzzled {
			if len(t.effects) == 0 {
				t.say(spec.LineHowHelp) // the handler has no line, and nobody may be left in silence
			}
			return nil
		}
	}
}

// hasFields says that an answer has every field of its outcome, each of the right type.
func hasFields(o spec.Outcome, fields map[string]any) bool {
	for name, field := range o.Fields {
		switch value := fields[name].(type) {
		case string, float64, bool:
			if field.Slot == "" {
				return false
			}
		case []any:
			notObject := func(item any) bool { _, ok := item.(map[string]any); return !ok }
			if field.Slot != "" || slices.ContainsFunc(value, notObject) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// fillFields puts the fields of an answer in their slots. What the caller gave stays.
func (t *turn) fillFields(o spec.Outcome, fields map[string]any) {
	for name, field := range o.Fields {
		if field.Slot != "" { // or it is a list, for a choose
			t.fill(field.Slot, fields[name])
		}
	}
}

// call sends a tool call out. Without one of its values it can't go. A write that ended in an error goes out again with its
// id, so a service that keeps the ids doesn't do it twice.
func (t *turn) call(step spec.Step) error {
	arguments := spec.Values{}
	for parameter, slot := range step.With {
		value, ok := t.state.Task.Slots[slot]
		if !ok {
			return t.failed(step, nil)
		}
		arguments[parameter] = value
	}
	id, again := t.isUnsure(step.Call, arguments)
	if !again {
		t.state.Calls++
		id = "c" + strconv.Itoa(t.state.Calls)
	}
	t.send(spec.PendingCall{ID: id, Step: step.ID, Tool: step.Call, Arguments: arguments})
	return nil
}

func (t *turn) send(call spec.PendingCall) {
	t.state.Pending = &call
	t.state.Task.Waiting = spec.Waiting{}
	t.effects = append(t.effects, spec.Call{Call: call.ID, Tool: call.Tool, Arguments: maps.Clone(call.Arguments)})
}

// forgetCall stops waiting for the pending call or the live model, and discards the sentences that waited with it.
func (t *turn) forgetCall() {
	if t.state.Pending != nil {
		t.state.Late = append(t.state.Late, t.state.Pending.ID)
	}
	if t.state.Live != nil {
		t.state.Stale++
	}
	t.state.Pending, t.state.Live, t.state.Kept = nil, nil, nil
}

// endSession closes the session with an End or a Handoff.
func (t *turn) endSession(last spec.Effect) {
	t.forgetCall()
	t.state.Ended = true
	t.state.Task.Waiting = spec.Waiting{}
	t.effects = append(t.effects, last)
}
