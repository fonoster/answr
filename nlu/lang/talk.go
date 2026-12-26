package lang

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// blank is a place for a value in the text of a line: "{day}".
var blank = regexp.MustCompile(`\{[^}]*\}`)

// Talk is what a language says to answer, to think aloud or to talk to someone else. Each language writes its own.
type Talk struct {
	Small    Words    // add nothing to what was understood: "please", "the"
	Clock    Words    // the same, next to a time: "at", "thirty"
	Days     Words    // the same, next to a day: "tomorrow"
	Parts    Words    // the parts of a day. They say something without a time: "Friday morning"
	Limits   Words    // say when, or when not, and are no value: "after", "except"
	Since    Phrases  // say since when something hurts, which nobody has to answer: "hurting since yesterday"
	Refuses  Phrases  // turn something down or set a limit, besides No and Nots: "only", "without"
	Needs    Phrases  // ask for something, or say that they need it, anywhere in a sentence: "can we", "I need"
	Greets   Words    // before a part of a day, make it a greeting: "good"
	Within   Words    // before a part of a day that is also a day, make it a part: the "la" of "por la mañana"
	Called   Words    // the same as Small, next to a name: "surname"
	Openers  Words    // can come before an answer: "oh", "well"
	Yes, No  Phrases  // an answer when a sentence opens with one
	Agree    Phrases  // a yes only when the sentence has nothing else: "sounds good"
	Polite   Phrases  // can be with those: "please"
	Neither  Phrases  // open like an answer and aren't one: "no problem"
	Links    Phrases  // join two parts of a sentence, so an answer can come after them: "and", "I mean"
	Joins    Phrases  // those that add: "and"
	Cuts     []string // can cut a sentence in two: "and", "but"
	Ors      []string // join like those, and never cut: "a cleaning or a whitening"
	Details  Phrases  // ask about a value, anywhere: "how much", "cost"
	About    Phrases  // the same, where a clause starts: "do you"
	Maybe    Phrases  // start like About, and ask for a value: "do you have"
	Takes    Phrases  // choose what comes after them: "book", "go with"
	That     Phrases  // mean what was just said: "one", in "I'd like to book one for Friday"
	After    Words    // can come after That, when it means nothing else: "for". Not "o'clock"
	Stressed Words    // are another word without their accent, so they need it when a word follows: "sí", "sé"

	Objects    Phrases // object to something, anywhere after a yes: "wrong", "another day"
	When       Phrases // the same, only when the yes settles a day or a time: "do you have a later time"
	Reasons    Phrases // why a day or a time doesn't suit. When there is none to settle, a reason to say yes: "I can't make it"
	Changes    Phrases // ask for a change: "change the date"
	Turns      Phrases // turn a yes around, unless one of Approves follows: "but"
	TurnsFirst Phrases // the same, only where a clause starts: "wait"
	Stays      Phrases // leave a yes as it is, although a part of them is in the lists above or in No: "no need to"
	Approves   Phrases // a clause that takes back a turn: "but that's fine"
	Harmless   Phrases // add nothing to a yes: "book it"
	Coming     Phrases // the same, only when the yes settles a day or a time: "I'll be there". Else they object
	Around     Words   // can be next to a value that is said again: "it's for Ana"
	Asks       Phrases // open a question: "how much"
	Inverts    Phrases // open a question by their order, which "that is right" doesn't have: "is that". Empty where the order says nothing
	Holds      Phrases // ask what a yes would cost: "is there a fee"
	Firm       Phrases // agree and leave no doubt, besides those of Yes: "go ahead"
	Conditions Phrases // set a condition for a yes, anywhere after it: "as long as"
	Doubts     Phrases // leave no clear yes, anywhere after it: "I think"
	Points     Phrases // the same, since they are about what the yes is for: "which one", "can my sister take it"
	Wishes     Phrases // the same, only where a clause starts: "I need"
	Reports    Phrases // have a word of those three and do none of it: "do you know if"

	Requests Phrases // ask to do something, without saying to what: "cancel it"
	NoVerb   Words   // fit there and ask for nothing: "not that one"
	Alter    Phrases // fit there and ask for something else than what we have: "change it"
	Keeps    Phrases // fit there and ask to leave it as it is: "keep it"
	Wants    Phrases // can open such a request: "I want to". Not a question: "can I cancel it" isn't a yes
	Offers   Phrases // come before the verb of a question that takes a yes: "shall I"
	Leads    Phrases // can open a request to change something: "can we"
	Change   Phrases // come before a new value: "make it"
	Part     Phrases // say what to change, and not to what: "change the date"
	Rest     Phrases // can be next to those: "instead", "but keep"
	Another  Phrases // the same, only as a whole sentence: "a different time"
	Suits    Phrases // say that the value before them is good: "works for me"
	Near     Words   // can be next to a value: "at"
	Farewell Phrases // "goodbye"
	Then     Phrases // those of Meet that are a yes by themselves, when the question has a time: "I'll see you then"
	Meet     Phrases // the same, from someone who is coming: "see you then". So it isn't a yes to a cancel
	Notes    Phrases // agree, as whole sentences, or only thank: "okay thanks"
	SameDay  Phrases // "the same day"
	SameTime Phrases // "the same time"
	Nots     Words   // right before those, turn them down: "not the same day"
	Bare     Phrases // can be next to a bare number that is a time: "I said"
	Vague    Phrases // agree, but not before a goodbye: "good, bye" sounds like "good bye"
	Done     Phrases // "that's it", after "anything else?"
	Fine     Phrases // "all good", after a question that takes a yes

	// What a word can be a form of, where a verb changes with who does it: "cancelo", "cancélela". Nil where it doesn't.
	Verb func(word string) []string
	Does Words // verbs that say it with the word after them: "hago la reservación"

	Unsure  Phrases // end a sentence: "I don't know"
	Hanging Words   // end a sentence that isn't over: "the". With an accent it is another word: "él"
	Stalls  Phrases // the same, for more than one word: "let me see"
	Opens   Phrases // the same, only when they are the whole sentence: "my daughter"
	Ends    Phrases // end a sentence that is over, although their last word is in Hanging: "I think so"

	Aside      Phrases // may be for someone else: "hang on"
	AsideAlone Phrases // the same, with nothing else in the clause
	FirstName  Phrases // "first name"
	Again      Phrases // want to hear it once more: "again"
	Pardon     Phrases // the same, only at the start and without a "but" after them: "sorry"
}

