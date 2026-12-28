package core

import (
	"slices"
	"strings"

	"github.com/fonoster/answr/spec"
)

// offMap runs the `off_map` handler for a sentence nobody planned, or with a part that we didn't understand. A live model gets the
// entire sentence. Without one, what we did understand is taken first.
func (t *turn) offMap(r reading) error {
	if r.live != nil {
		return t.liveFailed(*r.live)
	}
	step := t.step(t.state.Task.Waiting.Step)
	own := step.Handlers.OffMap
	if t.nextOffMap(own).Then == spec.ThenLive {
		return t.offMapLive(r, own)
	}
	if t.isClearYes(r) {
		r.Intents, r.Values = without(r.Intents, offMap), t.restOf(r).Values
		return t.before(r, func() (bool, error) { return true, t.reply(r) })
	}
	list, n := t.count(offMap, own, t.graph.Handlers.OffMap)
	b := list[min(n, len(list))-1]
	waits := t.askOffMap(&r)
	rest := spec.LiveTurn{Rest: t.keptRest(r), Waited: r.kept}

	if !r.goesOn {
		t.state.Reply, t.state.Answered = nil, nil
	}
	t.puzzled = true
	inFlow := t.state.Task.Flow != ""
	switch {
	case b.Then == spec.ThenHandoff || b.Then == spec.ThenEnd:
		return t.branch(b, step)
	case b.Then == spec.ThenAsk && inFlow && !t.asksNothing(b):
		t.branchAsk(b, step)
		_, err := t.runRest(rest)
		return err
	case b.Then == spec.ThenFinish && inFlow:
		t.sayIfAny(b.Say)
		if err := t.failedFinish(); err != nil {
			return err
		}
		_, err := t.runRest(rest)
		return err
	}
	t.missed(b.Say)
	if ran, err := t.runRest(rest); ran || err != nil {
		return err
	}
	if b.Say == "" || b.Then == spec.ThenFinish || t.asksYes() || waits {
		t.backToQuestion()
	}
	return nil
}

// isClearYes says that a sentence agrees to the open question, and that only something next to the yes wasn't understood:
// "yes, please. And what time do they come?". The reader gives no yes when it comes with a condition.
func (t *turn) isClearYes(r reading) bool {
	return r.has(offMap) && r.has(affirm) && !r.has(deny) && !r.has(stopTask) && !r.has(goodbye) && r.flow == "" && t.accepts(r, t.fit(r))
}

// nextOffMap is the branch that the handler has for the next sentence off the map.
func (t *turn) nextOffMap(own []spec.Branch) spec.Branch {
	if len(own) == 0 {
		own = t.graph.Handlers.OffMap
	}
	return own[min(t.state.Handled[offMap], len(own)-1)]
}

// goesLive says that the live model gets this sentence, since we didn't understand all of it. Until it answers, nothing of the
// sentence is taken, and the open question stays as it is.
func (t *turn) goesLive(r reading) bool {
	if r.live != nil || r.rest {
		return false
	}
	return t.state.LiveAsked && !r.kept || // or it was said before the live model asked
		r.has(offMap) && !t.asksMore(r) && t.nextOffMap(t.step(t.state.Task.Waiting.Step).Handlers.OffMap).Then == spec.ThenLive
}

// offMapLive gives the live model the entire sentence. Nothing of it is taken first, so the reply has one author.
func (t *turn) offMapLive(r reading, own []spec.Branch) error {
	list, n := t.count(offMap, own, t.graph.Handlers.OffMap)
	b := list[min(n, len(list))-1]
	t.giveWord(b.Next)
	t.askLive(r, spec.LiveTurn{Rest: t.keptRest(r), Backup: b.Say})
	return nil
}

// before takes a part of a sentence, and puts what we didn't understand of it behind that, once a call has its result. It does
// nothing when that part was nothing.
func (t *turn) before(r reading, take func() (bool, error)) error {
	return t.beforePart(r, spec.Reading{Intents: []spec.IntentReading{{ID: offMap, Confidence: 1}}, Complete: true, Remark: r.Remark}, take)
}

// beforePart is before, for any part of the sentence.
func (t *turn) beforePart(r reading, left spec.Reading, take func() (bool, error)) error {
	part := spec.Kept{Heard: spec.Heard{Text: r.text, Reading: left}, Over: r.over, At: r.at, Given: r.given, Part: true}
	t.afterYes = &part
	took, err := take()
	if took && !t.state.Ended {
		t.state.Kept = slices.Concat([]spec.Kept{part}, t.state.Kept)
	}
	t.afterYes = nil
	return err
}

