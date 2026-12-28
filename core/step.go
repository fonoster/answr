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
	next, effects, _, err := Trace(g, s, e)
	return next, effects, err
}

// Trace is Step, and also says how it got to the effects.
func Trace(g *spec.Graph, s spec.State, e spec.Event) (spec.State, []spec.Effect, []Move, error) {
	t := &turn{graph: g, state: s.Clone()}
	if err := t.run(e); err != nil {
		return s, nil, nil, err
	}
	return t.state, t.effects, t.moves, nil
}

// turn is one Step in progress.
type turn struct {
	graph   *spec.Graph
	state   spec.State
	effects []spec.Effect
	moves   []Move
	puzzled bool        // we just said that we didn't understand, so no write goes out in this event
	at      int         // the number of the sentence that runs
	replied int         // the sentence at the open question that the live model just read. A request in it replaces the question
	over    []spec.Over // what the reply before this sentence was about
	answers bool        // the sentence answered a question of the live model
	stopped bool        // a stop just took back a request, with no task open
	freed   string      // the flow whose call, or live turn, just got its answer

	word      string       // who has the word next. "" asks the open question
	asks      *spec.Asking // the question of a reply, which comes in place of the open one
	settled   bool         // they only answered a question that agrees to nothing
	forbidden bool         // they asked for a flow, and none can start

	owed     func()     // asks the open question, which comes once nothing waits
	ending   ending     // what owed is about, when no question is open
	afterYes *spec.Kept // what else the caller said next to a yes, which runs once the yes has sent its call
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
		t.startOver(silence)
		return t.heard(e)
	case spec.ToolResult:
		return t.result(e)
	case spec.LiveDone:
		return t.liveDone(e)
	case spec.Silence:
		return t.silence()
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

// result takes the answer of a tool, and then what waited for it.
func (t *turn) result(e spec.ToolResult) error {
	if i := slices.Index(t.state.Late, e.Call); i >= 0 {
		t.state.Late = slices.Delete(t.state.Late, i, i+1)
		return nil
	}
	if t.state.Pending == nil || t.state.Pending.ID != e.Call {
		return fmt.Errorf("no call %q is waiting for a result", e.Call)
	}
	t.freed = t.state.Task.Flow
	call := *t.state.Pending
	step := t.step(call.Step)
	t.state.Pending = nil
	outcome, ok := t.graph.Tools[step.Call].Outcomes.Get(e.Outcome)
	worked := ok && hasFields(outcome, e.Fields)
	t.settle(call, step, worked)
	var err error
	if worked {
		put(&t.state.Past, step.Call+"."+e.Outcome, t.state.Heard)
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

// goAhead takes what waits, as far as it goes: the sentences, then the first request once no task is open, and then the flow
// they held back. The open question comes last, when none of them asked one.
func (t *turn) goAhead() error {
	for t.state.Pending == nil && t.state.Live == nil && !t.state.Ended {
		var err error
		next, request := slices.IndexFunc(t.state.Kept, t.canRun), t.nextRequest()
		switch {
		case t.canRunHeld() && !(request >= 0 && t.state.Requests[request].At < t.state.Held[0].At):
			err = t.runHeld()
		case next >= 0 && !t.canRunHeld():
			err = t.runKept(next)
		case t.asks != nil && t.staysAsked(t.asks.Asks): // it comes before the next step, and before the live model's question
			t.backToQuestion()
			return nil
		case t.state.LiveAsked: // it hears the answer first
			return nil
		case request >= 0:
			err = t.startRequest(request, reading{kept: true, at: t.state.Requests[request].At})
		case t.isHeld():
			if err = t.walk(); err == nil && t.isHeld() && t.puzzled {
				if len(t.effects) == 0 {
					t.say(spec.LineHowHelp) // the handler has no line, and nobody may be left in silence
				}
				return nil
			}
		default:
			if t.owed != nil {
				t.backToQuestion()
			}
			return nil
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// moreToDo says that something the caller said can run now, so nothing is asked before it.
func (t *turn) moreToDo() bool {
	return t.afterYes != nil || t.canRunHeld() || slices.ContainsFunc(t.state.Kept, t.canRun) || t.nextRequest() >= 0
}

// comesFirst says that what the caller said runs before a step. What they asked for next to a yes lets the call go first. The
// call of a lookup waits for nothing, or the next sentence would find a flow that has started and did nothing yet.
func (t *turn) comesFirst(step spec.Step) bool {
	if step.Call != "" && t.isLookup(t.state.Task.Flow) {
		return false
	}
	if t.afterYes != nil && step.Call != "" {
		return slices.ContainsFunc(t.state.Kept, t.canRun)
	}
	return t.moreToDo()
}

// hasFields says that an answer has every field of its outcome, each of the right type and with a value it can have.
func hasFields(o spec.Outcome, fields map[string]any) bool {
	for name, field := range o.Fields {
		switch value := fields[name].(type) {
		case string, float64, bool:
			if field.Slot == "" || !field.Allows(value) {
				return false
			}
		case []any:
			broken := func(item any) bool {
				members, ok := item.(map[string]any)
				for key, field := range field.Each {
					ok = ok && field.Allows(members[key])
				}
				return !ok
			}
			if field.Slot != "" || slices.ContainsFunc(value, broken) {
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
		t.state.LiveAsked = false // nobody hears the answer to its question any more
	}
	t.state.Pending, t.state.Live, t.state.Kept = nil, nil, nil
}

// endSession closes the session with an End or a Handoff.
func (t *turn) endSession(last spec.Effect) {
	t.forgetCall()
	t.state.Requests = nil
	t.state.Ended = true
	t.state.Task.Waiting = spec.Waiting{}
	t.effects = append(t.effects, last)
}
