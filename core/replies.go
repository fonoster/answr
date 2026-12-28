package core

import (
	"maps"
	"slices"
	"strings"

	"github.com/fonoster/answr/spec"
)

// words are who has the word after a reply, from the weakest. The strongest of a turn counts.
var words = []string{"", spec.NextRoom, spec.NextAsk, spec.NextHold, spec.NextEnd}

func (t *turn) giveWord(next string) {
	if slices.Index(words, next) > slices.Index(words, t.word) {
		t.word = next
	}
}

// fits says that something is said at this moment. A question only looks at the last turn, and at what an intent did to its slot.
func (t *turn) fits(m spec.Moment, question bool, slot string) bool {
	is := func(name string) bool { return t.isSo(name, question, slot) }
	return (m.At == nil || slices.ContainsFunc(m.At, is)) && !slices.ContainsFunc(m.Not, is)
}

func (t *turn) isSo(name string, question bool, slot string) bool {
	if known, ok := strings.CutPrefix(name, spec.SlotKnown); ok {
		return t.has(known)
	}
	if t.graph.Intents[name].Kind == spec.KindFlow {
		return t.state.Task.Flow == name || t.isAside(name)
	}
	at, ok := t.state.Past[name]
	return ok && (!question || at == t.state.Heard || t.state.About[slot] == name)
}

func (t *turn) has(slot string) bool {
	_, filled := t.state.Task.Slots[slot]
	_, known := t.state.Known[slot]
	return filled || known
}

// caseOf is the line to say in place of one, at this moment.
func (t *turn) caseOf(line string) string {
	cases := t.graph.Lines[line].Cases
	if cases == nil {
		return line
	}
	slot, question := t.asksFor(line)
	for _, other := range cases {
		if t.fits(other.Moment, question, slot) && t.canSay(other.Line) {
			return other.Line
		}
	}
	return line
}

// asksFor is the slot that a line asks for, and if it is the question of a step.
func (t *turn) asksFor(line string) (slot string, question bool) {
	asks := func(s spec.Step) bool { return slices.Contains([]string{s.Ask, s.Again, s.Confirm}, line) }
	if step := t.find(asks); step.ID != "" {
		return step.Collect, true
	}
	for _, flow := range t.graph.Flows {
		question = question || slices.ContainsFunc(flow.Steps, asks)
	}
	return "", question
}

func (t *turn) canSay(line string) bool {
	return !slices.ContainsFunc(slotsIn(t.graph.Lines[line].Text), func(slot string) bool { _, ok := t.state.Task.Slots[slot]; return !ok })
}

// replyTo is the first reply to an intent that fits, or nil.
func (t *turn) replyTo(id string) *spec.Reply {
	replies := t.graph.Intents[id].Replies
	for i, r := range replies {
		always := i == len(replies)-1 && r.At == nil && r.Not == nil
		if always || t.fits(r.Moment, false, "") && t.canSay(r.Line) {
			return &r
		}
	}
	return nil
}

// sayReply says the reply to an intent, and does what comes with it.
func (t *turn) sayReply(id string) {
	r := t.replyTo(id)
	if r == nil {
		return
	}
	t.sayTimes(r.Line, r.Again)
	t.use(id, r)
}

// sayTimes says a line, or the other one from the second time on.
func (t *turn) sayTimes(line, again string) {
	put(&t.state.Times, line, t.state.Times[line]+1)
	if t.state.Times[line] > 1 && again != "" && t.canSay(again) {
		line = again
	}
	t.say(line)
}

// use does what comes with a reply, whoever words it.
func (t *turn) use(id string, r *spec.Reply) {
	for slot, value := range r.Offer {
		if _, ok := t.state.Task.Slots[slot]; !ok {
			put(&t.state.Fitting, slot, value)
			put(&t.state.About, slot, id)
		}
	}
	if r.Asks != nil && !(t.asks != nil && t.staysAsked(t.asks.Asks) && t.graph.Intents[r.Asks.Yes].Kind == spec.KindFlow) { // an offer doesn't replace a question that stays open
		t.asks = &spec.Asking{Asks: *r.Asks, Offer: r.Offer}
	}
	if t.giveWord(r.Next); r.Next == spec.NextHold && t.state.Task.Flow != "" {
		t.state.Task.Hold = id
	}
}

// note keeps what a sentence says for the rest of the call, and takes what it says out of what is known.
func (t *turn) note(r reading) {
	for _, intent := range r.Intents {
		id := intent.ID
		i, ok := t.graph.Intents[id]
		if !ok || id == offMap {
			continue
		}
		put(&t.state.Past, id, t.state.Heard)
		if len(i.Clears) > 0 && !t.state.Task.Cleared[id] {
			t.clear(id, i.Clears)
			put(&t.state.Task.Cleared, id, true)
			if t.state.Aside != nil {
				put(&t.state.Aside.Cleared, id, true)
			}
		}
		if i.Drops != nil && t.state.Dropped != id {
			t.state.Dropped, t.state.Requests, t.state.Held = id, nil, nil
			t.drop()
		}
	}
}

