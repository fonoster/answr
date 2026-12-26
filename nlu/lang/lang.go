// Package lang hears and says values: days, times, choices and names. Its subpackages hold one language each.
//
// Values are canonical, the same in every language: "monday", "09:30", and a choice is its key in the entity's values.
// A name is as it is written, each word with a capital except particles: "María del Carmen López".
package lang

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/fonoster/answr/spec"
)

// Language hears and says values, and answers questions about a sentence. Every method is pure and safe for concurrent use.
type Language interface {
	// Hear finds the value of an entity in a sentence. False: the sentence has none.
	Hear(text string, e spec.Entity, h Hint) (Value, bool)
	// Named is how many values of an entity a sentence leaves open: 2 in "Monday or Tuesday", and 1 in "Monday, no, Tuesday".
	Named(text string, e spec.Entity, h Hint) int
	// Say writes a value as it is spoken.
	Say(e spec.Entity, value any) string
	// Correct gives a person_name after a correction or a spelling. False: the sentence is not about the name.
	Correct(text string, c Correction) (Value, bool)

	// Answer is "yes" or "no" when a sentence opens with one: "no, make it Thursday". Else it is "".
	Answer(text string) string
	// Behind is what a sentence says after the yes that opens it.
	Behind(text string, a About) Behind
	// AfterNo is what a sentence says after the no that opens it, or "" when that only says that they need nothing else.
	AfterNo(text string) string
	// Same says that a sentence keeps a day or a time that we know: "the same day at four".
	Same(text string) (day, hour bool)
	// Shape is what a whole sentence does as an answer. One word that doesn't belong to it, and it does nothing.
	Shape(text string, a About) Shape
	// Joins are the words where a sentence can be cut in two: "and", "but".
	Joins() []string
	// Ors join a question to more of it, and never cut a sentence: "or".
	Ors() []string
	// AsksAbout says that a clause has the form of a question about something, and gives what comes before it: "a cleaning" in
	// "a cleaning, how much". Detail says that it asks for a price, a duration or the like. Not "do you have anything on
	// Friday", which asks for a value.
	AsksAbout(text string) (before string, detail, ok bool)
	// PointsBack says that a clause chooses what was just said, as in "I'd like to book one for Friday", and gives the rest of
	// it. Task says that it starts a task, so the choice can come anywhere: "when can I get one?"
	PointsBack(text string, task bool) bool
	// Unfinished says that a sentence stops in the middle ("I'd like to"), or thinks aloud ("let me see").
	Unfinished(text string) bool
	// Unsure says that a sentence has no answer, and that no more is coming: "I don't know".
	Unsure(text string) bool
	// Aside says that a sentence may be for someone else: "hang on".
	Aside(text string) bool
	// Spelling says that a sentence has a word in letters: a run of 3 or more, as in Correct.
	Spelling(text string) bool
	// FirstNameOnly says that the caller gives only a first name: "First name, Marco."
	FirstNameOnly(text string) bool
	// Idle gives the words that nobody has to answer: since when something hurts, and next to a day the part of it, since the
	// time is asked next. None when the text turns something down: "Friday, but not in the afternoon".
	Idle(text string, day bool) []string
	// Asks says that a text has a question, also without its mark: "it's fine but how long does it take".
	Asks(text string) bool
	// Adds says what a word adds to what was heard, given the word before it. Small: nothing, like "please", "at" next to a time,
	// or the "morning" of "good morning". When: something about when, that no value has: "after", or "morning" without a time.
	Adds(word, before string, h Heard) (small, when bool)
	// WantsAgain says that the caller wants to hear something once more: "what were your hours again?"
	WantsAgain(text string) bool
}

// Correction is what is known when a caller may correct their name.
type Correction struct {
	Before   string // the name we have, or had before the caller said it was wrong. Empty when there was none
	Expected bool   // we just asked for the name
	Refused  bool   // only a sentence that turns Before down is a correction: "it's Sofia, not Safia"
}

// Heard are the kinds of values that a sentence gave.
type Heard struct{ Time, Day, Name bool }

// Hint is what is known about the call when a sentence is heard.
type Hint struct {
	Expected bool     // we just asked for this entity, so "nine" alone is a time
	Alone    bool     // a bare number counts as a time when the sentence says nothing else: "no, eleven"
	Known    bool     // we have a name, and this can be about somebody else: "one for my husband"
	Date     string   // the date of the call, "2026-12-23"
	Things   []string // what a visit can be for ("cleaning"), so "my cleaning on Thursday" is a visit they have
}

