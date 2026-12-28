package core

import (
	"maps"
	"slices"

	"github.com/fonoster/answr/spec"
)

// The intents with a meaning of their own.
const (
	offMap   = "off_map"
	affirm   = "affirm"
	deny     = "deny"
	stopTask = "stop_task"
	goodbye  = "goodbye"
	repeat   = "repeat"
	thanks   = "thanks"
	greet    = "greet"
	inform   = "inform" // the sentence only gives values
)

// reading is a sentence with what it asks for picked out.
type reading struct {
	spec.Reading
	text    string
	flow    string   // the flow it asks for, when that isn't the active one
	answers []string // in the order of the reading

	held     bool           // it waited for the answer to a question that stays open
	kept     bool           // said during a call or a live turn, so before the open question was asked
	corrects bool           // kept, and it had a no
	over     []spec.Over    // kept: flows that finished since
	during   string         // kept: the flow that was active then
	at       int            // its number
	given    map[string]int // kept: what the task got before it, as in spec.Kept
	forTask  bool           // kept: its values are for the task
	rest     bool           // what is left of a sentence off the map, which never accepts a question

	live    *spec.LiveTurn // the live model handed it back
	unnamed bool           // and gave no values, so those of the caller don't accept an offer
	goesOn  bool           // what we took of the same sentence is already in the reply
}

func (t *turn) read(h spec.Heard) reading {
	r := h.Reading
	if r.Left != "" && len(r.Intents)+len(r.Values) > 0 && !slices.ContainsFunc(r.Intents, func(i spec.IntentReading) bool { return i.ID == offMap }) {
		r.Intents = append(slices.Clone(r.Intents), spec.IntentReading{ID: offMap, Confidence: 1})
	}
	r.Intents = t.forOpenTask(r)
	out := reading{Reading: r, text: h.Text}
	for _, intent := range r.Intents {
		switch t.graph.Intents[intent.ID].Kind {
		case spec.KindFlow:
			if out.flow == "" && intent.ID != t.state.Task.Flow {
				out.flow = intent.ID
			}
		case spec.KindAnswer:
			out.answers = append(out.answers, intent.ID)
		}
	}
	return out
}

// forOpenTask reads a request for a lookup that the open task does as well as values for that task: at "shall I book it?", "is
// three open?" gives it another time. Without a value for the lookup, as in "when is mine?", it is a question to answer.
// So is any in a task that doesn't read back what it writes, or a question would send the write.
func (t *turn) forOpenTask(r spec.Reading) []spec.IntentReading {
	task := t.state.Task.Flow
	if task == "" || t.isLookup(task) || !t.readsBack(task) {
		return r.Intents
	}
	intents := slices.Clone(r.Intents)
	for i, intent := range intents {
		used := slices.ContainsFunc(r.Values, func(v spec.ValueReading) bool { return t.canUse(intent.ID, v) })
		if !used || t.graph.Intents[intent.ID].Kind != spec.KindFlow || !t.isPartOf(intent.ID, task) {
			continue
		}
		intents[i].ID = inform
	}
	return intents
}

// readsBack says that a flow has a confirm before each write.
func (t *turn) readsBack(flow string) bool {
	return !slices.ContainsFunc(t.graph.Flows[flow].Steps, func(s spec.Step) bool { return t.isWrite(s) && t.confirmBefore(s) == "" })
}

// isPartOf says that a lookup only asks and calls what a task asks and calls too.
func (t *turn) isPartOf(lookup, task string) bool {
	return t.isLookup(lookup) && !slices.ContainsFunc(t.graph.Flows[lookup].Steps, func(a spec.Step) bool {
		return !slices.ContainsFunc(t.graph.Flows[task].Steps, func(b spec.Step) bool {
			return a.Collect == b.Collect && a.Call == b.Call && maps.Equal(a.With, b.With)
		})
	})
}

func (r reading) has(id string) bool {
	return slices.ContainsFunc(r.Intents, func(i spec.IntentReading) bool { return i.ID == id })
}