func (l language) Answer(text string) string {
	t, w := l.grammar.Talk(), l.written(text)
	if t.unsure(w) {
		return ""
	}
	i, agrees := 0, false
	for i < len(w.Sentence) {
		if to := t.at(w, i, t.Agree); to > i {
			i, agrees = to, true
		} else if to := t.at(w, i, t.Polite); to > i {
			i = to
		} else if t.Openers[w.Text(i)] {
			i++
		} else {
			break
		}
	}
	if i == len(w.Sentence) {
		if agrees && !asks(text) {
			return "yes"
		}
		return ""
	}
	answer, to := t.answer(w, i)
	if answer == "no" {
		for i := to; i < len(w.Sentence); i++ {
			if later, _ := t.answer(w, i); later == "yes" && t.starts(w, i, to) { // "no, wait, yes" is neither
				return ""
			}
		}
	}
	return answer
}

func (l language) Behind(text string, a About) Behind {
	t, w := l.grammar.Talk(), l.written(text)
	first := t.opening(w)
	b := Behind{Opens: first > 0, Asks: asks(text), Marked: asks(text)}
	approved := false
	b.Objects, approved = l.objection(w, first, a)
	i := first
	for i < len(w.Sentence) {
		to := t.at(w, i, t.Links)
		b.Joined = b.Joined || to > i && t.at(w, i, t.Joins) == to
		if to == i {
			break
		}
		i = to
	}
	for k := first; k < len(w.Sentence) && !b.Adds; k++ {
		before := w
		before.Sentence = w.Sentence[:k]
		b.Adds = t.at(w, k, t.Joins) > k && l.harmless(before, first, a)
	}
	if !approved && !l.harmless(w, first, a) {
		b.Text = strings.Join(w.Raw[i:], " ")
	}
	for i < len(w.Sentence) {
		to := max(t.at(w, i, t.Links), t.at(w, i, t.Turns), t.at(w, i, t.TurnsFirst))
		if to == i && t.Openers[w.Text(i)] {
			to++
		}
		if to == i {
			break
		}
		i = to
	}
	b.Marked = b.Marked || t.at(w, i, t.Inverts) > i
	b.Asks = b.Asks || t.at(w, i, t.Asks) > i
	b.Alters, b.To = l.alters(w, first)
	b.Notes = w.Whole(Clause{From: 0, To: len(w.Sentence)}, t.Notes)
	b.Holds = w.Find(first, len(w.Sentence), t.Holds) >= 0
	b.Depends = l.finds(w, first, t.Conditions)
	b.Clear = first > 0 && !b.Depends && b.Objects == NoObjection && !b.Holds && l.clear(w, first, a)
	return b
}

