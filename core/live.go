package core

import (
	"slices"
	"strings"

	"github.com/fonoster/answr/spec"
)

// offMap runs the `off_map` handler for a sentence nobody planned, and then the rest of it.
func (t *turn) offMap(r reading) error {
	if r.live != nil {
		return t.liveFailed(*r.live)
	}
	step := t.step(t.state.Task.Waiting.Step)
	list, n := t.count(offMap, step.Handlers.OffMap, t.graph.Handlers.OffMap)
	b := list[min(n, len(list))-1]
	live := spec.LiveTurn{Rest: spec.Heard{Text: r.text, Reading: t.restOf(r)}, Backup: b.Say, Waited: r.kept}
	if b.Then == spec.ThenLive {
		t.state.Live = &live
		t.askLive(r.text)
		return nil
	}

	t.state.Reply, t.state.Answered = nil, nil
	t.puzzled = true
	inFlow := t.state.Task.Flow != ""
	switch {
	case b.Then == spec.ThenHandoff || b.Then == spec.ThenEnd:
		return t.branch(b, step)
	case b.Then == spec.ThenAsk && inFlow && !t.asksNothing(b):
		t.branchAsk(b, step)
		_, err := t.runRest(live)
		return err
	case b.Then == spec.ThenFinish && inFlow:
		t.sayIfAny(b.Say)
		if err := t.failedFinish(); err != nil {
			return err
		}
		_, err := t.runRest(live)
		return err
	}
	t.sayIfAny(b.Say)
	if ran, err := t.runRest(live); ran || err != nil {
		return err
	}
	if b.Say == "" || b.Then == spec.ThenFinish {
		t.backToQuestion()
	}
	return nil
}

func (t *turn) askLive(text string) {
	ask := spec.AskLive{Text: text}
	if flow := t.state.Task.Flow; flow != "" {
		ask.Flow = &flow
	}
	if question := t.state.Task.Waiting.Line; question != "" {
		ask.Question = &question
	}
	t.effects = append(t.effects, ask)
}

// restOf is what else a sentence off the map has. It leaves out the yes and the no, since we didn't understand it.
func (t *turn) restOf(r reading) spec.Reading {
	waiting := t.state.Task.Waiting
	rest := spec.Reading{Intents: []spec.IntentReading{}, Complete: true}
	if r.flow != "" && r.has(affirm) && (waiting.For == spec.WaitingConfirm || waiting.For == spec.WaitingOffer) {
		return rest
	}
	for _, intent := range r.Intents {
		if intent.ID == r.flow || slices.Contains(r.answers, intent.ID) {
			rest.Intents = append(rest.Intents, intent)
		}
	}
	for _, v := range r.Values {
		if v.Problem != nil && *v.Problem == spec.ProblemInvalid || (r.corrects || r.has(deny)) && t.repeatsOffer(v) {
			continue
		}
		rest.Values = append(rest.Values, v)
	}
	return rest
}

func (t *turn) repeatsOffer(v spec.ValueReading) bool {
	offered, ok := t.state.Task.Waiting.Offer[t.slotFor(v, nil)]
	return ok && v.Problem == nil && v.Value == offered
}

// runRest runs the rest of a sentence as if it was said next, except that it never accepts a question. It says if the graph
// could do something with it.
func (t *turn) runRest(live spec.LiveTurn) (bool, error) {
	if t.state.Ended {
		return true, nil
	}
	r := t.read(live.Rest)
	r.rest, r.kept = true, live.Waited
	if r.flow != "" && r.kept && !t.canRun(live.Rest) {
		t.state.Kept = append(t.state.Kept, live.Rest)
		return false, nil
	}
	if r.flow == "" && len(r.answers) == 0 && !slices.ContainsFunc(t.fit(r), t.isNew) {
		return false, nil
	}
	return true, t.reply(r)
}

// restOrQuestion goes on after the live model.
func (t *turn) restOrQuestion(live spec.LiveTurn) error {
	if ran, err := t.runRest(live); ran || err != nil {
		return err
	}
	t.backToQuestion()
	return nil
}

// liveDone takes the answer of the live model, and then the sentences that waited for it.
func (t *turn) liveDone(e spec.LiveDone) error {
	if t.state.Stale > 0 {
		t.state.Stale--
		return nil
	}
	if t.state.Live == nil {
		return errNoLive
	}
	live := *t.state.Live
	t.state.Live = nil
	if err := t.takeLive(live, e); err != nil {
		return err
	}
	return t.goAhead()
}

func (t *turn) takeLive(live spec.LiveTurn, e spec.LiveDone) error {
	switch {
	case e.Text != nil && strings.TrimSpace(*e.Text) != "":
		t.state.Reply, t.state.Answered, t.state.Helped = nil, nil, true
		t.startOver(offMap)
		t.speak(spec.Say{Text: *e.Text})
		answers := t.read(live.Rest).answers
		live.Rest.Reading.Intents = without(live.Rest.Reading.Intents, answers...)
		return t.restOrQuestion(live)
	case e.Intent != nil && t.knows(*e.Intent), e.Intent == nil && e.Values != nil:
		return t.handedBack(live, e)
	}
	return t.liveFailed(live)
}

func (t *turn) liveFailed(live spec.LiveTurn) error {
	t.state.Reply, t.state.Answered = nil, nil
	t.puzzled = true
	t.say(live.Backup)
	return t.restOrQuestion(live)
}

func (t *turn) knows(intent string) bool {
	_, ok := t.graph.Intents[intent]
	return ok || slices.Contains([]string{affirm, deny, stopTask, goodbye, repeat, thanks, greet, inform}, intent)
}

// handedBack takes the turn table with what the live model read in the sentence.
func (t *turn) handedBack(live spec.LiveTurn, e spec.LiveDone) error {
	h := live.Rest
	h.Reading.Values = slices.Clone(h.Reading.Values)
	if len(e.Values) > 0 {
		h.Reading.Values = slices.Clone(e.Values)
	}
	if e.Intent != nil && (*e.Intent == deny || *e.Intent == stopTask) {
		t.forgetUnconfirmed()
	}
	if e.Intent != nil {
		h.Reading.Intents = slices.Concat([]spec.IntentReading{{ID: *e.Intent, Confidence: 1}}, h.Reading.Intents)
	}
	if live.Waited && t.read(h).flow != "" && !t.canRun(h) {
		h.Reading.Intents = without(h.Reading.Intents, t.state.Task.Flow)
		t.state.Kept = append(t.state.Kept, h)
		t.startOver(offMap)
		t.backToQuestion()
		return nil
	}

	corrects := live.Waited && t.read(h).has(deny)
	before := len(h.Reading.Intents) + len(h.Reading.Values)
	if live.Denied {
		h.Reading.Intents = without(h.Reading.Intents, affirm)
		h.Reading.Values = slices.DeleteFunc(h.Reading.Values, t.repeatsOffer)
	}
	if live.Waited && t.state.Task.Waiting.For != "" { // that question was asked after the sentence
		h.Reading.Intents = without(h.Reading.Intents, affirm, deny)
	}
	if len(h.Reading.Intents)+len(h.Reading.Values) < before && saysNothing(h.Reading) {
		t.backToQuestion()
		return nil
	}
	r := t.read(h)
	r.live, r.kept, r.corrects, r.unnamed = &live, live.Waited, corrects, len(e.Values) == 0
	return t.reply(r)
}