// alsoAsks puts the requests after the first one of a sentence in the list, each with the values that only it can use. The open
// task is the first one when a sentence that waited asks for it too. It leaves alone a sentence whose yes isn't clear.
func (t *turn) alsoAsks(r *reading) {
	if r.flow == "" || r.has(goodbye) || r.has(offMap) && r.has(affirm) && t.asksYes() {
		return
	}
	first := r.flow
	if task := t.state.Task.Flow; r.held && r.has(task) && t.hasTask() && t.waitsForTask(r.flow) && !r.has(deny) && !r.has(stopTask) {
		first = task
	}
	for _, intent := range slices.Backward(r.Intents) { // each one goes before those of the same sentence
		if flow := intent.ID; t.graph.Intents[flow].Kind == spec.KindFlow && flow != first && flow != t.state.Task.Flow && t.waitsForTask(flow) {
			also := *r
			also.flow, also.Intents = flow, []spec.IntentReading{intent}
			also.Values = slices.DeleteFunc(slices.Clone(r.Values), func(v spec.ValueReading) bool { return t.canUse(first, v) || !t.canUse(flow, v) })
			r.Values = slices.DeleteFunc(slices.Clone(r.Values), func(v spec.ValueReading) bool { return !t.canUse(first, v) && t.canUse(flow, v) })
			r.Intents = without(r.Intents, flow)
			t.addRequest(also)
		}
	}
	if first == t.state.Task.Flow {
		r.flow = ""
	}
}

// takeBack takes back what waits, on a no or a stop, except what the sentence itself asks for. Without a task, a stop is about
// all of them.
func (t *turn) takeBack(r reading) {
	if r.flow != "" && t.waitsForTask(r.flow) {
		t.addRequest(r)
	} else if named := r; r.flow == "" && r.has(t.state.Task.Flow) && len(r.Values) > 0 {
		named.flow = t.state.Task.Flow
		if i := t.sameRequest(named); i >= 0 {
			t.addValues(i, named) // the task is for another name, and this one waits
		}
	}
	if waited := len(t.state.Requests); r.has(stopTask) && !t.hasTask() {
		t.state.Requests = slices.DeleteFunc(t.state.Requests, func(q spec.Request) bool { return !askedSince(q, r.at) })
		t.stopped = len(t.state.Requests) < waited
	}
	if r.has(stopTask) && len(t.state.Held) > 0 {
		t.state.Held, t.stopped = nil, true
	}
	t.forgetUnconfirmed(r.at)
}

// only says that the reading has no intent besides these.
func (r reading) only(ids ...string) bool {
	return !slices.ContainsFunc(r.Intents, func(i spec.IntentReading) bool { return !slices.Contains(ids, i.ID) })
}

func (t *turn) heard(h spec.Heard) error {
	r := t.read(h)
	if r.Aside || !r.Complete { // row 1
		return nil
	}
	t.state.Heard++
	r.at = t.state.Heard
	r = t.inDanger(r)
	meanwhile := t.state.Pending != nil || t.state.Live != nil
	if (meanwhile || h.Unheard) && t.asksMore(r) {
		r = justAnswer(r) // nobody has heard the answer, or it comes too late to say more about it
	}
	if !meanwhile && !h.Unheard {
		t.over, t.state.Over = t.state.Over, nil
	}
	if meanwhile || h.Unheard && !t.mustAnswer() {
		t.alsoAsks(&r)
	}
	if r.has(stopTask) || (meanwhile || h.Unheard) && t.isBareNo(r) {
		t.takeBack(r)
	}
	take := t.reply
	switch {
	case meanwhile:
		take = t.heardMeanwhile
	case h.Unheard:
		return t.unheard(r)
	}
	if err := take(r); err != nil {
		return err
	}
	return t.goAhead() // the flow a request waited for may be over
}