// clear says that a firm yes is over before something else starts, and that nothing after it takes any of the yes away. In
// doubt it isn't clear, since a clear yes can write whatever the rest says.
func (l language) clear(w Written, first int, a About) bool {
	t, end := l.grammar.Talk(), len(w.Sentence)
	from := -1 // where the rest starts
	for i := first; i < end && from < 0; i++ {
		before := w
		before.Sentence = w.Sentence[:i]
		stop := w.Stop(i)
		starts := stop == '.' || stop == '!' || stop == '?' || t.at(w, i, t.Joins) > i || t.at(w, i, t.Asks) > i && t.starts(w, i, first)
		if starts && l.harmless(before, first, a) {
			from = i
		}
	}
	if from < 0 {
		return false
	}
	firm := false
	for i := range from {
		answer, _ := t.answer(w, i)
		to := t.at(w, i, t.Firm)
		firm = firm || answer == "yes" || to > i && to <= from
	}
	begin := from
	for begin < end {
		to := t.at(w, begin, t.Links)
		if to == begin && t.Openers[w.Text(begin)] {
			to++
		}
		if to == begin {
			break
		}
		begin = to
	}
	if !firm || begin == end || t.at(w, begin, t.Inverts) > begin || l.finds(w, from, t.Doubts) || w.Find(from, end, t.Points) >= 0 || l.namesBooking(w, from) || l.asksOfSomeone(w, begin) { // "yes, and is that right?"
		return false
	}
	for i := from; i < end; i++ {
		if answer, _ := t.answer(w, i); answer == "no" || t.starts(w, i, from) && t.at(w, i, t.Wishes) > i && t.at(w, i, t.Reports) == i {
			return false
		}
	}
	return l.onlyAsks(w, begin, a)
}

// namesBooking says that the sentence has a word for what callers have, from a word on: "how many reservations do I have?".
func (l language) namesBooking(w Written, from int) bool {
	booked := l.grammar.Names().Booked
	for i := from; i < len(w.Sentence); i++ {
		if booked[w.Text(i)] || booked[plain(w.Text(i))] {
			return true
		}
	}
	return false
}

// asksOfSomeone says that a question is about somebody by name: "can Ana go?".
func (l language) asksOfSomeone(w Written, from int) bool {
	to := l.grammar.Talk().Asks
	for i := from; i < len(w.Sentence); i++ {
		next := l.grammar.Talk().at(w, i, to)
		if next > i && next < len(w.Sentence) && next < len(w.Raw) {
			if name := []rune(w.Raw[next]); len(name) > 1 && unicode.IsUpper(name[0]) && unicode.IsLetter(name[1]) {
				return true
			}
		}
	}
	return false
}

// finds says that the sentence has one of the phrases from a word on, outside those that only report: "do you know if".
func (l language) finds(w Written, from int, p Phrases) bool {
	t := l.grammar.Talk()
	for i := from; i < len(w.Sentence); i++ {
		if to := t.at(w, i, t.Reports); to > i {
			i = to - 1
		} else if t.at(w, i, p) > i {
			return true
		}
	}
	return false
}

// onlyAsks says that each sentence from a word on is a question, or says nothing, like "thanks".
func (l language) onlyAsks(w Written, from int, a About) bool {
	t := l.grammar.Talk()
	for start := from; start < len(w.Sentence); {
		end := start + 1
		for end < len(w.Sentence) && !strings.ContainsRune(".!?", w.Stop(end)) {
			end++
		}
		one := w
		one.Sentence = w.Sentence[:end]
		if t.at(w, start, t.Asks) == start && w.Sentence[end-1].Stop != '?' && !l.harmless(one, start, a) {
			return false
		}
		start = end
	}
	return true
}

func (l language) AfterNo(text string) string {
	t, w := l.grammar.Talk(), l.written(text)
	i, no := 0, 0 // no is where the last one ends
	for i < len(w.Sentence) {
		answer, to := t.answer(w, i)
		if answer == "no" {
			no = to
		}
		if to = max(to, t.at(w, i, t.Agree), t.at(w, i, t.Polite)); to == i && t.Openers[w.Text(i)] {
			to++
		}
		if to == i {
			break
		}
		i = to
	}
	end := len(w.Sentence)
	for from := i; from >= i && end > i; { // "no, that's all, thanks, bye"
		if from = max(w.start(end, t.Polite, true), w.start(end, t.Farewell, true)); from >= i {
			end = from
		}
	}
	rest := Clause{From: i, To: end}
	thanks := w.Whole(Clause{From: no, To: len(w.Sentence)}, t.Notes)
	if done := t.at(w, i, t.Done); done > i && w.Find(done, len(w.Sentence), t.Turns) < 0 { // "no, that's it, thank you, we're going"
		thanks = thanks || t.at(w, done, t.Polite) > done
	}
	if no == 0 || thanks || i == end || w.Whole(rest, t.Done) || w.Whole(rest, t.Fine) {
		return ""
	}
	return strings.Join(w.Raw[i:], " ")
}

