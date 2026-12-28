package nlu

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"unicode"

	"github.com/fonoster/answr/nlu/lang"
	"github.com/fonoster/answr/nlu/lang/en"
	"github.com/fonoster/answr/nlu/lang/es"
	"github.com/fonoster/answr/notes"
	"github.com/fonoster/answr/spec"
)

// Understander turns the last words of a call into a reading. It must be safe for concurrent use.
type Understander interface {
	Read(ctx context.Context, c notes.Call, t spec.Turn) (spec.Reading, error)
}

// The intents that the reader treats apart.
const (
	affirm   = "affirm"
	thanks   = "thanks"
	deny     = "deny"
	stopTask = "stop_task"
	goodbye  = "goodbye"
	repeat   = "repeat"
	greet    = "greet"
	inform   = "inform"
)

// The entity types that a caller can fill.
const (
	typeChoice  = "choice"
	typeWeekday = "weekday"
	typeTime    = "time"
	typeName    = "person_name"
)

// Reader is the Understander that uses a Matcher, and rules for values. It keeps nothing between calls.
type Reader struct {
	graph    *spec.Graph
	matcher  matcher
	lang     lang.Language
	entities []entity // those that the caller fills, by id
	things   []string
}

type matcher interface {
	Match(ctx context.Context, text string) (Match, error)
}

var _ Understander = (*Reader)(nil)

// entity is a type of value with the slots that the caller fills with it.
type entity struct {
	spec.Entity
	id    string
	slots []string // sorted
	cues  []cue    // only with two slots or more
}

type cue struct {
	slot  string
	words []string
}