// Value is what was heard.
type Value struct {
	Value   any    // nil when Problem is spec.ProblemInvalid
	Problem string // "", spec.ProblemInvalid or spec.ProblemPartial
}

// Entity types that this package understands.
const (
	typeChoice  = "choice"
	typeWeekday = "weekday"
	typeTime    = "time"
	typeName    = "person_name"
)

// Grammar is what a language package supplies. New makes a Language of it.
type Grammar interface {
	// Days finds every day in a sentence, in order.
	Days(s Sentence, c Calendar) []Mention
	// Times finds every time in a sentence, in order. The numbers of days are not times.
	Times(s Sentence, days []Mention) []Mention
	// Refused says that the caller turns a value down, by the words before it or by the words after it.
	Refused(s Sentence, m Mention) (before, after bool)
	// Elsewhere says that a day or time is not about the visit they want: it belongs to one they have, or to their own life.
	Elsewhere(s Sentence, m Mention, all []Mention, things []Sentence) bool
	// Opens says that a clause starts at the word i, although no punctuation comes before it: "but", "can I".
	Opens(s Sentence, i int, all []Mention) bool
	// Splits says where the clause of b starts, when a and b are of one kind and each has its own: "Friday works Monday
	// doesn't". It is 0 when they share one, such as a list.
	Splits(s Sentence, a, b Mention) int
	// Stance says what a clause does with its values, and the word that decides it. A clause without values is Turned when
	// it turns down what came before ("but I can't"), and Wanted when it takes it back ("but it'll do").
	Stance(s Sentence, c Clause, in []Mention, things []Sentence) (stance Stance, at int)
	// Joined says that b shares the fate of a, another value of its kind: "not Monday or Tuesday".
	Joined(s Sentence, a, b Mention) bool
	// Linked says that a day and a time are one moment: "my 10 o'clock on Thursday". Last is true when nothing follows b.
	Linked(s Sentence, a, b Mention, last bool) bool
	// SayDay writes a canonical day.
	SayDay(day string) string
	// SayTime writes a time of the 24-hour clock.
	SayTime(hour, minute int) string
	// Names is what the language says around a name. It isn't changed.
	Names() *Names
	// Talk is what the language says to answer, to think aloud or to talk to someone else. It isn't changed.
	Talk() *Talk
	// Letter reads a letter that the caller spells at i: "s", "f as in Frank" or "double t". When there is none, to is 0.
	// A word that only joins letters gives none of them, with its to.
	Letter(w Written, i int) (letters string, to int)
}

// New makes a Language of a Grammar.
func New(g Grammar) Language { return language{g} }

// About is what a yes answers.
type About struct {
	Said     []string // the values so far and in the sentence, as they are spoken
	Times    []string // the times among them, "10:30". Only a whole one is repeated: "ten" isn't ten thirty
	Question string   // what it answers. Its words add nothing: "shall I move your visit?", "yes, move my visit"
	When     bool     // it settles a day or a time, so one that doesn't suit is an objection. Else it is only a reason
}

// Behind is what comes after a yes.
type Behind struct {
	Opens   bool   // the sentence opens with a yes, or with words that agree
	Text    string // the words behind it. "" when they are only polite, agree too, or repeat values
	Objects Objection
	Asks    bool   // it is a question
	Marked  bool   // the sentence ends in a question mark, or has the order of a question: "is that right". Asks is also by its first word: "yes, should be fine"
	Alters  bool   // one of its clauses asks to change what we have, and not to what: "change it"
	To      string // the clause that asks for a new value: "make it eleven"
	Joined  bool   // it starts with "and"
	Adds    bool   // the same, or "and" comes after more of the yes: "yes, that's right, and where are you?"
	Notes   bool   // the whole sentence can be only a thank-you: "okay, thanks"
	Clear   bool   // a firm yes, and then only questions that set no condition, take nothing back and don't doubt: "yes, please. And what do I bring?"
	Depends bool   // it has a condition: "as long as"
	Holds   bool   // it asks what a yes would cost, so they may not want it after the answer: "and is there a fee for that?"
}