func (l language) Same(text string) (day, hour bool) {
	t, w := l.grammar.Talk(), l.written(text)
	has := func(ps Phrases) bool {
		i := w.Find(0, len(w.Sentence), ps)
		return i >= 0 && !t.Nots[w.Text(i-1)]
	}
	return has(t.SameDay), has(t.SameTime)
}

// alone says that nothing but small words is around the times.
func (l language) alone(text string, s Sentence, times []Mention) bool {
	t, w := l.grammar.Talk(), l.written(text)
	if len(w.Sentence) != len(s) { // a time in digits is more than one word there
		return false
	}
	for i := 0; i < len(s); {
		to := i
		for _, m := range times {
			if i == m.From {
				to = m.To
			}
		}
		for _, ps := range []Phrases{t.Yes, t.No, t.Agree, t.Polite, t.Links, t.Change, t.Rest, t.Bare} {
			to = max(to, t.at(w, i, ps))
		}
		if to == i && (t.Openers[s.Text(i)] || t.Near[s.Text(i)]) {
			to++
		}
		if to == i {
			return false
		}
		i = to
	}
	return true
}

// objection is the strongest one after first. Approved says that the sentence ends by taking it back: "it's late, but fine".
func (l language) objection(w Written, first int, a About) (found Objection, approved bool) {
	t := l.grammar.Talk()
	but := false
	var verbs []string
	if t.Verb != nil {
		verbs = l.offered(a.Question)
	}
	for i := first; i < len(w.Sentence); i++ {
		if t.does(w.Text(i), verbs) { // "sí, resérvela", at "¿la reservo?"
			continue
		}
		coming := max(t.at(w, i, t.Coming), t.at(w, i, t.Meet))
		if to := max(t.at(w, i, t.Neither), t.at(w, i, t.Stays), t.at(w, i, t.Harmless)); to > i && (a.When || to >= coming) {
			i = to - 1
			continue
		}
		reason := t.at(w, i, t.Reasons)
		if reason > i && !a.When {
			i = reason - 1
			continue
		}
		start := i+first > 0 && t.starts(w, i, first) // without a yes before it, "actually" opens one
		if to := t.at(w, i, t.No); start && to > i {
			if !t.approves(w, to) {
				return TakenBack, false
			}
			i = to - 1
			continue
		}
		if to := t.at(w, i, t.Changes); to > i {
			found = max(found, Changes)
			i = to - 1
			continue
		}
		if t.at(w, i, t.Objects) > i || reason > i || a.When && t.at(w, i, t.When) > i || !a.When && coming > i {
			found = Objects
		}
		turn := t.at(w, i, t.Turns)
		if start {
			turn = max(turn, t.at(w, i, t.TurnsFirst))
		}
		if i == first && first > 0 { // "yes, hang on". Later, it can be for someone else
			turn = max(turn, t.at(w, i, t.Aside))
		}
		switch {
		case turn == i:
		case !t.approves(w, turn) && (a.When || t.at(w, turn, t.Reasons) == turn):
			but = true
		case l.harmless(w, turn, a):
			return NoObjection, true
		}
	}
	switch {
	case but && found == NoObjection:
		return But, false
	case but:
		return Objects, false
	}
	return found, false
}

// harmless says that everything from i on is polite, agrees, or repeats a value.
func (l language) harmless(w Written, i int, a About) bool {
	t := l.grammar.Talk()
	told := l.told(w, a)
	asked := Words{}
	var verbs []string
	if n := len(w.Sentence); n > 0 && w.Sentence[n-1].Stop != '?' {
		if t.Verb != nil {
			verbs = l.offered(a.Question)
		}
		for _, word := range l.written(blank.ReplaceAllString(a.Question, "")).Sentence {
			asked[word.Text] = true
		}
	}
	known := len(told.said)+len(asked)+len(told.times) > 0
	for i < len(w.Sentence) {
		word := w.Text(i)
		to := told.at(i)
		for _, ps := range []Phrases{t.Yes, t.Harmless, t.Stays, t.Neither, t.Agree, t.Polite, t.Approves, t.Links} {
			to = max(to, t.at(w, i, ps))
		}
		if a.When {
			to = max(to, t.at(w, i, t.Coming), t.at(w, i, t.Meet))
		} else {
			to = max(to, t.at(w, i, t.Reasons))
		}
		if to == i && (t.Openers[word] || asked[word] ||
			known && t.Around[word] || t.does(word, verbs)) {
			to++
		}
		if no := t.at(w, i, t.No); no > to {
			if !t.approves(w, no) { // "yeah, no, that's fine"
				return false
			}
			to = no
		}
		if to == i {
			return false
		}
		i = to
	}
	return true
}