// clear empties slots that are about somebody or something else from now on. The flow then walks again.
func (t *turn) clear(id string, slots []string) {
	for _, slot := range slots {
		if _, ok := t.state.Task.Slots[slot]; ok {
			t.walkFrom(slot)
		}
		delete(t.state.Task.Slots, slot)
		delete(t.state.Known, slot)
		if t.state.Aside != nil {
			delete(t.state.Aside.Slots, slot)
		}
		put(&t.state.Cut, slot, true)
		put(&t.state.About, slot, id)
		for i, k := range t.state.Held {
			if k.At < t.at {
				t.state.Held[i].Heard.Reading.Values = slices.DeleteFunc(slices.Clone(k.Heard.Reading.Values), func(v spec.ValueReading) bool {
					return v.Entity == t.graph.Slots[slot].Entity && (v.Slot == nil || *v.Slot == slot)
				})
			}
		}
	}
}

// walkFrom makes the flow walk again after this sentence, because a slot it collects changes by itself. The offer of a tool stays
// open: its call would only go out once more.
func (t *turn) walkFrom(slot string) {
	w := t.state.Task.Waiting
	if t.needsAnswer() {
		t.state.Task.Waiting.Instead = nil // so it walks after the answer
		return
	}
	if w.For != "" && t.collects(slot) && (w.For != spec.WaitingOffer || t.step(w.Step).Call == "") {
		t.hold()
		t.state.Task.Before = &w
	}
}

// inherit gives the slots with a `from` the value of the other slot, when they have none of their own.
func (t *turn) inherit() {
	for id, slot := range t.graph.Slots {
		if _, filled := t.state.Task.Slots[id]; slot.From == "" || filled || t.state.Cut[id] || t.state.Task.Own[id] {
			continue
		}
		value, ok := t.state.Task.Slots[slot.From]
		if !ok {
			value, ok = t.state.Known[slot.From]
		}
		if ok {
			put(&t.state.Task.Slots, id, value)
		}
	}
}

// inDanger takes the requests out of a sentence after an intent that drops them, or next to it.
func (t *turn) inDanger(r reading) reading {
	drops := func(i spec.IntentReading) bool { return t.graph.Intents[i.ID].Drops != nil }
	if d := t.graph.Intents[t.state.Dropped].Drops; d != nil && slices.ContainsFunc(r.Intents, func(i spec.IntentReading) bool { return slices.Contains(d.Until, i.ID) }) {
		t.state.Dropped = ""
	}
	if t.state.Dropped == "" && !slices.ContainsFunc(r.Intents, drops) {
		return r
	}
	left := slices.DeleteFunc(slices.Clone(r.Intents), func(i spec.IntentReading) bool { return t.graph.Intents[i.ID].Kind == spec.KindFlow })
	if len(left) < len(r.Intents) {
		r.Intents, r.Values, r.flow = left, nil, ""
		t.forbidden = t.state.Dropped != ""
	}
	return r
}

// sayDanger says once more what is important now.
func (t *turn) sayDanger() {
	if replies := t.graph.Intents[t.state.Dropped].Replies; replies != nil {
		last := replies[len(replies)-1]
		if last.Again == "" {
			last.Again = last.Line
		}
		t.say(last.Again)
	}
}

// liveAnswers are the answers of a sentence that the live model has to decide.
func (t *turn) liveAnswers(r reading) []string {
	if r.rest || r.live != nil {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(r.answers), func(id string) bool {
		reply := t.replyTo(id)
		return reply == nil || !reply.Live
	})
}

// answerLive gives the entire sentence to the live model, since one of its answers is for the live model to decide.
func (t *turn) answerLive(r reading, live []string) error {
	t.startOver(offMap)
	for _, id := range live {
		reply := t.replyTo(id)
		if t.use(id, reply); reply.Next == "" {
			t.giveWord(spec.NextRoom)
		}
	}
	t.askLive(r, spec.LiveTurn{More: true, Rest: spec.Kept{Heard: spec.Heard{Text: r.text, Reading: r.Reading}}})
	return nil
}