func (t *turn) keptRest(r reading) spec.Kept {
	return spec.Kept{Heard: spec.Heard{Text: r.text, Reading: t.restOf(r)}, Over: r.over, At: r.at, Given: r.given, Task: r.forTask}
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
	t.askLive(r, spec.LiveTurn{More: true, Rest: spec.Kept{Heard: spec.Heard{Text: r.text, Reading: r.Reading}}})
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

// askLive gives a sentence to the live model, which says one piece of the reply: after what was said, and before the question of
// the program.
func (t *turn) askLive(r reading, live spec.LiveTurn) {
	live.Rest.Over, live.Rest.At, live.Rest.Given, live.Rest.Task, live.Rest.Part = r.over, r.at, r.given, r.forTask, t.goesOn(r)
	live.Rest.Heard.Reading.Remark = r.Remark
	live.Waited, live.Task = r.kept, t.owed != nil && t.ending == afterTask && t.state.Task.Flow == ""
	live.Next, live.Asks = t.word, t.asks
	live.Denied = r.has(deny) || r.has(stopTask) || r.has(affirm) && t.asksYes() || t.state.LiveAsked && !r.kept // none of these agrees to our question
	t.state.Live = &live
	ask := spec.AskLive{Text: r.text}
	if flow := t.state.Task.Flow; flow != "" {
		ask.Flow = &flow
	}
	if live.Rest.Part {
		for _, said := range t.state.Reply {
			ask.Said = append(ask.Said, said.Text)
		}
	}
	if asks := t.asksAfter(); asks != "" {
		ask.Asks = &asks
	}
	t.effects = append(t.effects, ask)
}

// asksAfter is what will be said right after the words of the live model. It runs them, since that can also be the next step of
// the flow, or a request that waits.
func (t *turn) asksAfter() string {
	then := &turn{graph: t.graph, state: t.state.Clone()}
	then.state.Stale = 0
	text := "."
	if err := then.liveDone(spec.LiveDone{Text: &text}); err != nil {
		return ""
	}
	var said []string
	for _, effect := range then.effects[1:] {
		say, ok := effect.(spec.Say)
		if !ok {
			break
		}
		said = append(said, say.Text)
	}
	return strings.Join(said, " ")
}

// restOf is what else a sentence off the map has. It leaves out the yes and the no, since we didn't understand it.
func (t *turn) restOf(r reading) spec.Reading {
	rest := spec.Reading{Intents: []spec.IntentReading{}, Complete: true}
	if r.flow != "" && r.has(affirm) && t.asksYes() {
		return rest
	}
	for _, intent := range r.Intents {
		if t.graph.Intents[intent.ID].Kind == spec.KindFlow && (r.flow != "" || intent.ID == t.state.Task.Flow) || slices.Contains(r.answers, intent.ID) {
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
	t.answers, t.state.LiveAsked = t.state.LiveAsked, false
	t.state.Live, t.word, t.asks = nil, live.Next, live.Asks
	if !live.Waited {
		t.replied = live.Rest.At
	}
	if err := t.takeLive(live, e); err != nil {
		return err
	}
	return t.goAhead()
}

func (t *turn) takeLive(live spec.LiveTurn, e spec.LiveDone) error {
	if e.Intent != nil && *e.Intent == repeat && e.Text != nil && strings.TrimSpace(*e.Text) != "" {
		e.Intent = nil // the open question comes after its words anyway
	}
	handsBack := e.Intent != nil && t.knows(*e.Intent) || e.Intent == nil && e.Values != nil
	if handsBack && e.Text != nil && strings.TrimSpace(*e.Text) != "" { // its answer to what the task isn't about
		if !live.Rest.Part {
			t.state.Reply, t.state.Answered = nil, nil
		}
		t.speak(spec.Say{Text: *e.Text})
		live.Rest.Part, live.Denied = true, true // the open question comes after its words, so it can't have a yes yet
		return t.handedBack(live, e)
	}
	if live.Task {
		t.owed, t.ending = func() { t.completed(afterTask) }, afterTask
	}
	part := live.Rest.Part && len(t.state.Reply) > 0
	switch {
	case e.Text != nil && (part || strings.TrimSpace(*e.Text) != ""):
		if !part {
			t.state.Reply, t.state.Answered = nil, nil
		}
		t.state.Helped = true
		t.startOver(offMap)
		if strings.TrimSpace(*e.Text) != "" { // or there is nothing to add
			t.speak(spec.Say{Text: *e.Text})
		}
		t.state.Answered = append(t.state.Answered, t.read(live.Rest.Heard).answers...)
		if e.Asks {
			t.state.LiveAsked, t.owed = true, nil
			return nil
		}
		t.backToQuestion()
		return nil
	case handsBack:
		return t.handedBack(live, e)
	}
	return t.liveFailed(live)
}

func (t *turn) liveFailed(live spec.LiveTurn) error {
	t.dropRefused(&live.Rest)
	if !live.Rest.Part {
		t.state.Reply, t.state.Answered = nil, nil
	}
	if !live.More && !live.Rest.Heard.Reading.Remark { // nobody says that they missed a remark
		t.puzzled = true
		t.missed(live.Backup)
	}
	return t.restOrQuestion(live)
}

// dropRefused takes the requests out of a sentence of the live model when the caller has said no since. They don't start.
func (t *turn) dropRefused(k *spec.Kept) {
	if slices.ContainsFunc(t.state.Kept, func(k spec.Kept) bool { r := t.read(k.Heard); return r.has(deny) || r.has(stopTask) }) {
		said := &k.Heard.Reading
		said.Intents = slices.DeleteFunc(slices.Clone(said.Intents), func(i spec.IntentReading) bool { return t.graph.Intents[i.ID].Kind == spec.KindFlow })
	}
}

// missed says that there was something we didn't understand. After "you're all set", that is only the other thing they said.
func (t *turn) missed(line string) {
	if len(t.state.Reply) == 0 {
		t.sayIfAny(line)
	} else if _, ok := t.graph.Lines[spec.LineMissed]; ok {
		t.say(spec.LineMissed)
	}
}

func (t *turn) knows(intent string) bool {
	_, ok := t.graph.Intents[intent]
	return ok || slices.Contains([]string{affirm, deny, stopTask, goodbye, repeat, thanks, greet, inform}, intent)
}

// handedBack takes the turn table with what the live model read in the sentence. That belongs to the moment it was said.
func (t *turn) handedBack(live spec.LiveTurn, e spec.LiveDone) error {
	k := live.Rest
	said := &k.Heard.Reading
	names := e.Intent != nil && (t.graph.Intents[*e.Intent].Kind == spec.KindFlow || *e.Intent == stopTask)
	if f := t.read(k.Heard).flow; f != "" && names && *e.Intent != f {
		said.Values = nil // they were for the request that we heard, and not for this
	}
	heard := e.Intent != nil && slices.ContainsFunc(said.Intents, func(i spec.IntentReading) bool { return i.ID == *e.Intent })
	said.Intents = slices.DeleteFunc(slices.Clone(said.Intents), func(i spec.IntentReading) bool { // what the live model said or named wins
		kind := t.graph.Intents[i.ID].Kind
		return e.Text != nil && kind == spec.KindAnswer || names && kind == spec.KindFlow && !heard || e.Intent != nil && i.ID == *e.Intent
	})
	if len(e.Values) > 0 {
		said.Values = e.Values
	}
	if e.Intent != nil {
		said.Intents = slices.Concat([]spec.IntentReading{{ID: *e.Intent, Confidence: 1}}, said.Intents)
	}
	named := len(said.Intents)
	refused := func(k spec.Kept) bool { r := t.read(k.Heard); return t.isBareNo(r) || r.has(stopTask) }
	if !names || *e.Intent != t.state.Task.Flow && t.isUnconfirmed(*e.Intent) && slices.ContainsFunc(t.state.Kept, refused) {
		t.dropRefused(&k) // a request with a confirm asks before it writes
	}
	refusals := named - len(said.Intents) // we did understand those
	if said.Values = slices.Clone(said.Values); refusals > 0 {
		said.Values = nil // they were for the request
	}
	t.askAgain(&k, live.Waited)
	before := len(said.Intents) + len(said.Values) + refusals
	if t.answers {
		said.Intents = without(said.Intents, affirm, deny)
	}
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
		if !live.Rest.Part {
			t.state.Reply, t.state.Answered = nil, nil
		}
		if t.stopped {
			t.say(spec.LineStopped)
		}
		t.backToQuestion()
		return nil
	}
	r.live, r.kept, r.goesOn, r.unnamed = &live, live.Waited, live.Rest.Part, len(e.Values) == 0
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