// isBareNo says that a no may be about anything that was asked for. The values of a lookup say nothing about what waits.
func (t *turn) isBareNo(r reading) bool {
	return r.has(deny) && (r.flow == "" && len(r.Values) == 0 || t.asksLookup(r))
}

// asksLookup says that a sentence asks for a lookup, also for the active one.
func (t *turn) asksLookup(r reading) bool {
	flow := r.flow
	if flow == "" && r.has(t.state.Task.Flow) {
		flow = t.state.Task.Flow
	}
	return flow != "" && t.isLookup(flow)
}

// reply takes a sentence in the order of one turn, from row 2 of the table in spec/answr.md. The first row that applies
// wins.
func (t *turn) reply(r reading) error {
	t.at = r.at
	if t.goesLive(r) {
		return t.offMapLive(r, t.step(t.state.Task.Waiting.Step).Handlers.OffMap)
	}
	if live := t.liveAnswers(r); len(live) > 0 && !r.has(offMap) {
		return t.answerLive(r, live)
	}
	r = t.inDanger(t.answered(r))
	if t.mustAnswer() || t.asksFirst(r) {
		r = t.holdBack(r)
	}
	if !r.has(offMap) {
		t.alsoAsks(&r)
	}
	if t.settled {
		t.beginReply(r)
		t.state.Helped, t.word, t.settled = true, spec.NextAsk, false
		t.backToQuestion()
		return nil
	}
	t.note(r)
	t.noteNo(r)
	if r.has(t.state.Task.Flow) && r.at > t.state.Task.Refused {
		t.state.Task.Refused = 0 // they ask for it again, after the no
	}
	if t.isHeld() && r.only(greet, repeat, inform) && (r.has(greet) || r.has(repeat)) && len(r.Values) == 0 {
		t.puzzled = true // they haven't heard us yet
	}
	if t.asksMore(r) {
		if t.hasLive() {
			t.askMore(r)
			return nil
		}
		r = justAnswer(r)
	}
	if live := t.liveAnswers(r); len(live) > 0 {
		return t.answerLive(r, live)
	}
	if r.has(offMap) || len(r.Intents) == 0 && len(r.Values) == 0 && !t.forbidden { // row 2
		return t.offMap(r)
	}
	last, lastAnswered := t.state.Reply, t.state.Answered
	times := t.state.Handled[offMap]
	t.startOver(offMap)
	t.beginReply(r)
	switch {
	case t.word == spec.NextEnd:
		t.endSession(spec.End{})
		return nil
	case t.forbidden:
		t.forbidden = false
		t.sayDanger()
		return nil
	}

	if t.keepForAside(&r) && len(r.Values) == 0 && r.only(inform) {
		t.backToQuestion()
		return nil
	}
	learned := false
	if !t.waitsBehind(r) {
		if !t.hasTask() {
			t.renew(r.Values)
		}
		learned = t.learn(r)
	}
	inFlow, waiting, held := t.state.Task.Flow != "", t.state.Task.Waiting.For, t.isHeld()
	values := t.fit(r)
	accepted := t.accepts(r, values)
	if r.flow == "" {
		t.given(r, values)
	}

	switch {
	case r.flow != "" && r.has(affirm) && !r.has(stopTask) && t.asksYes(), t.waitsAgain(r):
		t.did()
		return t.andRequest(r, values) // rows 5 and 6, and then row 3
	case r.flow != "": // row 3
		t.did()
		return t.enter(r)
	case r.has(stopTask) && (inFlow || t.stopped): // row 4
		t.stop()
	case slices.ContainsFunc(values, t.isNew) && !accepted: // row 5
		t.did()
		return t.take(r, values, nil)
	case accepted: // row 6
		t.did()
		t.accept(nil)
		return t.take(r, values, nil)
	case r.has(deny) && slices.Contains([]string{spec.WaitingConfirm, spec.WaitingOffer, spec.WaitingChange}, waiting): // row 7
		if step := t.step(t.state.Task.Waiting.Step); waiting == spec.WaitingOffer && step.Collect != "" { // it only fitted
			delete(t.state.Fitting, step.Collect)
			delete(t.state.About, step.Collect)
			t.state.Task.Refused, t.state.Task.Waiting = 0, spec.Waiting{}
			return t.walk()
		}
		return t.no()
	case r.has(deny) && held: // row 7, before a write
		// The walk answers it.
	case r.has(goodbye): // row 8
		t.goodbye()
	case t.state.Dropped == "" && (waiting == spec.WaitingCompleted || t.graph.Completed.Unasked != nil && !inFlow && isLive(last)) && len(r.answers) == 0 && !t.saysMore(r) && (r.has(deny) || r.has(thanks) || r.has(affirm)): // row 9
		return t.afterCompleted(r, t.offered(last))
	case len(r.answers) > 0: // row 10
		t.backToQuestion()
	case r.has(repeat): // row 11
		t.repeat(last, lastAnswered)
		t.state.LiveAsked = t.answers // its question was what they didn't hear
	case t.offeredBack() && t.word == "" && (r.has(affirm) || r.has(t.state.Task.Flow)):
		t.resume() // they said no to the offer, and changed their mind
	case t.state.Task.Hold != "" && t.word == "" && (r.has(thanks) || r.has(affirm)):
		t.ranOut()
	case r.has(thanks) && !(waiting == spec.WaitingCompleted && t.saysMore(r)): // row 12
		if t.graph.Intents[thanks].Replies != nil {
			t.sayReply(thanks)
		} else {
			t.say(spec.LineWelcome)
		}
		t.backToQuestion()
	case waiting == spec.WaitingChange && !r.kept && r.has(t.state.Task.Flow): // row 14, and row 13 for "yes, book it"
		return t.walkAnyway()
	case (r.has(greet) || r.has(affirm)) && !(waiting == spec.WaitingCompleted && t.saysMore(r)): // row 13
		switch {
		case t.state.Dropped != "":
			t.sayDanger()
		case !inFlow:
			t.say(spec.LineHowHelp)
		case waiting == spec.WaitingChange:
			return t.walkAgain(nil)
		default:
			t.backToQuestion()
		}
	case t.gotSlot():
		return t.walk()
	case inFlow && r.has(t.state.Task.Flow), (len(values) > 0 || learned) && r.only(inform): // row 14
		t.backToQuestion()
	default: // row 15
		t.state.Reply, t.state.Answered = last, lastAnswered
		if times > 0 {
			t.state.Handled[offMap] = times
		}
		return t.offMap(r)
	}
	return nil
}

