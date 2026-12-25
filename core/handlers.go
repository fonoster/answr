package core

import (
	"maps"
	"slices"

	"github.com/fonoster/answr/spec"
)

// The handlers with a count, besides offMap.
const (
	toolError = "tool_error"
	refusal   = "no"
)

// count gives the closest list of a handler, and which time this is.
func (t *turn) count(handler string, own, graph []spec.Branch) ([]spec.Branch, int) {
	if t.state.Handled == nil {
		t.state.Handled = map[string]int{}
	}
	t.state.Handled[handler]++
	t.moves = append(t.moves, Move{Flow: t.state.Task.Flow, Handler: handler, Time: t.state.Handled[handler]})
	if len(own) == 0 {
		own = graph
	}
	return own, t.state.Handled[handler]
}

func (t *turn) startOver(handler string) { delete(t.state.Handled, handler) }

// failed runs the `tool_error` handler. Without a call, it never went out.
func (t *turn) failed(step spec.Step, call *spec.PendingCall) error {
	list, n := t.count(toolError, step.Handlers.ToolError, t.graph.Handlers.ToolError)
	canRetry := call != nil && n <= len(list) && !(t.isWrite(step) && call.Objected)
	for _, b := range list[min(n, len(list))-1:] {
		switch {
		case b.Then != spec.ThenRetry:
			return t.setback(b, step)
		case canRetry:
			t.sayIfAny(b.Say)
			t.send(*call)
			return nil
		}
	}
	return t.failedFinish()
}

// setback does what a handler says when a call failed, or in place of a write the caller said no to. No question is open
// then, so to stay is to wait for a change.
func (t *turn) setback(b spec.Branch, step spec.Step) error {
	switch b.Then {
	case spec.ThenStay, spec.ThenLive:
		b.Then, b.Clear = spec.ThenAsk, nil
	case spec.ThenFinish:
		t.sayIfAny(b.Say)
		return t.failedFinish()
	}
	if b.Then == spec.ThenAsk && t.asksNothing(b) {
		return t.failedFinish()
	}
	return t.branch(b, step)
}

// asksNothing says that an `ask` has no line, and nothing to clear in this flow.
func (t *turn) asksNothing(b spec.Branch) bool {
	return b.Say == "" && !slices.ContainsFunc(b.Clear, t.collects)
}

// failedFinish leaves a flow that didn't work out. Only what outlives any flow, such as a name, is passed on.
func (t *turn) failedFinish() error {
	done := t.state.Task
	t.markOver(done.Flow, true)
	if t.state.Aside != nil {
		return t.goOn(t.goBack(t.lasting(done.Slots), 0))
	}
	if !t.isLookup(done.Flow) {
		t.forgetUnconfirmed(0)
	}
	t.drop()
	t.completed(afterTask)
	return nil
}

// noteNo keeps a no that isn't about a question: it is about the write that comes next, also when a lookup interrupted it.
func (t *turn) noteNo(r reading) {
	if !r.has(deny) {
		return
	}
	if flow := t.state.Task.Flow; flow != "" && !t.isLookup(flow) {
		t.state.Task.Refused = max(t.state.Task.Refused, r.at)
	}
	if aside := t.state.Aside; r.kept && aside != nil {
		aside.Refused = max(aside.Refused, r.at)
	}
}

// refuse runs the `no` handler in place of a write.
func (t *turn) refuse(step spec.Step) error {
	b := t.noHandler(step)
	if b.Then == spec.ThenFinish && b.Say != "" {
		return t.branch(b, step)
	}
	return t.setback(b, step)
}

func (t *turn) noHandler(step spec.Step) spec.Branch {
	list, n := t.count(refusal, step.Handlers.No, t.graph.Handlers.No)
	return list[min(n, len(list))-1]
}

// isUnsure finds a write with the same tool and arguments that ended in an error.
func (t *turn) isUnsure(tool string, arguments spec.Values) (string, bool) {
	i := slices.IndexFunc(t.state.Unsure, func(c spec.PendingCall) bool {
		return c.Tool == tool && maps.Equal(c.Arguments, arguments)
	})
	if i < 0 {
		return "", false
	}
	return t.state.Unsure[i].ID, true
}

// settle keeps or forgets the id of a call, by whether the tool gave an outcome of its own.
func (t *turn) settle(call spec.PendingCall, step spec.Step, worked bool) {
	t.state.Unsure = slices.DeleteFunc(t.state.Unsure, func(c spec.PendingCall) bool { return c.ID == call.ID })
	if !worked && t.isWrite(step) {
		t.state.Unsure = append(t.state.Unsure, call)
	}
	if len(t.state.Unsure) == 0 {
		t.state.Unsure = nil
	}
}