// answered reads a yes or a no to a question that a reply asked as the intent it stands for. Anything else leaves that question,
// and the one before it is open again.
func (t *turn) answered(r reading) reading {
	q := t.state.Task.Waiting
	if q.For != spec.WaitingQuestion || len(r.Values) == 0 && (r.has(offMap) || r.only(repeat, greet, inform)) {
		return r
	}
	if t.staysOpen(r) {
		return r // it comes back, as the question of a step does
	}
	t.state.Task.Waiting = spec.Waiting{}
	if w := q.Instead; w != nil {
		t.state.Task.Waiting = *w
	}
	means := ""
	switch {
	case r.has(deny), r.has(q.No):
		if means = q.No; q.Back && means == "" {
			means = t.state.Task.Hold
		}
	case r.has(affirm), r.has(q.Yes) && t.graph.Intents[q.Yes].Kind != spec.KindFlow:
		if means = q.Yes; q.Back {
			t.state.Task.Hold = ""
		}
		if t.graph.Intents[means].Kind == spec.KindFlow {
			t.state.Carried = maps.Clone(t.state.Carried)
			for slot, value := range q.Offer {
				put(&t.state.Carried, slot, value)
			}
		}
	default:
		return r
	}
	said := r.Reading
	said.Intents = without(said.Intents, affirm, deny, inform)
	if means != "" {
		said.Intents = append([]spec.IntentReading{{ID: means, Confidence: 1}}, without(said.Intents, means)...)
	}
	n := t.read(spec.Heard{Text: r.text, Reading: said})
	r.Reading, r.flow, r.answers = n.Reading, n.flow, n.answers
	if q.Stays && t.moreToDo() {
		r = t.holdBack(r) // behind what waits
	}
	t.settled = saysNothing(r.Reading)
	return r
}

// staysOpen says that a question of a reply is open, and that a sentence isn't its answer.
func (t *turn) staysOpen(r reading) bool {
	q := t.state.Task.Waiting
	offers := t.graph.Intents[q.Yes].Kind == spec.KindFlow && (r.flow != "" || len(r.Values) > 0) // they go on without the offer
	return q.Stays && !offers && !r.has(deny) && !r.has(affirm) && !r.has(stopTask) && !r.has(q.Yes) && !r.has(q.No)
}

// holdBack keeps the request and the values of a sentence for after the answer to a question that stays open.
func (t *turn) holdBack(r reading) reading {
	if !t.hasToWait(r) {
		return r
	}
	isFlow := func(i spec.IntentReading) bool { return t.graph.Intents[i.ID].Kind == spec.KindFlow }
	held := spec.Reading{Intents: slices.DeleteFunc(slices.Clone(r.Intents), func(i spec.IntentReading) bool { return !isFlow(i) }), Values: r.Values, Complete: true}
	if len(held.Intents) == 0 {
		held.Intents = []spec.IntentReading{{ID: inform, Confidence: 1}}
	}
	i := slices.IndexFunc(t.state.Held, func(k spec.Kept) bool { return k.At > r.at }) // the live model answers later
	if i < 0 {
		i = len(t.state.Held)
	}
	t.state.Held = slices.Insert(t.state.Held, i, spec.Kept{Heard: spec.Heard{Text: r.text, Reading: held}, At: r.at, Given: r.given})
	r.Intents, r.Values, r.flow = without(slices.DeleteFunc(slices.Clone(r.Intents), isFlow), inform), nil, ""
	t.settled = saysNothing(r.Reading)
	return r
}

// hasToWait says that a sentence has something that waits for such an answer. A request for the open task only does behind another
// sentence, which can take the place of that task.
func (t *turn) hasToWait(r reading) bool {
	return r.flow != "" || len(r.Values) > 0 || len(t.state.Held) > 0 && r.has(t.state.Task.Flow)
}

func (t *turn) canRunHeld() bool {
	return len(t.state.Held) > 0 && !t.mustAnswer() && !t.state.LiveAsked
}

// runHeld takes the first sentence that waited for the answer to a question, as if that question had never been asked: a lookup
// interrupts the task, and another task takes its place.
func (t *turn) runHeld() error {
	k := t.state.Held[0]
	t.state.Held = t.state.Held[1:]
	r := t.read(k.Heard)
	r.held, r.at, r.given = true, k.At, k.Given
	if r.only(inform) && !slices.ContainsFunc(t.fit(r), t.isNew) && len(t.forAside(r)) == 0 && t.requestFor(r) < 0 {
		t.learn(r)
		return nil
	}
	if step, _ := t.next(); step.Collect != "" && t.isLookup(t.state.Task.Flow) { // it asks for that first
		t.did()
		t.alsoAsks(&r)
		if t.isAside(r.flow) {
			r.flow, r.Intents = "", []spec.IntentReading{{ID: inform, Confidence: 1}}
		}
		if t.toRequests(&r, !t.waitsAgain(r)); saysNothing(r.Reading) || len(r.Values) == 0 && r.only(inform) {
			return nil
		}
	}
	return t.reply(r)
}