// NewReader fails when the agent's language has no package, or when it could never hear a slot that the caller fills: its
// entity isn't a choice, weekday, time or person_name, or is a time without values. It keeps g, which must not change.
func NewReader(g *spec.Graph, m interface {
	Match(ctx context.Context, text string) (Match, error)
}) (*Reader, error) {
	r := &Reader{graph: g, matcher: m}
	switch code, _, _ := strings.Cut(g.Agent.Language, "-"); code {
	case "en":
		r.lang = en.New()
	case "es":
		r.lang = es.New()
	default:
		return nil, fmt.Errorf("no package for the language %q", g.Agent.Language)
	}
	byID := map[string]*entity{}
	for _, slot := range slices.Sorted(maps.Keys(g.Slots)) {
		s := g.Slots[slot]
		if s.FilledBy != spec.FilledByCaller {
			continue
		}
		e := g.Entities[s.Entity]
		switch {
		case !slices.Contains([]string{typeChoice, typeWeekday, typeTime, typeName}, e.Type):
			return nil, fmt.Errorf("slot %q: can't hear the type %q", slot, e.Type)
		case e.Type == typeTime && len(e.Values) == 0:
			return nil, fmt.Errorf("slot %q: can't hear a time without values", slot)
		}
		if byID[s.Entity] == nil {
			byID[s.Entity] = &entity{Entity: e, id: s.Entity}
		}
		at := byID[s.Entity]
		at.slots = append(at.slots, slot)
		for _, text := range s.Cues {
			if ws := words(text); len(ws) > 0 {
				c := cue{slot: slot}
				for _, w := range ws {
					c.words = append(c.words, w.text)
				}
				at.cues = append(at.cues, c)
			}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(byID)) {
		e := byID[id]
		if len(e.slots) < 2 {
			e.cues = nil
		}
		r.entities = append(r.entities, *e)
	}
	for _, id := range slices.Sorted(maps.Keys(g.Entities)) {
		if g.Entities[id].Type != typeChoice {
			continue
		}
		for _, key := range slices.Sorted(maps.Keys(g.Entities[id].Values)) {
			v := g.Entities[id].Values[key]
			r.things = append(r.things, key)
			if v.Say != "" {
				r.things = append(r.things, v.Say)
			}
			r.things = append(r.things, v.Synonyms...)
		}
	}
	return r, nil
}

// Read says what the last words of a call mean, given its state.
func (r *Reader) Read(ctx context.Context, c notes.Call, t spec.Turn) (spec.Reading, error) {
	h := c.Words()
	values, doubted, corrected := r.values(h.Text, t, true)
	if meets := r.lang.Shape(h.Text, r.about(t, values)).Meets; meets != "" && commits(t) {
		if day, _, _ := r.values(meets, t, false); r.fresh(t, day) { // "great, see you Thursday", for a Tuesday
			values, corrected = day, true
		}
	}
	intents := []spec.IntentReading{{ID: inform, Confidence: 1}}
	sure := 1.0
	if !corrected {
		m, err := r.match(ctx, h.Text, t)
		sure = m.Confidence
		if err != nil {
			return spec.Reading{}, err
		}
		if m, err = r.meant(ctx, h.Text, c.Before(), t, values, m); err != nil {
			return spec.Reading{}, err
		}
		sure = m.Confidence
		if m.Intent != inform && m.Intent != spec.OffMap && r.isName(h.Text, t, values, doubted) {
			m = Match{Intent: inform, Confidence: 1}
		}
		s, ok, err := r.apart(ctx, h.Text, t, m, values)
		if err != nil {
			return spec.Reading{}, err
		}
		if !ok {
			s = said{[]spec.IntentReading{{ID: m.Intent, Confidence: m.Confidence}}, without(values, doubted, m), m, h.Text, false, s.long, false, false}
		}
		if intents, values, err = r.intents(ctx, h.Text, t, m, s.values, s.intents); err != nil {
			return spec.Reading{}, err
		}
		intents = r.ordinary(h.Text, t, s.match, values, intents)
		if intents, err = r.afterNo(ctx, h.Text, t, intents); err != nil {
			return spec.Reading{}, err
		}
		intents = r.placed(t, values, intents)
		intents = r.uncounted(h.Text, t, s, values, intents)
		intents = r.other(h.Text, t, values, intents)
		if s.goesOn { // "yes, and how much is a whitening? Let's do that."
			intents = slices.DeleteFunc(intents, func(i spec.IntentReading) bool { return i.ID == affirm })
		}
		if r.replaces(s, t, values, intents) {
			intents = slices.Insert(intents, 0, spec.IntentReading{ID: deny, Confidence: 1})
		}
	}
	more := r.asksMore(h.Text, c.Before(), t, intents)
	if more {
		intents = append(intents, spec.IntentReading{ID: spec.OffMap, Confidence: 1})
	}
	left, remark := r.left(h.Text, intents, values, false)
	if left != "" {
		intents = r.doubted(h.Text, t, intents, sure)
		values = r.settled(h.Text, t, values)
		if left, remark = r.left(h.Text, intents, values, true); left != "" && !(only(intents, spec.OffMap) && len(values) == 0) {
			intents = slices.DeleteFunc(intents, func(i spec.IntentReading) bool { return i.ID == spec.OffMap }) // it says the same
		}
	}
	if parts, ok, err := r.eachPart(ctx, h.Text, t, values, intents, left); err != nil {
		return spec.Reading{}, err
	} else if ok && !more && !r.saysAs(intents, left, parts) {
		intents, left, remark = parts, "", false
	}
	out := spec.Reading{Intents: intents, Left: left, Remark: remark && (len(values) > 0 && t.Flow != "" || !only(intents, spec.OffMap, inform))}
	if len(values) > 0 {
		out.Values = values
	}
	out.Aside = len(values) == 0 && !has(intents, affirm, deny) && !r.asks(intents) && r.lang.Aside(h.Text)
	out.Complete = h.Final || r.complete(h.Text, t, out, h.Ended)
	return out, nil
}

// short is how many words a sentence can have and still be an echo: "on weekends?".
const short = 3

// asksMore says that a sentence is a question only about what we just answered: "but do you take Delta Dental specifically?"
// after the line about insurance. The same question once more isn't one: they didn't hear the answer.
func (r *Reader) asksMore(text, before string, t spec.Turn, intents []spec.IntentReading) bool {
	topics := slices.DeleteFunc(slices.Clone(intents), func(i spec.IntentReading) bool { return !r.asks([]spec.IntentReading{i}) })
	return len(topics) > 0 && strings.HasSuffix(strings.TrimSpace(text), "?") && len(words(text)) > short &&
		!has(intents, affirm, deny, stopTask, goodbye, repeat) && !r.lang.WantsAgain(text) && !endsLike(text, before) &&
		!slices.ContainsFunc(topics, func(i spec.IntentReading) bool { return !slices.Contains(t.Answered, i.ID) })
}

// endsLike says that one text is the other, with at most something before it: "hi, do you take insurance?"
func endsLike(a, b string) bool {
	x, y := strings.Fields(Clean(a)), strings.Fields(Clean(b))
	n := min(len(x), len(y))
	return n > short && slices.Equal(x[len(x)-n:], y[len(y)-n:])
}

// isName says that a sentence is only a name, after we asked for one. "Linda Park" isn't about parking.
func (r *Reader) isName(text string, t spec.Turn, values []spec.ValueReading, doubted []string) bool {
	return len(doubted) > 0 && len(values) == 1 && values[0].Problem == nil && !strings.HasSuffix(text, "?") &&
		len(words(text)) > 1 && strings.EqualFold(Clean(text), Clean(fmt.Sprint(values[0].Value)))
}

// afterNo reads what comes after the no to "anything else?". When it is a request, the no is only about what was just done:
// "no, cancel it". Neither does "no, that's the wrong day" end the call.
func (r *Reader) afterNo(ctx context.Context, text string, t spec.Turn, intents []spec.IntentReading) ([]spec.IntentReading, error) {
	if t.Waiting != spec.WaitingCompleted || !has(intents, deny, stopTask) || has(intents, goodbye) || r.asks(intents) {
		return intents, nil
	}
	rest := r.lang.AfterNo(text)
	if rest == "" {
		return intents, nil
	}
	m, err := r.match(ctx, rest, t)
	switch {
	case err != nil:
		return nil, err
	case slices.Contains([]string{deny, affirm, thanks, goodbye}, m.Intent):
		return intents, nil
	case r.asks([]spec.IntentReading{{ID: m.Intent}}):
		return []spec.IntentReading{{ID: m.Intent, Confidence: m.Confidence}}, nil
	}
	return []spec.IntentReading{{ID: spec.OffMap, Confidence: m.Confidence}}, nil
}

// asks says that a sentence starts a flow or asks for an answer.
func (r *Reader) asks(intents []spec.IntentReading) bool {
	return slices.ContainsFunc(intents, func(i spec.IntentReading) bool {
		kind := r.graph.Intents[i.ID].Kind
		return kind == spec.KindFlow || kind == spec.KindAnswer
	})
}

func (r *Reader) isAnswer(i spec.IntentReading) bool {
	return r.graph.Intents[i.ID].Kind == spec.KindAnswer
}

// commits says that a yes agrees to what is open, which can write.
func commits(t spec.Turn) bool {
	return t.Waiting == spec.WaitingConfirm || t.Waiting == spec.WaitingOffer
}

// has says that one of the intents is one of the ids.
func has(intents []spec.IntentReading, ids ...string) bool {
	return slices.ContainsFunc(intents, func(i spec.IntentReading) bool { return slices.Contains(ids, i.ID) })
}

// only says that no intent is besides the ids.
func only(intents []spec.IntentReading, ids ...string) bool {
	return !slices.ContainsFunc(intents, func(i spec.IntentReading) bool { return !slices.Contains(ids, i.ID) })
}

func (r *Reader) intents(ctx context.Context, text string, t spec.Turn, m Match, values []spec.ValueReading, intents []spec.IntentReading) ([]spec.IntentReading, []spec.ValueReading, error) {
	drop := func(ids ...string) {
		intents = slices.DeleteFunc(intents, func(i spec.IntentReading) bool { return slices.Contains(ids, i.ID) })
	}
	front := func(id string) { intents = slices.Insert(intents, 0, spec.IntentReading{ID: id, Confidence: 1}) }

	parted := false // a yes, and something we don't understand
	asked := t.Waiting != "" && t.Waiting != spec.WaitingSlot
	during := t.Waiting == "" && t.Flow != "" // nothing is open, as during a call
	if asked || during {
		answer := r.lang.Answer(text)
		switch {
		case has(intents, affirm) && answer == "no" && t.Waiting != spec.WaitingChange: // "no, that'll do it", whatever the matcher says
			drop(affirm)
		case has(intents, affirm):
			answer = "yes"
		}
		no := has(intents, deny, stopTask)
		if no && (answer != "yes" || !commits(t)) {
			answer = ""
		}
		if answer == "yes" && asked {
			v, err := r.yes(ctx, text, t, m, values)
			if err != nil {
				return nil, nil, err
			}
			if b := r.lang.Behind(text, r.about(t, values)); commits(t) && b.Alters {
				v = refused
			} else if to, _, _ := r.values(b.To, t, false); commits(t) && r.fresh(t, to) {
				v, values = refused, to // "yes, but make it eleven, and do you close at four?"
			}
			switch {
			case v == inPart && slices.ContainsFunc(intents, func(i spec.IntentReading) bool {
				return !r.isAnswer(i) && !slices.Contains([]string{affirm, inform, thanks, spec.OffMap}, i.ID)
			}):
				drop(affirm)
				answer = ""
			case v == inPart: // a sentence that matched an answer is about that one
				drop(affirm, inform)
				front(affirm)
				if parted = !r.asks(intents); parted && !has(intents, spec.OffMap) {
					intents = append(intents, spec.IntentReading{ID: spec.OffMap, Confidence: m.Confidence})
				}
			case v == counts && no: // "yes, I don't need it anymore"
				drop(deny, stopTask)
			case v != counts && no:
				answer = ""
			case v == refused:
				drop(affirm)
				answer = "no"
			case v == unclear:
				drop(affirm)
				answer = ""
			}
			if r.onlyThanks(r.lang.Behind(text, r.about(t, values)), t) && !has(intents, thanks) {
				intents = append(intents, spec.IntentReading{ID: thanks, Confidence: m.Confidence})
			}
			if v == unclear && only(intents, inform) {
				intents = []spec.IntentReading{{ID: spec.OffMap, Confidence: m.Confidence}}
			}
		}
		switch {
		case m.Intent == goodbye:
			// With only the goodbye, "Yes. Bye." would never be booked.
			if answer == "yes" && commits(t) {
				front(affirm)
			}
		case answer == "no":
			drop(spec.OffMap, inform)
			front(deny)
		case answer == "yes" && asked && !has(intents, affirm): // during a call, only a no counts
			drop(spec.OffMap, inform)
			front(affirm)
		}
	}
	if b := r.lang.Behind(text, r.about(t, values)); commits(t) && has(intents, deny) && b.Objects == lang.Objects && !b.Asks {
		if _, _, asks := r.lang.AsksAbout(text); !asks { // "no, that's too early" isn't about coming early
			intents = slices.DeleteFunc(intents, r.isAnswer)
		}
	}
	switch {
	case len(values) == 0:
	case t.Flow != "" && !parted:
		drop(spec.OffMap)
	case only(intents, spec.OffMap, inform, affirm):
		// "Whitening" alone is what they call about, and not yet a request.
		only := !slices.ContainsFunc(values, func(v spec.ValueReading) bool { return !r.isThing(v) && r.graph.Entities[v.Entity].Type != typeName })
		if only && slices.ContainsFunc(values, r.isThing) && t.Flow == "" && r.lang.Answer(text) != "yes" {
			if len(intents) == 0 || has(intents, inform) {
				intents = []spec.IntentReading{{ID: spec.OffMap, Confidence: m.Confidence}}
			}
		} else if flow := r.onlyFlow(values); flow != "" {
			return []spec.IntentReading{{ID: flow, Confidence: 1}}, values, nil
		}
	}
	return r.withTime(t, values, intents), values, nil
}

// withTime reads "are you free Tuesday at two?" as a request for that time, and not for what a lookup finds first. When the
// lookup can't use the time, the open flow takes it, or else the flow that asks for it soonest.
func (r *Reader) withTime(t spec.Turn, values []spec.ValueReading, intents []spec.IntentReading) []spec.IntentReading {
	hasTime := slices.ContainsFunc(values, func(v spec.ValueReading) bool {
		return v.Problem == nil && r.graph.Entities[v.Entity].Type == typeTime
	})
	if !hasTime || len(intents) != 1 || r.graph.Intents[intents[0].ID].Kind != spec.KindFlow || r.writes(intents[0].ID) || r.soonest(intents[0].ID, values) >= 0 {
		return intents
	}
	if t.Flow != "" {
		if r.soonest(t.Flow, values) >= 0 {
			return []spec.IntentReading{{ID: inform, Confidence: intents[0].Confidence}}
		}
		return intents
	}
	best, first := "", 0
	for _, id := range slices.Sorted(maps.Keys(r.graph.Flows)) {
		if at := r.soonest(id, values); at >= 0 && (best == "" || at < first) {
			best, first = id, at
		}
	}
	if best == "" {
		return intents
	}
	return []spec.IntentReading{{ID: best, Confidence: intents[0].Confidence}}
}

// soonest is the first step of a flow that asks for one of the values, or -1 when it can't use them all.
func (r *Reader) soonest(flow string, values []spec.ValueReading) int {
	first := -1
	for _, v := range values {
		at := slices.IndexFunc(r.graph.Flows[flow].Steps, func(s spec.Step) bool {
			return s.Collect != "" && r.graph.Slots[s.Collect].Entity == v.Entity
		})
		if at < 0 {
			return -1
		}
		if first < 0 || at < first {
			first = at
		}
	}
	return first
}

// writes says that a flow does more than look something up.
func (r *Reader) writes(flow string) bool {
	return slices.ContainsFunc(r.graph.Flows[flow].Steps, func(s spec.Step) bool {
		return s.Call != "" && r.graph.Tools[s.Call].Effect == spec.EffectWrite
	})
}

// verdict is what a yes comes to with the words behind it.
type verdict int

const (
	counts verdict = iota
	inPart         // it counts, and the rest of the sentence is something we don't understand
	refused
	unclear
)

// yes decides if a yes counts. At a confirm or an offer, words behind it have to earn that: a list of objections is never
// complete, and a yes that counts can write. So they count only when they are harmless by themselves, and the matcher hears
// them alone, because an opening yes outweighs what follows it.
func (r *Reader) yes(ctx context.Context, text string, t spec.Turn, m Match, values []spec.ValueReading) (verdict, error) {
	b := r.lang.Behind(text, r.about(t, values))
	switch {
	case b.Objects == lang.TakenBack:
		return refused, nil
	case r.onlyThanks(b, t):
		return unclear, nil
	case t.Waiting == spec.WaitingCompleted, t.Waiting == spec.WaitingQuestion && b.Objects == lang.NoObjection: // it agrees to nothing
		return counts, nil
	case commits(t) && b.Marked && b.Objects == lang.NoObjection && (!b.Opens || b.Text == "" && !r.lang.Shape(text, r.about(t, values)).Leads):
		return unclear, nil // "is that right?", "yes, is that right?", but not "yes, can you book it?"
	case !b.Opens || t.Waiting == spec.WaitingChange:
		if b.Objects != lang.NoObjection && !(b.Objects == lang.But && b.Asks && r.answers(m)) {
			return refused, nil
		}
		return counts, nil
	case b.Text == "":
		if b.Objects == lang.NoObjection || b.Objects == lang.Changes { // "yes, move my visit" only repeats the question
			return counts, nil
		}
		return refused, nil
	case b.Objects == lang.Objects, b.Objects == lang.But && !b.Asks:
		return refused, nil
	case b.Holds:
		return unclear, nil
	}
	rest, err := r.match(ctx, b.Text, t, deny) // less sure of a no is enough: a yes that is a no can write
	if err != nil {
		return unclear, err
	}
	flow := r.graph.Intents[rest.Intent].Kind == spec.KindFlow
	least := r.graph.Intents[affirm].Confidence
	sure := least == nil || rest.Confidence >= *least // in place of a yes, so as sure as a yes has to be
	harmless := false
	switch {
	case r.answers(rest): // "that's too early" can match one too
		harmless = (b.Asks || b.Joined) && b.Objects != lang.Changes
	case rest.Intent == t.Flow:
		harmless = b.Objects != lang.But && !b.Asks || b.Joined && b.Objects == lang.NoObjection
	case flow:
		harmless = b.Joined && b.Objects == lang.NoObjection
	case slices.Contains([]string{affirm, thanks, goodbye}, rest.Intent):
		harmless = b.Objects == lang.NoObjection && !b.Asks
	}
	other := b.Asks && commits(t) && r.isOther(b.Text, t)
	switch {
	case b.Clear && commits(t) && !other && rest.Intent == spec.OffMap:
		return inPart, nil
	case other && b.Objects == lang.NoObjection: // "yes, please. Is mine the one on Friday?"
		return unclear, nil
	}
	// What they ask can change their mind, so it is answered before the write. "And" only adds to the yes.
	first := b.Asks && !b.Adds && t.Waiting == spec.WaitingConfirm
	switch {
	case first && (sure && harmless || b.Objects == lang.But && !flow && rest.Intent != deny):
		return unclear, nil
	case b.Depends && commits(t) && b.Objects == lang.NoObjection: // "yes, subject to my doctor's word", which is close to a yes to the matcher
		return unclear, nil
	case sure && harmless:
		return counts, nil
	case b.Objects != lang.NoObjection, rest.Intent == deny, flow && rest.Intent != t.Flow:
		return refused, nil
	}
	return unclear, nil
}

// isOther says that what comes after a yes has a day, a time or a name that isn't the one they agree to, or says when in another
// way: "tomorrow", "later".
func (r *Reader) isOther(rest string, t spec.Turn) bool {
	for _, word := range strings.Fields(Clean(rest)) {
		if _, when := r.lang.Adds(word, "", lang.Heard{}); when {
			return true
		}
	}
	about := r.about(t, nil)
	for _, e := range r.entities {
		if e.Type == typeName {
			for _, slot := range e.slots { // "is John Carter my son?"
				name, _ := t.Slots[slot].(string)
				if name != "" && strings.Contains(strings.ToLower(rest), strings.ToLower(name)) {
					return true
				}
			}
		}
		if e.Type != typeName && e.Type != typeTime && e.Type != typeWeekday {
			continue
		}
		for _, h := range r.hear(e, rest, t, false, false) {
			if h.Value.Value == nil || !slices.Contains(about.Times, fmt.Sprint(h.Value.Value)) && !slices.Contains(about.Said, r.lang.Say(e.Entity, h.Value.Value)) {
				return true
			}
		}
	}
	return false
}

// onlyThanks says that a yes can be only a thank-you: "okay, thanks", at a cancel. To a visit that they came for, it agrees.
func (r *Reader) onlyThanks(b lang.Behind, t spec.Turn) bool {
	return commits(t) && b.Notes && !r.about(t, nil).When
}

// about is the question that is open, with the values that an answer to it can say again.
func (r *Reader) about(t spec.Turn, values []spec.ValueReading) lang.About {
	about := lang.About{}
	add := func(entity string, value any) {
		switch e := r.graph.Entities[entity]; {
		case value == nil:
		case e.Type == typeTime:
			about.Times = append(about.Times, fmt.Sprint(value))
		default:
			about.Said = append(about.Said, r.lang.Say(e, value))
		}
	}
	for _, s := range r.graph.Flows[t.Flow].Steps {
		if s.Confirm != "" && t.Waiting == spec.WaitingConfirm {
			about.Question = r.graph.Lines[s.Confirm].Text
			for slot, v := range t.Slots { // also what a tool gave: "your visit is on {current_day}"
				if strings.Contains(about.Question, "{"+slot+"}") {
					add(r.graph.Slots[slot].Entity, v)
				}
			}
		}
		if s.Collect == "" {
			continue
		}
		entity := r.graph.Slots[s.Collect].Entity
		if e := r.graph.Entities[entity]; e.Type == typeTime || e.Type == typeWeekday {
			about.When = true
		}
		add(entity, t.Slots[s.Collect])
		for _, v := range values {
			if v.Entity == entity {
				add(entity, v.Value)
			}
		}
	}
	return about
}

// ordinary reads the whole sentences that answer the open question in other words than a yes or a no. The matcher can't:
// "cancel it" and "don't cancel it" are the same request to it.
func (r *Reader) ordinary(text string, t spec.Turn, m Match, values []spec.ValueReading, intents []spec.IntentReading) []spec.IntentReading {
	is := func(ids ...string) []spec.IntentReading {
		out := []spec.IntentReading{}
		for _, id := range ids {
			i := slices.IndexFunc(intents, func(i spec.IntentReading) bool { return i.ID == id })
			if i < 0 {
				out = append(out, spec.IntentReading{ID: id, Confidence: 1})
			} else {
				out = append(out, intents[i])
			}
		}
		return out
	}
	about := r.about(t, values)
	s := r.lang.Shape(text, about)
	open := !has(intents, affirm, deny, stopTask) // a yes or a no was read already
	unsure := only([]spec.IntentReading{{ID: m.Intent}}, spec.OffMap, inform, affirm)
	switch {
	case t.Waiting == spec.WaitingSlot && (s.Over || s.Done && has(intents, thanks, goodbye)) && len(values) == 0 &&
		t.Partial[t.Slot] == nil && t.Rejected[t.Slot] == nil: // "no, that's all, thanks", at a question
		return is(goodbye)
	case commits(t) && !about.When && has(intents, affirm) && s.Keeps: // "leave it", at a cancel
		intents = slices.DeleteFunc(intents, func(i spec.IntentReading) bool { return i.ID == affirm })
		if len(intents) == 0 {
			intents = append(intents, spec.IntentReading{ID: spec.OffMap, Confidence: m.Confidence})
		}
	case commits(t) && open && len(values) == 0 && s.Requests && (m.Intent == t.Flow || s.Offered && unsure):
		return is(affirm)
	case s.Changes && !has(intents, affirm, stopTask, goodbye) && (has(intents, deny) || r.lang.Answer(text) != "yes") &&
		(unsure || has(intents, deny) || r.changes(m.Intent, t.Flow)):
		switch {
		case commits(t), t.Waiting == spec.WaitingChange:
			if r.graph.Intents[m.Intent].Kind == spec.KindFlow && !r.changes(m.Intent, t.Flow) {
				return intents // "yes, but can we move it to Friday?", at a cancel
			}
			if s.Names && !r.fresh(t, values) { // "make it ten thirty", when that is what we offered or have
				if has(intents, deny) || only(intents, inform, t.Flow) {
					return intents
				}
				return is(inform)
			}
			if t.Waiting == spec.WaitingChange && !r.fresh(t, values) { // "change the time", after "what would you like to change?"
				return []spec.IntentReading{{ID: spec.OffMap, Confidence: m.Confidence}}
			}
			if t.Waiting == spec.WaitingOffer && r.fresh(t, values) && r.lang.Answer(text) != "no" {
				return is(inform) // next to a deny, the state machine ignores a value that repeats the offer
			}
			return is(deny)
		case t.Waiting == spec.WaitingSlot && len(values) > 0 && r.changes(m.Intent, t.Flow):
			return is(inform)
		}
	case commits(t) && open && about.When && s.Suits:
		return is(affirm)
	case commits(t) && !has(intents, deny, stopTask) && s.Leaves:
		return is(affirm, goodbye)
	case t.Waiting == spec.WaitingCompleted && !has(intents, deny, stopTask) && s.Done:
		return is(goodbye)
	case commits(t) && open && s.Fine:
		return is(affirm)
	case !commits(t) && len(values) == 0 && s.Bye && !r.asks(intents) && !has(intents, goodbye): // "thanks, bye"
		return is(goodbye)
	}
	return intents
}

// fresh says that a value is new for the open flow: it collects that entity, and neither has the value nor offers it.
func (r *Reader) fresh(t spec.Turn, values []spec.ValueReading) bool {
	return slices.ContainsFunc(values, func(v spec.ValueReading) bool {
		return len(r.collected(t, v)) > 0 && !r.known(t, v)
	})
}

// placed makes a sentence a no when it accepts something, and has a new value that the open flow can't place: "yes,
// Chicago", for a trip from Austin to Boston. The state machine ignores such a value, and would go on with the old one.
func (r *Reader) placed(t spec.Turn, values []spec.ValueReading, intents []spec.IntentReading) []spec.IntentReading {
	unplaced := func(v spec.ValueReading) bool { return r.unplaced(t, v) }
	known := func(v spec.ValueReading) bool { return r.known(t, v) }
	accepts := has(intents, affirm) || t.Waiting == spec.WaitingOffer && slices.ContainsFunc(values, known) && only(intents, inform, spec.OffMap, t.Flow)
	if !commits(t) || !accepts || has(intents, deny) || !slices.ContainsFunc(values, unplaced) {
		return intents
	}
	intents = slices.DeleteFunc(intents, func(i spec.IntentReading) bool {
		return slices.Contains([]string{affirm, inform, spec.OffMap, t.Flow}, i.ID)
	})
	return slices.Insert(intents, 0, spec.IntentReading{ID: deny, Confidence: 1})
}

// replaces says that a sentence with an answer also gives a new value for what is open: "make it noon. When are you open?",
// or "actually, a checkup, please", which the matcher hears as a price. The state machine ignores a value next to an
// answer, unless there is a deny. Text is what isn't a question to the matcher, which can miss one: "is a whitening painful?"
func (r *Reader) replaces(s said, t spec.Turn, values []spec.ValueReading, intents []spec.IntentReading) bool {
	other := func(i spec.IntentReading) bool {
		return r.graph.Intents[i.ID].Kind == spec.KindFlow && i.ID != t.Flow
	}
	if !commits(t) && t.Waiting != spec.WaitingChange || !r.fresh(t, values) || !slices.ContainsFunc(intents, r.isAnswer) ||
		has(intents, affirm, deny, goodbye) || slices.ContainsFunc(intents, other) {
		return false
	}
	about := r.about(t, values)
	shape := r.lang.Shape(s.text, about)
	confirm := t.Waiting == spec.WaitingConfirm
	asks := (confirm || slices.ContainsFunc(values, r.isThing)) && r.lang.Behind(s.text, about).Asks &&
		!shape.Changes && !(shape.Leads && (s.apart || !confirm))
	// "A whitening, how much is it?" and "my wife had a whitening" only ask about it. "Actually, a checkup, please" doesn't.
	first := strings.Fields(s.text)
	opening, _, _ := r.values(strings.Join(first[:min(4, len(first))], " "), t, false) // "it's actually a checkup"
	wants := s.goesOn || shape.Changes || shape.Leads
	only := !wants && (s.ofIt || r.answers(s.match) && len(opening) == 0)
	if s.long || asks || only {
		return false
	}
	// Next to a deny, it also ignores a value that repeats the offer. It is safer to ask again.
	return !slices.ContainsFunc(values, func(v spec.ValueReading) bool { return r.offered(t, v) })
}

// uncounted drops a yes when the sentence has a number that we didn't understand: "yes, for 2 people".
func (r *Reader) uncounted(text string, t spec.Turn, s said, values []spec.ValueReading, intents []spec.IntentReading) []spec.IntentReading {
	explained := slices.ContainsFunc(values, func(v spec.ValueReading) bool {
		return slices.Contains([]string{typeTime, typeWeekday}, r.graph.Entities[v.Entity].Type)
	})
	if !commits(t) || s.apart || explained || !has(intents, affirm) || !strings.ContainsFunc(text, unicode.IsDigit) {
		return intents
	}
	intents = slices.DeleteFunc(intents, func(i spec.IntentReading) bool { return i.ID == affirm })
	return slices.Insert(intents, 0, spec.IntentReading{ID: spec.OffMap, Confidence: s.match.Confidence})
}

// other settles a sentence that repeats part of an offer. "No, Thursday at ten thirty" wants both, and next to a deny the
// state machine ignores what repeats the offer. "Ten thirty works but not Friday" doesn't accept it.
func (r *Reader) other(text string, t spec.Turn, values []spec.ValueReading, intents []spec.IntentReading) []spec.IntentReading {
	had := func(v spec.ValueReading) bool {
		return slices.ContainsFunc(r.collected(t, v), func(slot string) bool { return reflect.DeepEqual(t.Slots[slot], v.Value) })
	}
	// What the task has already accepts nothing: "Friday, but earlier", after an offer for Friday.
	if !slices.ContainsFunc(values, func(v spec.ValueReading) bool { return r.offered(t, v) && !had(v) }) {
		return intents
	}
	b := r.lang.Behind(text, r.about(t, values))
	switch {
	case r.fresh(t, values):
		if r.lang.Answer(text) != "no" || slices.ContainsFunc(values, func(v spec.ValueReading) bool { return r.unplaced(t, v) }) {
			return intents
		}
		intents = slices.DeleteFunc(intents, func(i spec.IntentReading) bool { return i.ID == deny })
		if len(intents) == 0 {
			intents = []spec.IntentReading{{ID: inform, Confidence: 1}}
		}
	case only(intents, inform, affirm) && !b.Asks && (b.Objects == lang.But || b.Objects == lang.Objects) && !r.replaced(text, t, values):
		return []spec.IntentReading{{ID: deny, Confidence: 1}}
	}
	return intents
}

// replaced says that the caller names what they had before the value they give now: "ten thirty, not nine".
func (r *Reader) replaced(text string, t spec.Turn, values []spec.ValueReading) bool {
	return slices.ContainsFunc(values, func(v spec.ValueReading) bool {
		return slices.ContainsFunc(r.collected(t, v), func(slot string) bool {
			old := t.Slots[slot]
			return old != nil && !reflect.DeepEqual(old, v.Value) &&
				strings.Contains(strings.ToLower(text), strings.ToLower(r.lang.Say(r.graph.Entities[v.Entity], old)))
		})
	})
}

// unplaced says that the open flow can't tell which of its slots a new value is for.
func (r *Reader) unplaced(t spec.Turn, v spec.ValueReading) bool {
	slots := r.collected(t, v)
	return v.Slot == nil && len(slots) > 1 && !r.known(t, v) &&
		!slices.ContainsFunc(slots, func(slot string) bool { return t.Slots[slot] == nil }) // it goes to the first empty one
}

// collected are the slots of the open flow that a value can go to.
func (r *Reader) collected(t spec.Turn, v spec.ValueReading) (slots []string) {
	for _, s := range r.graph.Flows[t.Flow].Steps {
		if s.Collect != "" && r.graph.Slots[s.Collect].Entity == v.Entity && (v.Slot == nil || *v.Slot == s.Collect) {
			slots = append(slots, s.Collect)
		}
	}
	return slots
}

// known says that the open flow already has a value, or offers it.
func (r *Reader) known(t spec.Turn, v spec.ValueReading) bool {
	return r.offered(t, v) || slices.ContainsFunc(r.collected(t, v), func(slot string) bool { return reflect.DeepEqual(t.Slots[slot], v.Value) })
}

// offered says that we just offered a value.
func (r *Reader) offered(t spec.Turn, v spec.ValueReading) bool {
	if t.Waiting != spec.WaitingOffer {
		return false
	}
	slots := r.collected(t, v)
	for _, s := range r.graph.Flows[t.Flow].Steps {
		for _, branch := range s.On {
			for to, from := range branch.Set {
				if slices.Contains(slots, to) && reflect.DeepEqual(t.Slots[from], v.Value) {
					return true
				}
			}
		}
	}
	return false
}

// changes says that a request for a flow can be about what the open one asked: it fills the same kind of slot. A name
// doesn't count, since almost every flow asks for one.
func (r *Reader) changes(flow, open string) bool {
	return slices.ContainsFunc(r.graph.Flows[open].Steps, func(s spec.Step) bool {
		entity := r.graph.Slots[s.Collect].Entity
		return s.Collect != "" && r.graph.Entities[entity].Type != typeName &&
			slices.ContainsFunc(r.graph.Flows[flow].Steps, func(s spec.Step) bool {
				return s.Collect != "" && r.graph.Slots[s.Collect].Entity == entity
			})
	})
}

func (r *Reader) answers(m Match) bool { return r.graph.Intents[m.Intent].Kind == spec.KindAnswer }

// match applies the confidence that the graph asks for, except to the intents in without. A sentence that only names a task
// starts it when nothing is open, and never switches to a task from another one: "appointment", while they cancel theirs.
func (r *Reader) match(ctx context.Context, text string, t spec.Turn, without ...string) (Match, error) {
	m, err := r.matcher.Match(ctx, text)
	if err != nil {
		return Match{}, fmt.Errorf("%w: %w", ErrModel, err)
	}
	least := r.graph.Intents[m.Intent].Confidence
	if least != nil && m.Confidence < *least && !slices.Contains(without, m.Intent) {
		m.Intent = spec.OffMap
	}
	if m.Alone != "" {
		switch {
		case t.Flow == "" || t.Waiting == spec.WaitingCompleted:
			m.Intent = m.Alone
		case r.graph.Intents[m.Intent].Kind == spec.KindFlow && m.Intent != t.Flow:
			m.Intent = spec.OffMap
		}
	}
	return m, nil
}

// onlyFlow is the one flow that collects everything the caller said, or "". A name alone starts nothing.
func (r *Reader) onlyFlow(values []spec.ValueReading) string {
	if !slices.ContainsFunc(values, func(v spec.ValueReading) bool { return r.graph.Entities[v.Entity].Type != typeName }) {
		return ""
	}
	only := ""
	for id, flow := range r.graph.Flows {
		if slices.ContainsFunc(values, func(v spec.ValueReading) bool {
			return !slices.ContainsFunc(flow.Steps, func(s spec.Step) bool {
				return s.Collect != "" && r.graph.Slots[s.Collect].Entity == v.Entity
			})
		}) {
			continue
		}
		if only != "" {
			return ""
		}
		only = id
	}
	return only
}

// complete says whether the caller is done, given what we just asked. Ended says that the recognizer believes so. That only
// decides when the words don't: many callers pause within a name or a spelling, or after "I want to".
func (r *Reader) complete(text string, t spec.Turn, got spec.Reading, ended bool) bool {
	size := len(strings.Fields(Clean(text)))
	text = strings.TrimSpace(text)
	cut := slices.ContainsFunc([]string{",", "...", "…", "-", "—"}, func(end string) bool { return strings.HasSuffix(text, end) })
	slot := t.Waiting == spec.WaitingSlot
	asked := r.graph.Slots[t.Slot].Entity
	switch {
	case size == 0, cut, got.Aside, r.lang.Unfinished(text):
		return false
	case r.lang.Unsure(text):
		return true
	case r.lang.Spelling(text), slot && r.graph.Entities[asked].Type == typeName && t.Rejected[t.Slot] != nil:
		return false // nobody knows which letter is the last
	}
	if slot {
		partial := false
		for _, v := range got.Values {
			if v.Entity != asked {
				continue
			}
			if v.Problem == nil || *v.Problem != spec.ProblemPartial {
				return true
			}
			partial = true
		}
		if partial && !slices.ContainsFunc(got.Intents, r.isAnswer) { // a last name often follows, but not after a question
			return t.Partial[t.Slot] != nil || r.lang.FirstNameOnly(text)
		}
	}
	switch {
	case (t.Waiting == "" || t.Waiting == spec.WaitingCompleted) && len(got.Values) == 0 && size < 4 &&
		only(got.Intents, spec.OffMap, inform, greet, affirm, repeat):
		return ended // "Hello?" opens a request
	case strings.HasSuffix(text, "?"):
		return true
	case slot:
		return ended || !only(got.Intents, spec.OffMap, inform, affirm, greet, t.Flow)
	}
	return ended || len(got.Values) > 0 || !only(got.Intents, spec.OffMap, inform, greet) || size >= 5
}

// values hears every entity. Doubted are the entities of names that were heard only because we asked for one. Corrected says
// that the sentence is about the name we have. Only a whole sentence corrects one.
func (r *Reader) values(text string, t spec.Turn, corrects bool) (values []spec.ValueReading, doubted []string, corrected bool) {
	for _, e := range r.entities {
		if v, ok := r.correct(e, text, t); corrects && ok {
			values = append(values, e.reading("", v))
			corrected = true
			continue
		}
		slot := e.asked(r.graph, t)
		expected := slot != "" || e.Type == typeTime && (t.Waiting == spec.WaitingOffer || t.Waiting == spec.WaitingChange ||
			t.Waiting == spec.WaitingConfirm && r.lang.Answer(text) == "yes") // "yes, book it for 3"
		heard := r.hear(e, text, t, expected, corrects)
		if len(heard) == 0 && corrects {
			heard = r.same(e, text, t)
		}
		if e.Type == typeName && expected && len(heard) > 0 {
			if len(r.hear(e, text, t, false, corrects)) == 0 && !r.lang.Spelling(text) {
				doubted = append(doubted, e.id)
			}
			for i := range heard {
				heard[i].Value = r.rest(e, text, heard[i].Value, t)
			}
		}
		for _, h := range heard {
			values = append(values, e.reading(h.slot, h.Value))
		}
	}
	return values, doubted, corrected
}

// same is a day or a time that the caller keeps: "the same day at four". It is the one of the open flow, or else the one that
// a tool gave.
func (r *Reader) same(e entity, text string, t spec.Turn) []heardValue {
	day, hour := r.lang.Same(text)
	if t.Flow == "" || !(day && e.Type == typeWeekday || hour && e.Type == typeTime) {
		return nil
	}
	collected := r.collected(t, spec.ValueReading{Entity: e.id})
	var given []any
	for _, slot := range slices.Sorted(maps.Keys(t.Slots)) {
		switch value := t.Slots[slot]; {
		case value == nil || r.graph.Slots[slot].Entity != e.id:
		case slices.Contains(collected, slot):
			return []heardValue{{Value: lang.Value{Value: value}}}
		default:
			given = append(given, value)
		}
	}
	if len(given) != 1 {
		return nil
	}
	return []heardValue{{Value: lang.Value{Value: given[0]}}}
}

// asked is the slot of this entity that we just asked for, or "".
func (e entity) asked(g *spec.Graph, t spec.Turn) string {
	if t.Waiting == spec.WaitingSlot && g.Slots[t.Slot].Entity == e.id {
		return t.Slot
	}
	return ""
}

func (e entity) reading(slot string, v lang.Value) spec.ValueReading {
	out := spec.ValueReading{Entity: e.id, Value: v.Value}
	if slot != "" {
		out.Slot = &slot
	}
	if v.Problem != "" {
		out.Problem = &v.Problem
	}
	return out
}

type heardValue struct {
	lang.Value
	slot string // when a cue names one
}

// hear finds the values of an entity, at most one for each slot that a cue names and one for no slot. Whole says that the
// text is the whole sentence.
func (r *Reader) hear(e entity, text string, t spec.Turn, expected, whole bool) []heardValue {
	// What was agreed on isn't about somebody else, without a no.
	other := t.Flow == "" || t.Waiting == spec.WaitingSlot || r.lang.Answer(text) == "no"
	hint := lang.Hint{
		Expected: expected, Date: t.Date, Things: r.things,
		Alone: whole && t.Waiting == spec.WaitingConfirm && len(r.collected(t, spec.ValueReading{Entity: e.id})) > 0,
		Known: other && slices.ContainsFunc(e.slots, func(slot string) bool { return t.Slots[slot] != nil || t.Known[slot] != nil }),
	}
	var out []heardValue
	for _, p := range e.pieces(text) {
		if v, ok := r.lang.Hear(p.text, e.Entity, hint); ok {
			if e.Type == typeName && !r.cued(e, t, p, v) {
				p.slot = ""
			}
			out = slices.DeleteFunc(out, func(h heardValue) bool { return h.slot == p.slot })
			out = append(out, heardValue{v, p.slot})
		}
	}
	if slices.ContainsFunc(out, func(h heardValue) bool { return h.slot != "" }) {
		slices.SortFunc(out, func(a, b heardValue) int { return cmp.Compare(a.slot, b.slot) })
		return out
	}
	if v, ok := r.lang.Hear(text, e.Entity, hint); ok {
		return []heardValue{{Value: v}}
	}
	return nil
}

// cued says that a name is for the slot that its cue names. In "I'm calling for Owen Clarke" the cue isn't about the name. When
// we ask whose visit it is, "my name is Mia Baker" answers that, and not who is calling.
func (r *Reader) cued(e entity, t spec.Turn, p piece, v lang.Value) bool {
	if e.asked(r.graph, t) != "" && !slices.Contains(r.collected(t, spec.ValueReading{Entity: e.id}), p.slot) {
		return false
	}
	name := words(fmt.Sprint(v.Value))
	after := words(p.text)[min(p.cue, len(words(p.text))):]
	return len(name) > 0 && slices.ContainsFunc(after[:min(2, len(after))], func(w word) bool { return strings.EqualFold(w.text, name[0].text) })
}

// piece is a part of a sentence. Its first words are the cue of its slot.
type piece struct {
	text, slot string
	cue        int
}

// pieces cuts a sentence before each cue.
func (e entity) pieces(text string) []piece {
	if len(e.cues) == 0 {
		return nil
	}
	var out []piece
	from, slot, said := 0, "", 0
	ws := words(text)
	for i := 0; i < len(ws); {
		var best cue
		for _, c := range e.cues {
			if len(c.words) > len(best.words) && c.at(ws[i:]) {
				best = c
			}
		}
		if len(best.words) == 0 {
			i++
			continue
		}
		out = append(out, piece{text[from:ws[i].from], slot, said})
		from, slot, said = ws[i].from, best.slot, len(best.words)
		i += len(best.words)
	}
	return append(out, piece{text[from:], slot, said})
}

func (c cue) at(ws []word) bool {
	if len(ws) < len(c.words) {
		return false
	}
	for i, text := range c.words {
		if !strings.EqualFold(text, ws[i].text) {
			return false
		}
	}
	return true
}

type word struct {
	text string
	from int
}

func words(text string) []word {
	var out []word
	inside := false
	for i, r := range text {
		in := unicode.In(r, unicode.L, unicode.M, unicode.N) || r == '\'' || r == '’'
		switch {
		case in && inside:
			out[len(out)-1].text += string(r)
		case in:
			out = append(out, word{string(r), i})
		}
		inside = in
	}
	return out
}

// correct asks for the name after a correction or a spelling. False: the sentence is heard as any other.
func (r *Reader) correct(e entity, text string, t spec.Turn) (lang.Value, bool) {
	if e.Type != typeName {
		return lang.Value{}, false
	}
	before := func(slot string) string {
		name, ok := t.Rejected[slot].(string)
		if !ok {
			name, _ = t.Slots[slot].(string)
		}
		return name
	}
	slot := e.asked(r.graph, t)
	asked := slot != ""
	switch {
	case asked && (t.Rejected[slot] != nil || r.lang.Spelling(text)):
	case t.Waiting == spec.WaitingConfirm && r.lang.Shape(text, r.about(t, nil)).Offered: // "sí, resérvela"
		return lang.Value{}, false
	case t.Waiting == spec.WaitingConfirm, t.Waiting == spec.WaitingChange:
		i := slices.IndexFunc(e.slots, func(s string) bool { return before(s) != "" })
		if i < 0 {
			return lang.Value{}, false
		}
		slot = e.slots[i]
	default:
		return lang.Value{}, false
	}
	have := before(slot)
	if part, ok := t.Partial[slot].(string); ok && asked { // newer than the name that was wrong
		have = part
	}
	v, ok := r.lang.Correct(text, lang.Correction{Before: have, Expected: asked})
	if ok && asked && v.Value != nil && v.Value == t.Rejected[slot] { // never give it back
		v, ok = r.lang.Correct(text, lang.Correction{Expected: true})
	}
	if !ok || !asked && v.Value == before(slot) {
		return lang.Value{}, false
	}
	if name, ok := v.Value.(string); ok && r.short(e, name) {
		v.Problem = spec.ProblemPartial
	}
	return r.rest(e, text, v, t), true
}

// short says that a name has fewer words than minWords. Only Hear knows that "de la Cruz" counts as one.
func (r *Reader) short(e entity, name string) bool {
	if len(strings.Fields(name)) < e.MinWords {
		return true
	}
	v, ok := r.lang.Hear(name, e.Entity, lang.Hint{Expected: true})
	return ok && v.Problem == spec.ProblemPartial && v.Value == name
}

// rest puts a short name after the part we had, when we are waiting for that name.
func (r *Reader) rest(e entity, text string, v lang.Value, t spec.Turn) lang.Value {
	part, _ := t.Partial[e.asked(r.graph, t)].(string)
	name, _ := v.Value.(string)
	if part == "" || v.Problem != spec.ProblemPartial || !r.short(e, name) {
		return v
	}
	for i := range text { // as the caller said it: "de la Cruz", and not "De la Cruz"
		if end := i + len(name); end <= len(text) && strings.EqualFold(text[i:end], name) {
			name = text[i:end]
			break
		}
	}
	// Hear drops a name that is said twice.
	whole, ok := r.lang.Hear(part+" "+name, e.Entity, lang.Hint{Expected: true})
	switch {
	case strings.EqualFold(part, name), ok && whole.Value == v.Value:
		if t.Asked {
			v.Problem = ""
		}
		return v
	case r.lang.Answer(text) == "no", r.refuses(text, part): // "No, Marcos" replaces Marco
		return v
	case ok && strings.EqualFold(fmt.Sprint(whole.Value), part+" "+name):
		return whole
	}
	whole = lang.Value{Value: part + " " + fmt.Sprint(v.Value)}
	if r.short(e, part+" "+fmt.Sprint(v.Value)) {
		whole.Problem = spec.ProblemPartial
	}
	return whole
}

// refuses says that the caller turns down the name we have: "It's Marcos, not Marco".
func (r *Reader) refuses(text, name string) bool {
	_, ok := r.lang.Correct(text, lang.Correction{Before: name, Expected: true, Refused: true})
	return ok
}
