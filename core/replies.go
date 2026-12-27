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
	if r.Asks != nil {
		t.bring(*r.Asks, r.Offer)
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
		t.settles(id)
		if len(i.Clears) > 0 && !t.state.Task.Cleared[id] {
			t.clear(id, i.Clears)
			put(&t.state.Task.Cleared, id, true)
			if t.state.Aside != nil {
				put(&t.state.Aside.Cleared, id, true)
			}
		}
		if i.Drops != nil && t.state.Dropped != id {
			t.state.Dropped, t.state.Requests, t.state.Questions = id, nil, nil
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
	}
}

// walkFrom makes the flow walk again after this sentence, because a slot it collects changes by itself. The offer of a tool stays
// open: its call would only go out once more.
func (t *turn) walkFrom(slot string) {
	w := t.state.Task.Waiting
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

// answerLive takes the rest of a sentence first, and then gives it to the live model for the answers that are its to decide.
func (t *turn) answerLive(r reading, live []string) error {
	part := spec.Reading{Complete: true}
	for _, id := range live {
		part.Intents = append(part.Intents, spec.IntentReading{ID: id, Confidence: 1})
	}
	r.Intents = without(r.Intents, append(slices.Clone(live), offMap)...)
	r.answers = slices.DeleteFunc(slices.Clone(r.answers), func(id string) bool { return slices.Contains(live, id) })
	if !saysNothing(r.Reading) {
		return t.beforePart(r, part, func() (bool, error) { return true, t.reply(r) })
	}
	t.startOver(offMap)
	for _, id := range live {
		reply := t.replyTo(id)
		if t.use(id, reply); reply.Next == "" {
			t.giveWord(spec.NextRoom)
		}
	}
	t.askLive(r, spec.LiveTurn{More: true, Rest: spec.Kept{Heard: spec.Heard{Text: r.text, Reading: part}}})
	return nil
}

// answered reads a yes or a no to a question that a reply asked as the intent it stands for. Anything else leaves an offer, and
// what was open before the question is open again. One that isn't an offer comes back after this sentence.
func (t *turn) answered(r reading) reading {
	q := t.state.Task.Waiting
	if q.For != spec.WaitingQuestion || len(r.Values) == 0 && (r.has(offMap) || r.only(repeat, greet, inform)) {
		return r
	}
	t.popQuestion()
	open := t.openQuestion(q.Line)
	means := ""
	switch {
	case open >= 0 && r.has(stopTask):
		t.state.Questions, t.stopped = nil, true
		return r
	case open >= 0 && t.state.Questions[open].Room:
		t.noteNo(r) // it can be about the next write
		return t.reread(r, without(r.Intents, affirm, deny))
	case r.has(deny):
		if means = q.No; q.Back && means == "" {
			means = t.state.Task.Hold
		}
	case r.has(affirm):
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
	if open >= 0 {
		t.state.Questions = slices.Delete(t.state.Questions, open, open+1)
	}
	intents := without(r.Intents, affirm, deny, inform)
	if means != "" {
		intents = append([]spec.IntentReading{{ID: means, Confidence: 1}}, without(intents, means)...)
	}
	return t.reread(r, intents)
}

// reread is a sentence with other intents. When nothing is left of it, it only answered a question.
func (t *turn) reread(r reading, intents []spec.IntentReading) reading {
	said := r.Reading
	said.Intents = intents
	n := t.read(spec.Heard{Text: r.text, Reading: said})
	r.Reading, r.flow, r.answers = n.Reading, n.flow, n.answers
	t.settled = saysNothing(r.Reading)
	return r
}

// askOwn asks the question that came with a reply, or one that still needs its answer. It says if there was one.
func (t *turn) askOwn() bool {
	if t.askOpen() {
		return true
	}
	if t.asks == nil {
		return false
	}
	asks, offer := t.asks.Asks, t.asks.Offer
	t.asks = nil
	if t.state.Task.Flow != "" || asks.Again == "" && t.state.Times[asks.Line] > 0 {
		return false
	}
	t.askInstead(asks.Line, asks.Again, spec.Waiting{Yes: asks.Yes, No: asks.No, Offer: offer})
	return true
}

// askInstead opens a yes or no question, and keeps the one that is open.
func (t *turn) askInstead(line, again string, w spec.Waiting) {
	q := t.question(spec.WaitingQuestion, spec.Step{}, line, again)
	q.Yes, q.No, q.Back, q.Offer = w.Yes, w.No, w.Back, w.Offer
	if open := t.state.Task.Waiting; open.For != "" && open.For != spec.WaitingQuestion {
		q.Instead = &open
	} else {
		q.Instead = open.Instead
	}
	t.state.Task.Waiting = q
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
