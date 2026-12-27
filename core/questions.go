package core

import (
	"slices"

	"github.com/fonoster/answr/spec"
)

// isOffer says that a yes to the question of a reply starts a flow. Nothing is lost when nobody answers it, so it doesn't come back.
func (t *turn) isOffer(asks spec.Asks) bool { return t.graph.Intents[asks.Yes].Kind == spec.KindFlow }

// bring takes the question that comes with a reply, unless the same sentence already has its answer.
func (t *turn) bring(asks spec.Asks, offer spec.Values) {
	if t.isOffer(asks) {
		t.asks = &spec.Asking{Asks: asks, Offer: offer}
		return
	}
	said := func(id string) bool { at, ok := t.state.Past[id]; return ok && at == t.state.Heard }
	i := t.openQuestion(asks.Line)
	if said(asks.Yes) || said(asks.No) || i < 0 && asks.Again == "" && t.state.Times[asks.Line] > 0 {
		return
	}
	if i >= 0 {
		t.state.Questions = slices.Delete(t.state.Questions, i, i+1)
	}
	t.state.Questions = append(t.state.Questions, spec.Question{Asks: asks})
}

// openQuestion finds the question with this line among those without an answer, or gives -1.
func (t *turn) openQuestion(line string) int {
	return slices.IndexFunc(t.state.Questions, func(q spec.Question) bool { return q.Asks.Line == line })
}

func (t *turn) needsAnswer() bool { return len(t.state.Questions) > 0 }

// settles takes out the questions that an intent answers.
func (t *turn) settles(id string) {
	t.state.Questions = slices.DeleteFunc(t.state.Questions, func(q spec.Question) bool { return id == q.Asks.Yes || id == q.Asks.No })
}

// askOpen asks the last question without an answer. After a reply that leaves the word to the caller it comes back once, as a
// confirm does, and then waits until they come back to it. It says if there is one.
func (t *turn) askOpen() bool {
	if !t.needsAnswer() {
		return false
	}
	t.asks = nil // an offer has to wait for it
	q := &t.state.Questions[len(t.state.Questions)-1]
	if room := t.word == spec.NextRoom; q.Asked && len(t.state.Reply) > 0 && (t.word == spec.NextHold || room && q.Back) {
		t.reopen(q.Asks)
		return true
	} else if room {
		q.Back = q.Asked
	}
	q.Asked = true
	if w := t.state.Task.Waiting; w.For == spec.WaitingQuestion && w.Line == q.Asks.Line {
		t.sayAgain()
	} else {
		t.askInstead(q.Asks.Line, q.Asks.Again, spec.Waiting{Yes: q.Asks.Yes, No: q.Asks.No})
	}
	return true
}

// asksFirst asks a question without an answer before the next step of the flow, which goes on after the answer. A flow that only
// passes the call to a person doesn't wait for it.
func (t *turn) asksFirst() bool {
	if !t.needsAnswer() || t.handsOver(t.state.Task.Flow) {
		return false
	}
	t.hold()
	return t.askOpen()
}

// handsOver says that a flow asks for nothing and can end in a handoff.
func (t *turn) handsOver(flow string) bool {
	steps := t.graph.Flows[flow].Steps
	asks := func(s spec.Step) bool { return s.Collect != "" || s.Confirm != "" }
	hands := func(s spec.Step) bool {
		for _, b := range s.On {
			if b.Then == spec.ThenHandoff {
				return true
			}
		}
		return false
	}
	return !slices.ContainsFunc(steps, asks) && slices.ContainsFunc(steps, hands)
}

// forgetQuestions drops the questions without an answer. What was open before them is open again.
func (t *turn) forgetQuestions() {
	if w := t.state.Task.Waiting; w.For == spec.WaitingQuestion && t.openQuestion(w.Line) >= 0 {
		t.popQuestion()
	}
	t.state.Questions = nil
}

// popQuestion opens again what a question was asked in place of.
func (t *turn) popQuestion() {
	instead := t.state.Task.Waiting.Instead
	if t.state.Task.Waiting = (spec.Waiting{}); instead != nil {
		t.state.Task.Waiting = *instead
	}
}

// keepQuestion ends an event. A question without an answer is what we wait for, whatever else was said, and a yes is only to it
// when it was the last thing that the caller heard.
func (t *turn) keepQuestion() {
	if t.state.Ended {
		t.state.Questions = nil
	}
	if !t.needsAnswer() || t.state.Pending != nil {
		return
	}
	q := &t.state.Questions[len(t.state.Questions)-1]
	t.reopen(q.Asks)
	if t.state.Live == nil && len(t.effects) > 0 && len(t.state.Reply) > 0 {
		last := t.state.Reply[len(t.state.Reply)-1].Line
		q.Room = !t.isLine(last, q.Asks.Line) && (q.Asks.Again == "" || !t.isLine(last, q.Asks.Again))
	}
}

// reopen waits for the answer to a question without asking it, unless one that needs an answer is open.
func (t *turn) reopen(asks spec.Asks) {
	open := t.state.Task.Waiting
	if open.For == spec.WaitingQuestion && t.openQuestion(open.Line) >= 0 {
		return
	}
	w := t.question(spec.WaitingQuestion, spec.Step{}, asks.Line, asks.Again)
	w.Yes, w.No, w.Instead = asks.Yes, asks.No, open.Instead
	if open.For != "" && open.For != spec.WaitingQuestion {
		w.Instead = &open
	}
	t.state.Task.Waiting = w
}

// comesBack says that the open question is asked again after any other line, so that a yes is never to that line.
func (t *turn) comesBack() bool { return t.asksYes() || t.needsAnswer() }