// Shape is what a whole sentence does as an answer to a question. A question or a negation is none of them, but for Changes.
type Shape struct {
	Requests bool   // asks to do something to it, in words that don't say what: "cancel it"
	Offered  bool   // the same, with the verb of the question: "book it", after "shall I book it?"
	Keeps    bool   // only asks to leave it as it is: "keep it"
	Changes  bool   // only asks to change what was just said: "can we change it to Thursday?"
	Names    bool   // the same, and only says to what: "make it ten thirty", which can be what we have
	Suits    bool   // only says that a value is good: "Friday works"
	Leads    bool   // opens with a request: "can you"
	Leaves   bool   // agrees, and says goodbye: "okay, bye"
	Meets    string // what comes after "see you" when we don't know it, such as another day: "great, see you Thursday"
	Bye      bool   // only says goodbye, with a thank-you or without: "thanks, bye"
	Done     bool   // needs nothing else, after "anything else?": "that's it"
	Over     bool   // the same, after a no: "no, that's all"
	Fine     bool   // agrees, after a question that takes a yes: "all good"
}

// Objection is how the words behind a yes turn it around, by the words alone. They are never a complete list.
type Objection int

const (
	NoObjection Objection = iota
	But                   // something else follows, which can be only a question: "but"
	Changes               // asks for a change, which can be what the yes is about: "change the date"
	Objects               // "that's wrong", "another day"
	TakenBack             // "wait, no"
)

type language struct{ grammar Grammar }

func (l language) Hear(text string, e spec.Entity, h Hint) (Value, bool) {
	if e.Type == typeName {
		return l.hearName(text, e, h)
	}
	s := Parse(text)
	switch e.Type {
	case typeChoice:
		if m, ok := last(l.keep(s, choices(s, e.Values), nil)); ok {
			return Value{Value: m.choice}, true
		}
	case typeWeekday:
		if m, ok := last(l.moments(s, h, Day)); ok {
			return offered(Weekdays[max(m.Weekday, 0)], m.Weekday != NoWeekday && (e.Values == nil || has(e.Values, Weekdays[m.Weekday])))
		}
	case typeTime:
		if len(e.Values) == 0 {
			return Value{}, false
		}
		alone := h.Alone && l.alone(text, s, l.grammar.Times(s, nil))
		times := slices.DeleteFunc(l.moments(s, h, Time), func(m Mention) bool {
			return m.Weak && !h.Expected && !(alone && m.Hour != 1) // "one" is seldom an hour
		})
		if m, ok := last(times); ok {
			for _, hour := range m.hours() {
				if key := fmt.Sprintf("%02d:%02d", hour, m.Minute); has(e.Values, key) {
					return Value{Value: key}, true
				}
			}
			return offered("", false)
		}
	}
	return Value{}, false
}

func (l language) Say(e spec.Entity, value any) string {
	text := fmt.Sprint(value)
	if v := e.Values[text]; v.Say != "" {
		return v.Say
	}
	switch e.Type {
	case typeChoice:
		return strings.ReplaceAll(text, "_", " ")
	case typeWeekday:
		if slices.Contains(Weekdays[:], text) {
			return l.grammar.SayDay(text)
		}
	case typeTime:
		if hour, minute, ok := clock(text); ok {
			return l.grammar.SayTime(hour, minute)
		}
	}
	return text
}

// moments are the days or times of the visit the caller wants. Both kinds are read, since one can say what the other is.
func (l language) moments(s Sentence, h Hint, kind Kind) []Mention {
	days := l.grammar.Days(s, newCalendar(h.Date))
	all := slices.Concat(days, l.grammar.Times(s, days))
	slices.SortStableFunc(all, func(a, b Mention) int { return a.From - b.From })
	things := make([]Sentence, len(h.Things))
	for i, thing := range h.Things {
		things[i] = Parse(thing)
	}
	return slices.DeleteFunc(l.keep(s, all, things), func(m Mention) bool { return m.Kind != kind })
}