// beginReply starts a new reply with the answers of the sentence, which come before anything else. The rest of a sentence
// goes on with the reply to it.
func (t *turn) beginReply(r reading) {
	if !r.rest && !t.goesOn(r) {
		t.state.Reply, t.state.Answered = nil, nil
	}
	for _, id := range r.answers {
		if i := t.graph.Intents[id]; i.Replies == nil {
			t.giveWord(spec.NextAsk)
			t.say(i.Line)
		} else {
			if reply := t.replyTo(id); reply.Next == "" {
				t.giveWord(spec.NextRoom)
			}
			t.sayReply(id)
		}
		t.state.Answered = append(t.state.Answered, id)
		t.state.Helped = true
	}
}

// did notes that a sentence did something for the task, so the task goes on.
func (t *turn) did() {
	t.giveWord(spec.NextAsk)
	if t.word != spec.NextHold {
		t.state.Task.Hold = ""
	}
}

// gotSlot says that the open question has its answer, from another slot: "this is Mia Baker" can be the name of the visit too.
func (t *turn) gotSlot() bool {
	slot := t.state.Task.Waiting.Slot
	if slot == "" {
		return false
	}
	t.inherit()
	_, ok := t.state.Task.Slots[slot]
	return ok
}

// goesOn says that what follows is a part of the reply so far.
func (t *turn) goesOn(r reading) bool { return r.goesOn || (r.kept || r.held) && len(t.effects) > 0 }