// told are the values that a sentence can say again.
type told struct {
	said  Words
	times [][]string
	words []string // of the sentence
}

func (l language) told(w Written, a About) told {
	v := told{said: Words{}}
	for _, text := range a.Said {
		for _, word := range l.written(text).Sentence {
			v.said[word.Text] = true
		}
	}
	for _, text := range a.Times {
		v.times = append(v.times, l.ways(text)...)
	}
	for _, word := range w.Sentence {
		v.words = append(v.words, word.Text)
	}
	return v
}

// at is where the value at i ends, or i.
func (v told) at(i int) int {
	to := i
	if v.said[v.words[i]] || v.said[strings.TrimSuffix(v.words[i], "s")] {
		to++
	}
	for _, way := range v.times {
		if slices.Equal(way, v.words[i:min(i+len(way), len(v.words))]) {
			to = max(to, i+len(way))
		}
	}
	return to
}

func (l language) Shape(text string, a About) Shape {
	t, w := l.grammar.Talk(), l.written(text)
	end := len(w.Sentence)
	for end > 0 {
		from := w.start(end, t.Polite, true)
		if from < 0 {
			break
		}
		end = from
	}
	skip := func(i int, words Words, lists ...Phrases) int {
		for i < end {
			to := i
			for _, ps := range lists {
				to = max(to, t.at(w, i, ps))
			}
			if to == i && words[w.Text(i)] {
				to++
			}
			if to == i || to > end {
				break
			}
			i = to
		}
		return i
	}
	whole := func(i int, ps Phrases) bool { return i < end && w.Whole(Clause{From: i, To: end}, ps) }

	var s Shape
	for i := 0; i < end && !s.Changes; {
		s.Changes, s.Names = l.changes(w, i, end, a)
		to := i
		for _, ps := range []Phrases{t.Yes, t.No, t.Agree, t.Polite, t.Turns, t.TurnsFirst} {
			to = max(to, t.at(w, i, ps))
		}
		if to == i && !t.Openers[w.Text(i)] {
			break
		}
		i = max(to, i+1)
	}
	leads := skip(0, t.Openers, t.Yes, t.No, t.Polite, t.Agree, t.Joins)
	s.Leads = t.at(w, leads, t.Leads) > leads
	if asks(text) {
		return s
	}

	from := skip(0, t.Openers, t.Yes, t.Polite)
	after := skip(0, t.Openers, t.Yes, t.Polite, t.Agree)
	s.Done = whole(from, t.Done) || whole(after, t.Done)
	thanks := end < len(w.Sentence) || skip(0, t.Openers, t.Yes) < from
	refuses := skip(0, t.Openers, t.No, t.Polite)
	s.Over = refuses > from && whole(refuses, t.Done)
	s.Fine = whole(from, t.Fine) && !(thanks && whole(from, t.Done)) // "all good, thanks" can be "no, thanks"
	verb := skip(after, nil, t.Wants, t.Polite)
	s.Keeps = whole(verb, t.Keeps)
	if whole(verb, t.Requests) && !s.Keeps && !t.NoVerb[w.Text(verb)] && !whole(verb, t.Alter) {
		s.Requests = true
		s.Offered = w.Text(verb) != "" && t.does(w.Text(verb), l.offered(a.Question))
	}
	s.Suits = l.suits(w, from, end, a)
	bye := skip(0, t.Openers, t.Polite, t.Agree)
	s.Bye = whole(bye, t.Farewell) || whole(bye, t.Meet)

	agrees := false
	for i := 0; i < end; {
		if !a.When && w.Whole(Clause{From: 0, To: i}, t.Notes) {
			agrees = false // "okay, thanks, bye", at a cancel
		}
		if whole(i, t.Farewell) || whole(i, t.Meet) {
			s.Leaves = agrees && (a.When || !whole(i, t.Meet)) || a.When && whole(i, t.Then)
			break
		}
		if meets := t.at(w, i, t.Meet); meets > i && l.repeats(w, meets, end, a) { // "great, see you Thursday"
			s.Leaves = a.When
			break
		} else if meets > i && a.When {
			s.Meets = strings.Join(w.Raw[meets:end], " ")
			break
		}
		to := t.at(w, i, t.Agree)
		agrees = agrees || to > i && t.at(w, i, t.Vague) < to
		if to = max(to, t.at(w, i, t.Polite)); to == i && !agrees && t.Openers[w.Text(i)] { // not "okay, sorry, bye"
			to++
		}
		if to == i {
			break
		}
		i = to
	}
	return s
}