func (l language) Named(text string, e spec.Entity, h Hint) int {
	s := Parse(text)
	var all []Mention
	var things []Sentence
	kind := Choice
	switch e.Type {
	case typeChoice:
		all = choices(s, e.Values)
	case typeWeekday, typeTime:
		if e.Type == typeWeekday {
			kind = Day
		} else {
			kind = Time
		}
		days := l.grammar.Days(s, newCalendar(h.Date))
		all = slices.Concat(days, l.grammar.Times(s, days))
		slices.SortStableFunc(all, func(a, b Mention) int { return a.From - b.From })
		for _, thing := range h.Things {
			things = append(things, Parse(thing))
		}
	}
	fates := l.fates(s, all, things)
	var named, turned []Mention
	for i, m := range all {
		if i > 0 && l.fixes(s, all[i-1].To, m.From) {
			named = nil
		}
		like := func(o Mention) bool { return o.same(m) && o.choice == m.choice }
		switch {
		case m.Kind != kind || fates[i] == elsewhere || m.Weak && !h.Expected:
		case fates[i] == refused:
			turned = append(turned, m)
			before, _ := l.grammar.Refused(s, m)                                // "Tuesday, not Friday" is clear
			if !before && len(named) > 0 && !slices.ContainsFunc(named, like) { // "Monday I'm busy, that won't work Wednesday"
				named = append(named, m)
			}
		case slices.ContainsFunc(turned, like): // "never Wednesday, I'm there on Wednesdays"
			named = append(named, m, m)
		case !slices.ContainsFunc(named, like):
			named = append(named, m)
		}
	}
	return len(named)
}

// fixes says that the words from from up to to replace what came before them: "no, wait".
func (l language) fixes(s Sentence, from, to int) bool {
	n := l.grammar.Names()
	for i := from; i < to; i++ {
		if n.Fix[s.Text(i)] || s.Find(i, to, n.Means) == i {
			return true
		}
	}
	return false
}

type fate int

const (
	kept fate = iota
	refused
	elsewhere
)

// keep drops what the caller turns down, and what is not about the visit they want.
func (l language) keep(s Sentence, all []Mention, things []Sentence) []Mention {
	fates := l.fates(s, all, things)
	var out []Mention
	for i, m := range all {
		if fates[i] == kept {
			out = append(out, m)
		}
	}
	return out
}

func (l language) fates(s Sentence, all []Mention, things []Sentence) []fate {
	fates := make([]fate, len(all))
	linked := make([]bool, len(all)) // it got its fate from the other half of the same moment
	for i, m := range all {
		before, after := l.grammar.Refused(s, m)
		switch {
		case before || after:
			fates[i] = refused
		case m.Kind != Choice && l.grammar.Elsewhere(s, m, all, things):
			fates[i] = elsewhere
		}
		for j := i - 1; j >= 0; j-- {
			p := all[j]
			switch {
			case p.To > m.From:
			case p.Kind == m.Kind && l.grammar.Joined(s, p, m):
				if fates[i] == kept {
					fates[i] = fates[j]
				} else if after && fates[j] == kept { // "Monday and Tuesday don't work"
					fates[j] = refused
				}
			// "Not at nine on Friday" turns down the time and keeps the day.
			case p.Kind != m.Kind && fates[i] == kept && !linked[j] && !(fates[j] == refused && p.Kind == Time) &&
				l.grammar.Linked(s, p, m, i == len(all)-1):
				fates[i] = fates[j]
				linked[i] = fates[j] != kept
			}
		}
	}
	if len(all) > 0 && all[0].Kind != Choice {
		l.weigh(s, all, fates, things)
	}
	return fates
}

// choices finds every name of a value. Of names inside one another, only the longest counts.
func choices(s Sentence, values map[string]spec.EntityValue) []Mention {
	var found []Mention
	for _, key := range slices.Sorted(maps.Keys(values)) {
		names := append([]string{strings.ReplaceAll(key, "_", " "), values[key].Say}, values[key].Synonyms...)
		for _, name := range names {
			words := Parse(name)
			for i := range s {
				if to, ok := s.Name(i, words); ok {
					found = append(found, Mention{Kind: Choice, From: i, To: to, choice: key})
				}
			}
		}
	}
	slices.SortStableFunc(found, func(a, b Mention) int {
		if a.From != b.From {
			return a.From - b.From
		}
		return b.To - a.To
	})
	var out []Mention
	for _, m := range found {
		if len(out) == 0 || m.To > out[len(out)-1].To {
			out = append(out, m)
		}
	}
	return out
}

func last(ms []Mention) (Mention, bool) {
	if len(ms) == 0 {
		return Mention{}, false
	}
	return ms[len(ms)-1], true
}

func offered(value string, ok bool) (Value, bool) {
	if !ok {
		return Value{Problem: spec.ProblemInvalid}, true
	}
	return Value{Value: value}, true
}

func has(values map[string]spec.EntityValue, key string) bool {
	_, ok := values[key]
	return ok
}
