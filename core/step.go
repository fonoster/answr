// Package core is the state machine: it runs a graph, one event at a time. See "How it runs" in spec/answr.md.
package core

import (
	"errors"
	"fmt"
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
}

func (t *turn) run(e spec.Event) error {
	_, isStart := e.(spec.Start)
	_, isResult := e.(spec.ToolResult)
	switch {
	case isStart && t.state.Started:
		return errors.New("the session already started")
	case !isStart && !t.state.Started:
		return errors.New("the session hasn't started")
	case t.state.Ended && !isResult:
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
	}
	return notSupported(fmt.Sprintf("the event %T", e))
}

func notSupported(what string) error { return fmt.Errorf("%s is not supported yet", what) }

func (t *turn) toolError() error { return notSupported("the tool_error handler") }

func (t *turn) offMap() error { return notSupported("the off_map handler") }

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
	step := t.step(t.state.Pending.Step)
	t.state.Pending = nil
	outcome, ok := t.graph.Tools[step.Call].Outcomes.Get(e.Outcome)
	if !ok {
		return t.toolError()
	}
	t.fillFields(outcome, e.Fields)
	if err := t.branch(step.On[e.Outcome], step); err != nil {
		return err
	}
	for len(t.state.Kept) > 0 && t.state.Pending == nil {
		reading := t.state.Kept[0].Reading
		t.state.Kept = t.state.Kept[1:]
		r := t.read(reading)
		r.kept = true
		if err := t.reply(r); err != nil {
			return err
		}
	}
	return nil
}

// fillFields puts the fields of an answer in their slots. A field the tool left out empties its slot, so a line never
// says the value of an earlier answer. What the caller gave stays.
func (t *turn) fillFields(o spec.Outcome, fields map[string]any) {
	for name, field := range o.Fields {
		if field.Slot == "" {
			continue // a list, for a choose
		}
		switch value := fields[name].(type) {
		case string, float64, bool:
			t.fill(field.Slot, value)
		default:
			if !t.collects(field.Slot) {
				delete(t.state.Task.Slots, field.Slot)
			}
		}
	}
}

// call sends a tool call out. Without one of its values it can't go.
func (t *turn) call(step spec.Step) error {
	arguments := spec.Values{}
	for parameter, slot := range step.With {
		value, ok := t.state.Task.Slots[slot]
		if !ok {
			return t.toolError()
		}
		arguments[parameter] = value
	}
	t.state.Calls++
	id := "c" + strconv.Itoa(t.state.Calls)
	t.state.Pending = &spec.PendingCall{ID: id, Step: step.ID}
	t.state.Task.Waiting = spec.Waiting{}
	t.effects = append(t.effects, spec.Call{Call: id, Tool: step.Call, Arguments: arguments})
	return nil
}

// forgetCall stops waiting for the pending call, if any, and discards the sentences that waited with it.
func (t *turn) forgetCall() {
	if t.state.Pending != nil {
		t.state.Late = append(t.state.Late, t.state.Pending.ID)
	}
	t.state.Pending, t.state.Kept = nil, nil
}

// endSession closes the session with an End or a Handoff.
func (t *turn) endSession(last spec.Effect) {
	t.forgetCall()
	t.state.Ended = true
	t.state.Task.Waiting = spec.Waiting{}
	t.effects = append(t.effects, last)
}