// changes says that the words from i to end only ask to change something, and if they only name what to change it to.
func (l language) changes(w Written, i, end int, a About) (changes, names bool) {
	t, told := l.grammar.Talk(), l.told(w, a)
	whole := func(i int, ps Phrases) bool { return i < end && w.Whole(Clause{From: i, To: end}, ps) }
	at := max(i, t.at(w, i, t.Leads))
	if whole(i, t.Another) || whole(i, t.Alter) || whole(at, t.Alter) {
		return true, false
	}
	to := t.at(w, at, t.Change)
	names = to > at
	if to = max(to, t.at(w, at, t.Part)); to == at {
		return false, false
	}
	value := false
	for to < end {
		next := told.at(to)
		value = value || next > to
		if next == to && (t.Near[w.Text(to)] || t.Openers[w.Text(to)]) {
			next++
		}
		next = max(next, t.at(w, to, t.Polite))
		if next == to {
			names = false
			for _, ps := range []Phrases{t.Rest, t.Links, t.Turns, t.Suits} {
				next = max(next, t.at(w, to, ps))
			}
		}
		if next == to || next > end {
			return false, false
		}
		to = next
	}
	return true, names && value
}

// alters looks for a clause behind a yes that asks for a change. To is the clause when it says to what.
func (l language) alters(w Written, first int) (alters bool, to string) {
	t := l.grammar.Talk()
	for i := first; i < len(w.Sentence); i++ {
		if !t.starts(w, i, first) {
			continue
		}
		end := i + 1
		for end < len(w.Sentence) && w.Stop(end) == 0 {
			if link := t.at(w, end, t.Links); link > end && t.at(w, link, t.Asks) > link { // not the "y" of "las nueve y media"
				break
			}
			end++
		}
		at := t.at(w, i, t.Leads)
		if w.Whole(Clause{From: i, To: end}, t.Alter) || at < end && w.Whole(Clause{From: at, To: end}, t.Alter) {
			return true, ""
		}
		if change := t.at(w, at, t.Change); change > at && change < end {
			return false, strings.Join(w.Raw[i:end], " ")
		}
	}
	return false, ""
}

// offered is the verb of a question that takes a yes: "book", in "Shall I book it?". There are more when it has more forms, or
// when it says it with a noun, "hago la reservación".
func (l language) offered(question string) []string {
	t := l.grammar.Talk()
	question = blank.ReplaceAllString(question, "")
	opened := strings.LastIndex(question, "¿")
	if t.Verb != nil && opened < 0 { // nothing says where the question starts
		return nil
	}
	w := l.written(question[max(opened, 0):])
	at := 0
	for ; at < len(w.Sentence); at++ {
		if to := t.at(w, at, t.Offers); to > at {
			at = to
			break
		}
		if opened >= 0 { // it can start with the verb: "¿Cancelo la visita?"
			break
		}
	}
	if w.Text(at) == "" {
		return nil
	}
	if t.Verb == nil {
		return []string{w.Text(at)}
	}
	verbs := t.Verb(w.Text(at))
	if slices.ContainsFunc(verbs, func(v string) bool { return t.Does[v] }) {
		for at++; t.Near[w.Text(at)]; at++ {
		}
		verbs = append(verbs, t.Verb(w.Text(at))...)
	}
	return verbs
}

// does says that a word is a form of one of the verbs.
func (t *Talk) does(word string, verbs []string) bool {
	if t.Verb == nil {
		return slices.Contains(verbs, word)
	}
	return slices.ContainsFunc(t.Verb(word), func(v string) bool { return slices.Contains(verbs, v) })
}

// suits says that a clause is one or more values and then words that they are good.
func (l language) suits(w Written, i, end int, a About) bool {
	t, told, some := l.grammar.Talk(), l.told(w, a), false
	for i < end {
		if some && w.Whole(Clause{From: i, To: end}, t.Suits) {
			return true
		}
		to := told.at(i)
		some = some || to > i
		if to == i && t.Near[w.Text(i)] {
			to++
		}
		if to == i {
			return false
		}
		i = to
	}
	return false
}

// ways are how a time can be written: in words, "10 30", "1030", and "10" on the hour. The clock can have 12 or 24 hours.
func (l language) ways(text string) (ways [][]string) {
	hour, minute, ok := clock(text)
	if !ok {
		return nil
	}
	var words []string
	for _, word := range l.written(l.grammar.SayTime(hour, minute)).Sentence {
		words = append(words, word.Text)
	}
	ways = append(ways, words)
	for _, h := range []int{hour, (hour+11)%12 + 1} {
		ways = append(ways, []string{fmt.Sprint(h), fmt.Sprintf("%02d", minute)}, []string{fmt.Sprintf("%d%02d", h, minute)})
		if minute == 0 {
			ways = append(ways, []string{fmt.Sprint(h)})
		}
	}
	return ways
}