// asksFirst says that a reply of this sentence asks a question that stays open.
func (t *turn) asksFirst(r reading) bool {
	return slices.ContainsFunc(r.answers, func(id string) bool {
		reply := t.replyTo(id)
		return reply != nil && !reply.Live && reply.Asks != nil && t.staysAsked(*reply.Asks)
	})
}

// askOwn asks the question that came with a reply. It says if there was one to ask.
func (t *turn) askOwn() bool {
	if t.asks == nil {
		return false
	}
	asks, offer := t.asks.Asks, t.asks.Offer
	t.asks = nil
	if (t.state.Task.Flow != "" || t.needsAnswer()) && t.graph.Intents[asks.Yes].Kind == spec.KindFlow || asks.Again == "" && t.state.Times[asks.Line] > 0 {
		return false
	}
	t.askInstead(asks.Line, asks.Again, spec.Waiting{Yes: asks.Yes, No: asks.No, Offer: offer})
	return true
}

// askInstead opens a yes or no question, and keeps the one that is open.
func (t *turn) askInstead(line, again string, w spec.Waiting) {
	q := t.question(spec.WaitingQuestion, spec.Step{}, line, again)
	q.Yes, q.No, q.Back, q.Offer, q.Stays = w.Yes, w.No, w.Back, w.Offer, again != ""
	if open := t.state.Task.Waiting; open.For != "" && open.For != spec.WaitingQuestion {
		q.Instead = &open
	} else {
		q.Instead = open.Instead
	}
	t.state.Task.Waiting, t.state.LiveAsked = q, false
	t.sayTimes(line, again)
}

// leavesRoom says that the caller has the word, so the open question isn't asked. One that is on the table comes back once.
func (t *turn) leavesRoom() bool {
	w := &t.state.Task.Waiting
	switch {
	case len(t.state.Reply) == 0: // nobody may be left in silence
		return false
	case t.word == spec.NextHold:
	case t.word != spec.NextRoom || t.state.Task.Flow == "":
		return false
	case t.state.Task.Hold != "":
	case w.Unasked != "":
		return false
	case t.asksYes() && !w.Back:
		w.Back = true
		return false
	}
	w.Room = true
	return true
}

// ranOut goes on when the caller has nothing more to say. A task on hold is offered once, and then stays on hold.
func (t *turn) ranOut() {
	back := t.graph.Flows[t.state.Task.Flow].Back
	switch {
	case t.state.Task.Hold == "" || back == nil:
		t.word = spec.NextAsk
		t.backToQuestion()
	case t.state.Times[back.Line] == 0:
		t.askInstead(back.Line, "", spec.Waiting{Back: true, No: back.No})
	default: // they said no to that already, so it waits
		t.sayReply(t.state.Task.Hold)
	}
}

// resume goes on with a task on hold.
func (t *turn) resume() {
	t.state.Task.Hold, t.word = "", spec.NextAsk
	t.backToQuestion()
}

// offeredBack says that a task on hold was already offered.
func (t *turn) offeredBack() bool {
	back := t.graph.Flows[t.state.Task.Flow].Back
	return t.state.Task.Hold != "" && back != nil && t.state.Times[back.Line] > 0
}

// fitting is the question of a step as an offer of what fits this caller, when it has a line for that.
func (t *turn) fitting(step spec.Step) (spec.Waiting, bool) {
	value, ok := t.state.Fitting[step.Collect]
	names := func(c spec.Case) bool {
		return slices.Contains(c.At, t.state.About[step.Collect]) && c.Line == t.caseOf(step.Ask)
	}
	if !ok || !slices.ContainsFunc(t.graph.Lines[step.Ask].Cases, names) {
		return spec.Waiting{}, false
	}
	again := t.caseOf(step.Again)
	if again == step.Again {
		again = t.caseOf(step.Ask) // or it would ask for something else than what a yes takes
	}
	w := t.question(spec.WaitingOffer, step, step.Ask, again)
	w.Offer = spec.Values{step.Collect: value}
	return w, true
}

// staysAsked says that a question is asked until a yes or a no, and isn't only an offer of a task.
func (t *turn) staysAsked(a spec.Asks) bool {
	return a.Again != "" && t.graph.Intents[a.Yes].Kind != spec.KindFlow
}

// needsAnswer says that such a question is open. What the caller asks for waits for it.
func (t *turn) needsAnswer() bool {
	q := t.state.Task.Waiting
	return q.Stays && t.graph.Intents[q.Yes].Kind != spec.KindFlow
}

// mustAnswer says that such a question is open, or comes at the end of this reply.
func (t *turn) mustAnswer() bool {
	return t.needsAnswer() || t.asks != nil && t.staysAsked(t.asks.Asks)
}
