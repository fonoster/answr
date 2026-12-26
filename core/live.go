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
	waits := t.askOffMap(&r)
	rest := spec.Kept{Heard: spec.Heard{Text: r.text, Reading: t.restOf(r)}, Over: r.over, At: r.at, Given: r.given, Task: r.forTask}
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
	if b.Say == "" || b.Then == spec.ThenFinish || t.asksYes() || waits {
		t.backToQuestion()
	}
	return nil
}

// asksMore says that a sentence is a question about what we just answered, and that the answer wasn't enough.
func (t *turn) asksMore(r reading) bool {
	return r.live == nil && r.has(offMap) && len(r.answers) > 0 && r.only(append([]string{offMap, inform, thanks, greet}, r.answers...)...) &&
		!slices.ContainsFunc(r.answers, func(id string) bool { return !slices.Contains(t.state.Answered, id) })
}

// hasLive says that the live model takes sentences off the map here.
func (t *turn) hasLive() bool {
	list := t.step(t.state.Task.Waiting.Step).Handlers.OffMap
	if len(list) == 0 {
		list = t.graph.Handlers.OffMap
	}
	return slices.ContainsFunc(list, func(b spec.Branch) bool { return b.Then == spec.ThenLive })
}

// askMore gives the question to the live model. We understood it, so it doesn't count as off the map.
func (t *turn) askMore(r reading) {
	t.startOver(offMap)
	r = justAnswer(r)
	t.state.Live = &spec.LiveTurn{Waited: r.kept, More: true, Rest: spec.Kept{
		Heard: spec.Heard{Text: r.text, Reading: r.Reading}, Over: r.over, At: r.at, Given: r.given, Task: r.forTask,
	}}
	t.askLive(r.text)
}

// justAnswer is the sentence as a plain question, which gets the line of the answer.
func justAnswer(r reading) reading {
	r.Intents = without(r.Intents, offMap)
	return r
}

// askOffMap puts the request of a sentence off the map in the list. It says if it goes on waiting there.
func (t *turn) askOffMap(r *reading) bool {
	if r.flow == "" || !t.waitsForTask(r.flow) || r.has(affirm) && t.asksYes() {
		return false
	}
	asked := *r
	asked.Intents = without(r.Intents, deny, stopTask)
	waits := t.waitsAgain(asked)
	t.toRequests(r, !waits)
	if waits {
		t.noteQuestion(asked)
	}
	return waits
}

func (t *turn) askLive(text string) {
	ask := spec.AskLive{Text: text}
	if flow := t.state.Task.Flow; flow != "" {
		ask.Flow = &flow
	}
	// The offer of more help is no question that the live model has to ask again.
	if w := t.state.Task.Waiting; w.Line != "" && w.Unasked == "" && w.For != spec.WaitingCompleted {
		ask.Question = &w.Line
	}
	if t.asksItself() {
		repeats := true
		ask.Repeats = &repeats
	}
	t.effects = append(t.effects, ask)
}

// asksItself says that the question of the flow is asked after the words of the live model. A yes only counts right after the
// question that needs it, and the live model can't ask one that nobody has heard yet.
func (t *turn) asksItself() bool {
	waiting := t.state.Task.Waiting
	return t.asksYes() || waiting.Unasked != "" || t.state.Task.Flow != "" && waiting.For == ""
}

// restOf is what else a sentence off the map has. It leaves out the yes and the no, since we didn't understand it.
func (t *turn) restOf(r reading) spec.Reading {
	rest := spec.Reading{Intents: []spec.IntentReading{}, Complete: true}
	if r.flow != "" && r.has(affirm) && t.asksYes() {
		return rest
	}
	for _, intent := range r.Intents {
		if intent.ID == r.flow || r.flow == "" && intent.ID == t.state.Task.Flow || slices.Contains(r.answers, intent.ID) {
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
	r.rest, r.kept, r.at, r.given = true, live.Waited, live.Rest.At, live.Rest.Given
	if live.Waited && !(live.Rest.Task && r.flow == "") {
		t.toRequests(&r, false)
	}
	if r.flow == "" && len(r.answers) == 0 && !slices.ContainsFunc(t.fit(r), t.isNew) {
		t.learn(r)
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
	if !live.Waited {
		t.replied = live.Rest.At
	}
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
		t.state.Answered = t.read(live.Rest.Heard).answers
		rest.Intents = without(rest.Intents, t.state.Answered...)
		if t.asksItself() {
			return t.restOrQuestion(live)
		}
		_, err := t.runRest(live) // the live model already asked what comes next, in its own words
		return err
	case e.Intent != nil && t.knows(*e.Intent), e.Intent == nil && e.Values != nil:
		return t.handedBack(live, e)
	}
	return t.liveFailed(live)
}

func (t *turn) liveFailed(live spec.LiveTurn) error {
	t.state.Reply, t.state.Answered = nil, nil
	if !live.More {
		t.puzzled = true
		t.say(live.Backup)
	}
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
	t.askAgain(&k, live.Waited)
	before := len(said.Intents) + len(said.Values)
	r := t.read(k.Heard)
	r.kept, r.at = live.Waited, k.At
	if r.has(stopTask) || t.isBareNo(r) {
		t.takeBack(r)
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
	r.at, r.given, r.corrects = k.At, k.Given, corrects
	if live.Waited && !(k.Task && r.flow == "" && len(e.Values) == 0) && t.toRequests(&r, false) {
		t.startOver(offMap)
	}
	if len(r.Intents)+len(r.Values) < before && saysNothing(r.Reading) {
		if t.stopped {
			t.say(spec.LineStopped)
		}
		t.backToQuestion()
		return nil
	}
	r.live, r.kept, r.unnamed = &live, live.Waited, len(e.Values) == 0
	return t.reply(r)
}

// askAgain names the request of a sentence in it again, when what the live model found can change when it starts: a yes to the
// open question, or a no.
func (t *turn) askAgain(k *spec.Kept, waited bool) {
	i := slices.IndexFunc(t.state.Requests, func(q spec.Request) bool { return askedIn(q, k.At) })
	if r := t.read(k.Heard); i >= 0 && r.flow == "" && (!waited || r.has(deny) || r.has(stopTask)) {
		t.state.Requests[i].Now = 0
		said := &k.Heard.Reading
		said.Intents = append(slices.Clone(said.Intents), spec.IntentReading{ID: t.state.Requests[i].Flow, Confidence: 1})
	}
}

// asSaidBefore leaves out what a sentence that waited can't mean any more: a request that was carried out since, and a reply
// to a question that was asked since.
func (t *turn) asSaidBefore(k *spec.Kept) {
	said := &k.Heard.Reading
	if len(k.Over) > 0 && (t.state.Task.Flow == "" || !t.read(k.Heard).has(stopTask)) {
		*said = t.withoutOver(k.Heard, flowsOf(k.Over)...)
	}
	said.Intents = without(said.Intents, meaningless...)
	if t.state.Task.Waiting.For != "" || t.state.Task.Flow == "" && len(k.Over) > 0 {
		said.Intents = without(said.Intents, deny, goodbye)
	}
}