// opening is where the yes that opens a sentence ends, or 0.
func (t *Talk) opening(w Written) int {
	end := 0
	for i := 0; i < len(w.Sentence); {
		answer, to := t.answer(w, i)
		if answer != "yes" {
			to = t.at(w, i, t.Agree)
		}
		switch {
		case answer != "no" && to > i:
			end = to
		case end > 0:
			if to = t.at(w, i, t.Polite); to == i {
				return end
			}
			end = to
		case t.Openers[w.Text(i)]:
			to = i + 1
		default:
			return 0
		}
		i = to
	}
	return end
}

// starts says that a clause starts at i, or that only small words come before i in it: "yes, oh wait, no". First is where an
// opening answer ends.
func (t *Talk) starts(w Written, i, first int) bool {
	for {
		if i <= first || w.Stop(i) != 0 {
			return true
		}
		before := i
		for from := i - 1; from >= max(first, i-3) && before == i; from-- {
			if t.at(w, from, t.Links) == i || t.at(w, from, t.TurnsFirst) == i || t.at(w, from, t.Turns) == i ||
				from == i-1 && t.Openers[w.Text(from)] {
				before = from
			}
		}
		if before == i {
			return false
		}
		i = before
	}
}

// approves says that what comes at i takes back the turn before it: "but yes", "actually, that's perfect".
func (t *Talk) approves(w Written, i int) bool {
	for {
		if to := t.at(w, i, t.Links); to > i {
			i = to
		} else if t.Openers[w.Text(i)] && t.at(w, i, t.Agree) == i {
			i++
		} else {
			break
		}
	}
	if answer, _ := t.answer(w, i); answer != "" {
		return answer == "yes"
	}
	to := max(t.at(w, i, t.Agree), t.at(w, i, t.Approves))
	return to > i && (w.Stop(to) != 0 || t.at(w, to, t.Polite) > to)
}

// repeats says that the words from i up to end are only values that we know.
func (l language) repeats(w Written, i, end int, a About) bool {
	t, told, value := l.grammar.Talk(), l.told(w, a), false
	for i < end {
		switch to := told.at(i); {
		case to > i:
			i, value = to, true
		case t.Near[w.Text(i)]:
			i++
		default:
			return false
		}
	}
	return value
}

// answer is the yes or no at i, and where it ends.
func (t *Talk) answer(w Written, i int) (string, int) {
	yes, no := t.at(w, i, t.Yes), t.at(w, i, t.No)
	switch {
	case t.at(w, i, t.Neither) > i:
		return "", i
	case no > yes:
		return "no", no
	case yes > i:
		return "yes", yes
	}
	return "", i
}

func (l language) Unfinished(text string) bool {
	t, w := l.grammar.Talk(), l.written(text)
	end := len(w.Sentence)
	for i := range w.Sentence { // "yes, it is"
		if w.Sentence[i].Stop == ',' {
			w.Sentence[i].Stop = 0
		}
	}
	if end == 0 || asks(text) || t.unsure(w) || w.start(end, t.Ends, true) >= 0 {
		return false
	}
	from := 0
	for from < end && t.Openers[w.Text(from)] { // "so, my daughter"
		from++
	}
	if from < end && t.at(w, from, t.Opens) == end {
		return true
	}
	return t.Hanging[w.Text(end-1)] && !accented(w.Raw[end-1]) || w.start(end, t.Stalls, true) >= 0
}

func (l language) Unsure(text string) bool { return l.grammar.Talk().unsure(l.written(text)) }

func (t *Talk) unsure(w Written) bool { return w.start(len(w.Sentence), t.Unsure, true) >= 0 }

func (l language) Aside(text string) bool {
	t, w := l.grammar.Talk(), l.written(text)
	if w.Find(0, len(w.Sentence), t.Aside) >= 0 {
		return true
	}
	for i := range w.Sentence {
		if to := t.at(w, i, t.AsideAlone); to > i && w.Stop(i) != 0 && w.Stop(to) != 0 {
			return true
		}
	}
	return false
}

func (l language) Spelling(text string) bool {
	n := namer{Names: l.grammar.Names(), grammar: l.grammar}
	return slices.ContainsFunc(n.spell(n.write(text), false).runs, func(r *run) bool { return r != nil && !r.short })
}

func (l language) FirstNameOnly(text string) bool {
	w := l.written(text)
	return w.Find(0, len(w.Sentence), l.grammar.Talk().FirstName) >= 0
}