func (t *turn) goodbye() {
	if t.graph.Intents[goodbye].Replies != nil {
		t.sayReply(goodbye)
	} else {
		t.say(spec.LineGoodbye)
	}
	t.endSession(spec.End{})
}

// stop drops the task, and one set aside.
func (t *turn) stop() {
	t.drop()
	t.say(spec.LineStopped)
	t.completed(afterTask)
}

func (t *turn) no() error {
	step := t.step(t.state.Task.Waiting.Step)
	return t.stayOrBranch(t.noHandler(step), step)
}

// afterCompleted runs the branch for a reply to "anything else?", or to a reply that didn't ask it. "No, thanks" is a no, and
// one to "anything else?" even when nobody asked.
func (t *turn) afterCompleted(r reading, offered bool) error {
	id := affirm
	switch {
	case r.has(deny):
		id = deny
	case r.has(thanks):
		id = thanks
	}
	on := t.graph.Completed.On
	if unasked := t.graph.Completed.Unasked; !offered && unasked != nil && !(r.has(deny) && r.has(thanks)) {
		on = unasked
	}
	b := on[id]
	if b.Then == spec.ThenLive {
		if r.live == nil { // or it was what the live model made of it
			t.askLive(r, spec.LiveTurn{Backup: b.Say, Rest: spec.Kept{Heard: spec.Heard{Text: r.text, Reading: t.restOf(r)}}})
			return nil
		}
		b.Then = spec.ThenStay
	}
	return t.stayOrBranch(b, spec.Step{})
}

// asksYes says that a yes to the open question agrees to something. It has to be the last thing the caller hears, or their
// yes could be to another line.
func (t *turn) asksYes() bool {
	waiting := t.state.Task.Waiting.For
	return waiting == spec.WaitingConfirm || waiting == spec.WaitingOffer
}

func (t *turn) stayOrBranch(b spec.Branch, step spec.Step) error {
	if b.Then == spec.ThenStay {
		t.sayIfAny(b.Say)
		if t.asksYes() {
			t.backToQuestion()
		}
		return nil
	}
	return t.branch(b, step)
}

// repeat says the last reply word for word. When that said nothing, the caller gets the open question.
func (t *turn) repeat(last []spec.Say, answered []string) {
	if len(last) == 0 {
		t.backToQuestion()
		return
	}
	for _, line := range last {
		t.speakAsIs(line)
	}
	t.state.Answered = answered
}

// backToQuestion asks the open question again, once nothing waits.
func (t *turn) backToQuestion() {
	switch {
	case t.isHeld() && !t.mustAnswer():
		// The walk goes on after this sentence, or after the answer to a question that stays open.
	case t.moreToDo():
		if t.owed == nil {
			t.owed = t.backToQuestion
		}
	case t.owed != nil:
		ask := t.owed
		t.owed = nil
		ask()
	case t.askOwn():
	case t.state.Task.Waiting.Stays && t.word != spec.NextHold:
		t.sayAgain()
	case t.leavesRoom():
	case t.state.Task.Waiting.For == spec.WaitingQuestion:
		t.sayAgain()
	case t.state.Task.Waiting.Unasked != "":
		line := t.state.Task.Waiting.Unasked
		t.state.Task.Waiting.Unasked, t.state.Task.Waiting.Room, t.state.Task.Hold = "", false, ""
		t.say(line)
	case t.state.Task.Flow != "":
		t.state.Task.Before = nil
		if w := t.state.Task.Waiting; w.For == spec.WaitingSlot {
			if offer, ok := t.fitting(t.step(w.Step)); ok && w.Slot == t.step(w.Step).Collect {
				t.ask(offer, t.step(w.Step).Ask)
				return
			}
		}
		t.sayAgain()
	case t.state.Helped || t.state.Dropped != "":
		t.completed(afterAnswer)
	default:
		t.say(spec.LineHowHelp)
	}
}
