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
	rest := spec.Kept{Heard: spec.Heard{Text: r.text, Reading: t.restOf(r)}, Over: r.over, At: r.at, Given: r.given, Task: r.forTask, Now: r.now}
	live := spec.LiveTurn{Rest: rest, Backup: b.Say, Waited: r.kept}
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
	if b.Say == "" || b.Then == spec.ThenFinish || t.asksYes() {
		t.backToQuestion()
	}
	return nil
}

func (t *turn) askLive(text string) {
	ask := spec.AskLive{Text: text}
	if flow := t.state.Task.Flow; flow != "" {
		ask.Flow = &flow
	}
	if question := t.state.Task.Waiting.Line; question != "" && t.state.Task.Waiting.Unasked == "" {
		ask.Question = &question
	}
	t.effects = append(t.effects, ask)
}

// restOf is what else a sentence off the map has. It leaves out the yes and the no, since we didn't understand it.
func (t *turn) restOf(r reading) spec.Reading {
	rest := spec.Reading{Intents: []spec.IntentReading{}, Complete: true}
	if r.flow != "" && r.has(affirm) && t.asksYes() {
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
	r := t.read(live.Rest.Heard)
	r.rest, r.kept, r.at, r.given, r.now = true, live.Waited, live.Rest.At, live.Rest.Given, live.Rest.Now
	if live.Waited && !(live.Rest.Task && r.flow == "") {
		t.toRequests(&r)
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
	t.freed = t.state.Task.Flow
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
		rest := &live.Rest.Heard.Reading
		rest.Intents = without(rest.Intents, t.read(live.Rest.Heard).answers...)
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

// handedBack takes the turn table with what the live model read in the sentence. That belongs to the moment it was said.
func (t *turn) handedBack(live spec.LiveTurn, e spec.LiveDone) error {
	k := live.Rest
	said := &k.Heard.Reading
	if len(e.Values) > 0 {
		said.Values = e.Values
	}
	if e.Intent != nil {
		said.Intents = slices.Concat([]spec.IntentReading{{ID: *e.Intent, Confidence: 1}}, said.Intents)
	}
	said.Values = slices.Clone(said.Values)
	t.takeBack(&k)
	before := len(said.Intents) + len(said.Values)
	r := t.read(k.Heard)
	r.kept, r.at = live.Waited, k.At
	if r.has(stopTask) || r.isBareNo() {
		t.forgetUnconfirmed(&r)
		said.Values = r.Values
	}
	t.noteNo(r)

	if live.Denied {
		said.Intents = without(said.Intents, affirm)
		said.Values = slices.DeleteFunc(said.Values, t.repeatsOffer)
	}
	if live.Waited {
		t.asSaidBefore(&k)
	}
	corrects := live.Waited && r.has(deny)
	r = t.read(k.Heard)
	r.at, r.given, r.now = k.At, k.Given, corrects || k.Now
	if live.Waited && !(k.Task && r.flow == "" && len(e.Values) == 0) && t.toRequests(&r) {
		t.startOver(offMap)
	}
	if len(r.Intents)+len(r.Values) < before && saysNothing(r.Reading) {
		t.backToQuestion()
		return nil
	}
	r.live, r.kept, r.corrects, r.unnamed = &live, live.Waited, corrects, len(e.Values) == 0
	return t.reply(r)
}

// asSaidBefore leaves out what a sentence that waited can't mean any more: a request that was carried out since, and a reply
// to a question that was asked since.
func (t *turn) asSaidBefore(k *spec.Kept) {
	said := &k.Heard.Reading
	if len(k.Over) > 0 && (t.state.Task.Flow == "" || !t.read(k.Heard).has(stopTask)) {
		*said = t.withoutOver(k.Heard, k.Over...)
	}
	said.Intents = without(said.Intents, meaningless...)
	if t.state.Task.Waiting.For != "" || t.state.Task.Flow == "" && len(k.Over) > 0 {
		said.Intents = without(said.Intents, deny, goodbye)
	}
}