func (l language) Idle(text string, day bool) []string {
	t, w := l.grammar.Talk(), l.written(text)
	var out []string
	for i := range w.Sentence {
		word := w.Text(i)
		if t.Nots[word] || t.at(w, i, t.No) > i || t.at(w, i, t.Refuses) > i {
			return nil
		}
		if to := t.at(w, i, t.Since); to > i {
			out = append(out, w.Raw[i:to]...)
		}
		day = day && !t.Limits[word]
	}
	for i := range w.Sentence {
		if day && t.Parts[w.Text(i)] {
			out = append(out, w.Raw[i])
		}
	}
	return out
}

func (l language) Asks(text string) bool {
	t, w := l.grammar.Talk(), l.written(text)
	for i := range w.Sentence {
		if t.at(w, i, t.About) > i || t.at(w, i, t.Maybe) > i || t.at(w, i, t.Needs) > i {
			return true
		}
	}
	return strings.Contains(text, "?")
}

func (l language) Adds(word, before string, h Heard) (small, when bool) {
	t := l.grammar.Talk()
	digit := word != "" && word[0] >= '0' && word[0] <= '9'
	small = t.Small[word] || l.grammar.Names().Fix[word] || t.Parts[word] && (h.Time || t.Greets[before]) || h.Time && (t.Clock[word] || digit) || h.Day && t.Days[word] && !(t.Parts[word] && t.Within[before]) || h.Name && t.Called[word]
	return small, !small && (t.Parts[word] || t.Limits[word])
}

func (l language) WantsAgain(text string) bool {
	t, w := l.grammar.Talk(), l.written(text)
	pardon := t.at(w, 0, t.Pardon)
	return w.Find(0, len(w.Sentence), t.Again) >= 0 || pardon > 0 && !slices.Contains(t.Cuts, w.Text(pardon))
}

// written keeps the accents, which tell "sí" from "si".
func (l language) written(text string) Written { return l.grammar.Names().write(text) }

func (l language) Joins() []string { return l.grammar.Talk().Cuts }
func (l language) Ors() []string   { return l.grammar.Talk().Ors }

func (l language) PointsBack(text string, task bool) bool {
	t, w := l.grammar.Talk(), l.written(text)
	end := len(w.Sentence)
	opening := true // "okay, can I get"
	for i := 0; i < end; {
		from := t.at(w, i, t.Takes)
		to := t.at(w, from, t.That)
		if to > from && (opening || from > i) && (to == end || w.Stop(to) != 0 || t.After[w.Text(to)]) {
			return true
		}
		next := i
		for _, ps := range []Phrases{t.Yes, t.Polite, t.Agree, t.Joins, t.Wants, t.Leads} {
			next = max(next, t.at(w, i, ps))
		}
		if next == i && max(t.at(w, i, t.No), t.at(w, i, t.TurnsFirst)) > i { // "I don't want to book one"
			break
		}
		if opening = next > i || opening && t.Openers[w.Text(i)]; !opening && !task {
			break
		}
		i = max(next, i+1)
	}
	return false
}

func (l language) AsksAbout(text string) (before string, detail, ok bool) {
	t, w := l.grammar.Talk(), l.written(text)
	i := 0
	for next := 0; next < len(w.Sentence); i = next {
		for _, ps := range []Phrases{t.Yes, t.No, t.Polite, t.Agree, t.Links} {
			next = max(next, t.at(w, i, ps))
		}
		if next == i && (t.Openers[w.Text(i)] || slices.Contains(t.Cuts, w.Text(i))) {
			next++
		}
		if next == i {
			break
		}
	}
	from := t.at(w, i, t.Maybe) // "how early can I"
	d := w.Find(from, len(w.Sentence), t.Details)
	if from == i && t.at(w, i, t.About) > i {
		return "", d >= 0, true
	}
	if d < 0 {
		return "", false, false
	}
	return strings.Join(w.Raw[:d], " "), true, true
}

// at is where the longest of the phrases ends when it starts at i, with no punctuation inside. It is i when there is none.
func (t *Talk) at(w Written, i int, ps Phrases) int {
	best := i
	for to := i + 1; to <= len(w.Sentence); to++ {
		other := t.Stressed[w.Text(to-1)] && !accented(w.Raw[to-1]) && w.Stop(to) == 0
		if !other && w.Whole(Clause{From: i, To: to}, ps) {
			best = to
		}
		if w.Stop(to) != 0 {
			break
		}
	}
	return best
}

func asks(text string) bool { return strings.HasSuffix(strings.TrimSpace(text), "?") }

func accented(raw string) bool {
	return strings.ContainsFunc(strings.ToLower(raw), func(r rune) bool { return unicode.Is(unicode.Mn, r) || fold(r) != r })
}
