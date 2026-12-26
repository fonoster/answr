package lang

import (
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/fonoster/answr/spec"
)

// Names is what a language says around a name. Each language writes its own.
type Names struct {
	Strong, Middle, Weak Phrases // what introduces a name, by how sure it is
	Put                  Phrases // like Middle, for anything and not only names: "you can put". Unless we asked, a name is two words with capitals, none everyday
	Reach                Phrases // like Middle, but it can also ask for a call back: "me puede llamar". Unless we asked, a name has a capital
	Try                  Phrases // only before a first and a last name, none everyday. Unless we asked, they have capitals: "try"
	Doing                string  // the end of a verb after Try, or "": "try searching"
	Moves                Phrases // like Try, when a Visit or a day or a time follows the name: "cancel", "move"
	Visit                Phrases // after a possessive: "appointment"
	Booked               Words   // what callers have in their name: "visit", "order"
	Of                   Words   // between one and a name: "of"
	Theirs               Phrases // before the name of who something is for, in a request to cancel or move it: "for"
	Request              Words   // cancel or move something: "cancel", "moved"
	Not                  Words   // before a name, say that it is a place or who the visit is with: "in", "with"
	Others               Phrases // say that a visit is for somebody else, and not their name: "for my husband"
	Towards              Words   // before the new day or time: "to"
	Twins                bool    // two surnames can be the same: "José García García"
	Most                 int     // the words a name can have, besides particles and initials
	Everyday             Words   // end a name
	Common               Words   // end one too, but can be a surname: "park". Right after a name and at the end of a clause, they are
	First                Words   // of those, the ones that are a first name too: "June"
	Also                 Words   // everyday words that are names when they have a capital next to another: "Will Carter"
	Last                 Words   // everyday words that are a surname right after one first name, when nothing follows: "Trang Le"
	Inside               Words   // everyday words that join two others when both have a capital: "Rania El Masry"
	Paired               Words   // of those, the ones that are never a name alone: "domingo"
	Particles            Words   // join the word after them: "de la Cruz"
	Given                Words   // of those, the ones that are also a first name: "Van"
	Titles               Words   // are not part of the name: "Dr."
	Doctors              Words   // of those, the ones of who the visit is with: "cancel Dr. Reyes' appointment"
	Short                Words   // are written with a dot
	Apart                Words   // are another word without their accent, so they keep it: "llamó"
	Articles             Words   // can go before a title: "la señora"
	Own                  string  // the end of a possessive, or ""
	Kin                  Words   // are somebody else after a possessive: "Ingrid's mother". After an article, the name is theirs: "my son Leo"
	Firms                Words   // after a name, make it a business: "Coastal Pharmacy"

	Filler    Words   // around a name: "yes", "um", "please"
	Hesitates Words   // of those, the ones that can be inside a name: "um"
	Breaks    Words   // start another part of a sentence: "and"
	Refuse    Words   // turn down the name after them. One that is also Filler doesn't at the start of a sentence, where it answers
	Fix       Words   // say that the name after them replaces the one before: "sorry"
	Means     Phrases // the same, for more than one word: "I mean"
	Thanks    Phrases // before who the caller talks to: "thanks", "bye"
	Seeks     Words   // before a weak phrase, say that what follows in lower case is no name: "looking for parking"
	Goes      Words   // after a weak phrase and a word in lower case, say that it is no name: "I'm allergic to"

	Labels []Label
	Is     Words // the verb of a label

	Spelling  Words   // around letters: "with", "spelled"
	Space     Words   // between two words that are spelled: "space"
	Naming    Words   // before a letter that they only talk about: "with an o"
	About     Words   // the name itself: "name", "surname"
	Bare      Words   // can be with a word of About when nothing else is said: "the"
	Spares    Phrases // with About, say that something else is wrong: "the day, not the name"
	NotAbout  Phrases // after About: "of", as in "the name of the doctor"
	Mistake   Words   // "wrong", "not"
	Fine      Words   // "right"
	Withheld  Words   // "give", as in "I'd rather not give my name"
	Pointing  Words   // all that "that's wrong" can have
	Misspelt  Phrases // stand for a word of About: "you spelled it", "me llamo"
	OtherName Words   // before About: "other"
}

// Label names a part of a name: "my last name is".
type Label struct {
	After Phrases
	Part  Part
	Weak  bool // counts only next to a label of the surname: "my name is Ana and my last name is Perez"
}

// Part is a part of a name.
type Part int

// The parts of a name.
const (
	Given Part = iota
	Surname
	FirstSurname
	SecondSurname
)

// piece is a word of a name with the particles before it.
type piece struct {
	particles, word string
	upper, initial  bool
}

func (p piece) String() string { return strings.TrimSpace(p.particles + " " + p.word) }

func join(name []piece) string {
	var words []string
	for _, p := range name {
		words = append(words, p.String())
	}
	runes := []rune(strings.Join(words, " "))
	if len(runes) > 0 {
		runes[0] = unicode.ToUpper(runes[0])
	}
	return string(runes)
}

// split reads a name that we already have.
func (n *Names) split(name string) []piece {
	words := strings.Fields(name)
	var out []piece
	for i := 0; i < len(words); i++ {
		from := i
		for i < len(words)-1 && n.Particles[plain(words[i])] && !(i == 0 && n.Given[plain(words[i])]) {
			i++
		}
		out = append(out, piece{particles: strings.Join(words[from:i], " "), word: words[i]})
	}
	return out
}

func full(name []piece) int {
	count := 0
	for _, p := range name {
		if !p.initial {
			count++
		}
	}
	return count
}

func capitals(name []piece) bool {
	return !slices.ContainsFunc(name, func(p piece) bool { return !p.upper })
}

// found is a name in a sentence, in the words from from up to to.
type found struct {
	name     []piece
	from, to int
	open     bool    // it isn't clear that the name ends here
	instead  []piece // the name that the caller replaced with this one
	led      bool    // after a phrase
	strong   bool    // after a phrase that is only for names
}

func (f found) score() int {
	score := 2 * min(len(f.name), 2)
	if f.led {
		score++
	}
	return score
}

// namer reads the names of one sentence.
type namer struct {
	*Names
	grammar Grammar
	things  Words // more everyday words
	asked   bool  // we just asked for the name
	fixing  bool  // we have a name, and this may correct it
	known   bool  // we have a name, and this can be about somebody else, so theirs needs no capitals: "cancel john carter's too"
	instead bool  // the caller says which part is wrong, so an everyday word can be the right one: "it's Park, not Clark"
}

// hearName finds a person_name.
func (l language) hearName(text string, e spec.Entity, h Hint) (Value, bool) {
	n := namer{Names: l.grammar.Names(), grammar: l.grammar, things: Words{}, asked: h.Expected, known: h.Known}
	for _, thing := range h.Things {
		for _, w := range Parse(thing) {
			n.things[w.Text] = true
		}
	}
	w := n.write(text)
	f, _ := n.find(w, h.Expected, nil)
	name := f.name
	if labelled := n.labelled(w, h.Expected, nil); len(labelled) > 1 || len(labelled) == 1 && len(name) < 2 {
		name, f.open = nil, false
		for _, l := range labelled {
			name = append(name, l.name...)
			f.open = l.open
		}
	}
	if len(name) == 0 {
		var missed bool
		if f, missed = n.booked(w); missed && h.Known {
			return Value{Problem: spec.ProblemPartial}, true
		}
		name = f.name
	}
	// In "for my husband Leo Marsh", the name is his.
	if other := n.someoneElse(w); h.Known && other >= 0 && (len(name) == 0 || other >= f.to) {
		return Value{Problem: spec.ProblemPartial}, true
	}
	if len(name) == 0 {
		return Value{}, false
	}
	if last := len(name) - 1; !n.Twins && last > 1 && plain(name[last].word) == plain(name[last-1].word) { // "gloria jennings, jennings with a j"
		name = name[:last]
	}
	if len(name) < e.MinWords || f.open {
		return Value{Value: join(name), Problem: spec.ProblemPartial}, true
	}
	return Value{Value: join(name)}, true
}

// booked finds the name of who something is booked for, when no phrase introduces it: "the visit of Ana Diaz", "the order
// that Ana Diaz made". Missed says that there is one, and that it can't be read: without it, the caller would get their own.
func (n namer) booked(w Written) (f found, missed bool) {
	about, asks := false, false
	for i := range w.Sentence {
		about = about || n.Booked[w.Text(i)]
		asks = asks || n.Request[w.Text(i)]
	}
	if !about && !asks {
		return found{}, false
	}
	skip := 0
	for i := range w.Sentence {
		if i < skip {
			continue
		}
		noun := i - 2 // "the visit of", or "the visit is of"
		if n.Is[w.Text(noun)] {
			noun--
		}
		own := w.Stop(i) == 0 && w.Stop(i-1) == 0 && n.Of[w.Text(i-1)] && (n.Booked[w.Text(noun)] || n.things[w.Text(noun)])
		if n.Particles[w.Text(i)] && !own {
			continue
		}
		name, to, open := n.at(w, i, loneCapital)
		if n.doctor(w, i) {
			skip = to
			continue
		}
		first, _ := n.skipTitles(w, i)
		possessive := to > first && n.owns(w, to)
		moves := name != nil && w.start(i, n.Moves, false) >= 0 && n.moved(w, to)
		switch {
		case w.upper(first) && n.plainWord(w, first) && (possessive && n.kin(w, to) || own && name == nil): // "Ingrid's mother"
			return found{}, true
		case !own && !possessive && !moves && w.Stop(i) == 0 && n.Not[w.Text(i-1)]:
		case name == nil || slices.ContainsFunc(name, func(p piece) bool { return n.everyday(plain(p.word)) }):
		case full(name) > 1 && (capitals(name) || own && n.ends(w, to)):
			return found{name: name, from: i, to: to, open: open, led: true}, false
		case full(name) == 1 && name[0].upper && (own || possessive && w.After(to, n.Visit) || moves ||
			asks && w.start(i, n.Theirs, false) >= 0 && n.closes(w, to)):
			return found{name: name, from: i, to: to, open: true, led: true}, false
		}
	}
	return found{}, false
}

// owns says that a possessive ends right before i: "Ana's", "James'".
func (n namer) owns(w Written, i int) bool {
	return n.Own != "" && (strings.HasSuffix(w.Raw[i-1], n.Own) || w.upper(i-1) && strings.HasSuffix(w.Text(i-1), "s"))
}

// someoneElse is where the caller last says that a visit is for somebody they don't name, or -1.
func (n namer) someoneElse(w Written) int {
	for i := len(w.Sentence) - 1; i >= 0; i-- {
		if w.Find(i, len(w.Sentence), n.Others) == i {
			return i
		}
	}
	return -1
}

// plainName says that a name has two words or more, and none of them everyday. It then needs no capitals to be one.
func (n namer) plainName(name []piece) bool {
	return full(name) > 1 && !slices.ContainsFunc(name, func(p piece) bool { return n.everyday(plain(p.word)) })
}

// find picks the name of a sentence: the longest, then the best introduced, then the first, unless the caller replaces it.
// Before is the name we have when this is a correction.
func (n namer) find(w Written, expected bool, before []piece) (found, bool) {
	all := n.introduced(w, expected, before)
	if expected {
		all = append(all, n.alone(w)...)
	}
	slices.SortStableFunc(all, func(a, b found) int { return a.from - b.from })
	var best found
	for _, f := range all {
		if f.score() > best.score() {
			best = f
		}
	}
	for len(best.name) > 0 {
		next, fixed := n.fixed(w, best)
		if !fixed {
			break
		}
		best = next
	}
	// In Spanish, "nuria campos no nubia campos" can correct the first name or turn down the second.
	if at := best.to; len(best.name) > 1 && before == nil && w.Stop(at) == 0 && n.Filler[w.Text(at)] && n.refuses(w, at) && n.plainWord(w, at+1) {
		best.open = true
	}
	return best, len(best.name) > 0
}

// fixed is the name after the caller replaces the one they just said, or a part of it: "Ana Diaz, I mean Dias". It is empty
// when nothing tells which part.
func (n namer) fixed(w Written, f found) (found, bool) {
	i, fixes := f.to, false
	for i < len(w.Sentence) && !w.asks(i) {
		if from := w.meant(i, n.Means); from > i {
			i, fixes = from, true
			continue
		}
		// Right after the name, "no" can turn down the next one. In "no perdón Ana Ruiz" and "ay no Ana Ruiz" it only corrects.
		corrects := n.Fix[w.Text(i)] && (i > f.to || n.Filler[w.Text(i+1)] || n.Fix[w.Text(i+1)])
		if n.refuses(w, i) && !corrects || !n.Fix[w.Text(i)] && !n.Filler[w.Text(i)] {
			break
		}
		fixes = fixes || n.Fix[w.Text(i)]
		i++
	}
	turned := w.Stop(f.from) == 0 && n.Fix[w.Text(f.from-1)] && w.Stop(f.to) != 0 // "No Marco, Marcos"
	if !fixes && !turned {
		return f, false
	}
	i = n.skipPhrase(w, i)
	name, to, open := n.at(w, i, loneCapital)
	if name == nil || open || !n.ends(w, to) || !fixes && !n.closes(w, to) {
		return f, false
	}
	if _, like := closest(f.name, name[0]); !fixes && (like < alike || sameName(f.name, name)) {
		return f, false
	}
	next := found{name: name, from: i, to: to, led: f.led, strong: f.strong, instead: f.name}
	if len(name) > 1 || len(f.name) == 1 {
		return next, true
	}
	at, like := closest(f.name, name[0])
	if like < alike {
		if capitals(f.name) && !name[0].upper { // "Lisa Moon, no hurry"
			return f, false
		}
		return found{}, true
	}
	next.name = replace(f.name, at, at+1, keep(f.name[at], name[0]))
	next.name[at].upper = f.name[at].upper && name[0].upper
	return next, true
}

// skipPhrase goes over a phrase that starts at i, such as "it's", and the filler after it.
func (n namer) skipPhrase(w Written, i int) int {
	at := i
	for end := i + 1; end <= i+4 && end < len(w.Sentence); end++ {
		if w.start(end, n.Strong, false) == i || w.start(end, n.Weak, false) == i {
			at = end
		}
	}
	return at
}

// refuses says that the word at i turns down the name after it.
func (n namer) refuses(w Written, i int) bool {
	return n.Refuse[w.Text(i)] && w.Stop(i+1) == 0 && !(n.Filler[w.Text(i)] && w.opens(i))
}

// ends says that a clause ends right before i, apart from words such as "please".
func (n namer) ends(w Written, i int) bool {
	for ; ; i++ {
		switch {
		case w.Stop(i) != 0, n.Breaks[w.Text(i)], w.meant(i, n.Means) > i, n.grammar.Opens(w.Sentence, i, nil):
			return true
		case n.refuses(w, i):
			start := n.skipPhrase(w, i+1)
			return n.plainWord(w, start) || n.commonWord(w, start)
		case !n.Filler[w.Text(i)] && !n.Fix[w.Text(i)]:
			return false
		}
	}
}

// closes says that nothing else is said in the clause before i, not even the start of another one: "Carlos, le quiero...".
func (n namer) closes(w Written, i int) bool {
	for w.Stop(i) == 0 && n.Filler[w.Text(i)] && !n.Fix[w.Text(i)] {
		i++
	}
	return w.Stop(i) != 0 || n.Breaks[w.Text(i)]
}

// whole says that a name goes on at i, and that a clause ends with it: "dolores rojas", but not "dolores fuertes de muela".
func (n namer) whole(w Written, i int) bool {
	if w.Stop(i) != 0 || !n.plainWord(w, i) {
		return w.Stop(i) == 0 && n.asked && n.commonWord(w, i) && n.ends(w, i+1) // "april may"
	}
	name, to, _ := n.at(w, i, noLone)
	return name != nil && n.ends(w, to)
}

// introduced finds the names after a phrase.
func (n namer) introduced(w Written, expected bool, before []piece) []found {
	var out []found
	for i := 1; i < len(w.Sentence); i++ {
		from, start := w.start(i, n.Strong, true), i
		strong, middle, put, reach, try, moves := from >= 0, false, false, false, false, false
		if strong {
			for start < len(w.Sentence) && n.Filler[w.Text(start)] {
				start++
			}
		} else if from = w.start(i, n.Middle, false); from >= 0 {
			middle = true
		} else if from = w.start(i, n.Put, false); from >= 0 {
			middle, put = true, true
		} else if from = w.start(i, n.Reach, false); from >= 0 {
			middle, reach = true, true
		} else if from = w.start(i, n.Try, false); from >= 0 {
			middle, try = true, true
		} else if from = w.start(i, n.Moves, false); from >= 0 {
			middle, moves = true, true
		} else if from = w.start(i, n.Weak, false); from < 0 {
			continue
		}
		if strong || middle { // "this is for Ana"
			for end := min(start+3, len(w.Sentence)-1); end > start; end-- {
				if w.start(end, n.Weak, false) == start {
					start = end
					break
				}
			}
		}
		for n.Hesitates[w.Text(start)] && w.Stop(start+1) == 0 {
			start++
		}
		lone := noLone
		if strong {
			lone = loneName
		}
		if n.instead {
			lone = loneAny
		}
		name, to, open := n.at(w, start, lone)
		if name == nil {
			continue
		}
		if w.Stop(from) == 0 && n.Refuse[w.Text(from-1)] && (!w.opens(from-1) || before == nil || sameName(before, name)) {
			continue
		}
		count, caps := len(name), capitals(name)
		_, like := closest(before, name[0])
		answers := before != nil && n.Refuse[w.Text(from-1)] // "no es Sofía"
		ok := strong
		switch {
		case strong:
		case try, moves:
			// In a correction, a request can be about somebody else's visit.
			ok = full(name) > 1 && !open && (n.asked || !expected && (caps || n.known)) && (moves && n.moved(w, to) || try && !n.doing(w, start)) && !n.doctor(w, start) &&
				!slices.ContainsFunc(name, func(p piece) bool { return n.everyday(plain(p.word)) && !n.First[plain(p.word)] })
		case before == nil && name[0].particles != "" && !w.upper(start): // "soy de Santo Domingo" is where they are from
			ok = false
		case expected && (n.asked || !put && !reach):
			ok = caps || (answers || !n.Seeks[w.Text(from-1)]) && !(count == 1 && like < alike && w.Stop(to) == 0 && n.Goes[w.Text(to)])
		case middle:
			ok = name[0].upper && (!put || count > 1 && caps && !slices.ContainsFunc(name, func(p piece) bool { return n.everyday(plain(p.word)) }))
		default:
			ok = count > 1 && (caps || n.known && n.plainName(name) && (n.ends(w, to) || n.Everyday[w.Text(to)])) // "for ana diaz on Monday"
		}
		if ok {
			out = append(out, found{name: name, from: from, to: to, open: open, led: true, strong: strong})
		}
	}
	return out
}

// moved says that the name before i is of a visit that the caller changes: "Ana Diaz's appointment", or "Ana Diaz to Monday".
func (n namer) moved(w Written, i int) bool {
	if n.Own != "" && w.After(i, n.Visit) && !n.kin(w, i) {
		return n.owns(w, i) // "James Willis' visit"
	}
	if w.Stop(i) != 0 || !n.Towards[w.Text(i)] {
		return false
	}
	to := Parse(strings.Join(w.Raw[i:], " "))
	days := n.grammar.Days(to, newCalendar(time.DateOnly)) // any date will do: it only matters that there is a day
	moments := append(days, n.grammar.Times(to, days)...)
	return slices.ContainsFunc(moments, func(m Mention) bool { return m.From <= 2 }) // "to the 5th"
}

// kin says that somebody else comes after a possessive: "mother", or "daughter's appointment".
func (n namer) kin(w Written, i int) bool {
	return w.Stop(i) == 0 && (n.Kin[w.Text(i)] || n.Kin[strings.TrimSuffix(w.Text(i), "s")])
}

// doing says that the word at i is a verb: "searching".
func (n namer) doing(w Written, i int) bool {
	return n.Doing != "" && !w.upper(i) && strings.HasSuffix(w.Text(i), n.Doing)
}

// doctor says that the title of a doctor is at i.
func (n namer) doctor(w Written, i int) bool {
	to, _ := n.skipTitles(w, i)
	return slices.ContainsFunc(w.Sentence[i:to], func(word Word) bool { return n.Doctors[word.Text] })
}

// thanked says that the name at i is who the caller talks to: "yes, thanks Maria".
func (n namer) thanked(w Written, i int) bool {
	return (w.Stop(i) == 0 || w.Stop(i) == ',') && w.start(i, n.Thanks, true) >= 0
}

// alone finds the names that are a whole part of a sentence, or that start one when they have two words or more.
func (n namer) alone(w Written) []found {
	var out []found
	for i := range w.Sentence {
		if w.Stop(i) == 0 && !n.Breaks[w.Text(i-1)] && w.meant(i-1, n.Means) != i && w.meant(i-2, n.Means) != i {
			continue
		}
		start, refused := i, false
		for start < len(w.Sentence) && n.Filler[w.Text(start)] && (start == i || w.Stop(start) == 0) {
			refused = refused || n.Refuse[w.Text(start)] && w.Stop(start+1) == 0 && !w.opens(i)
			start++
		}
		if refused || start > i && w.Stop(start) != 0 {
			continue
		}
		lone := noLone
		if n.instead {
			lone = loneAny
		}
		name, to, open := n.at(w, start, lone)
		if name == nil || n.fixing && !n.instead && len(name) == 1 && n.thanked(w, start) {
			continue
		}
		end := to
		for w.Stop(end) == 0 && n.Filler[w.Text(end)] {
			end++
		}
		whole := n.ends(w, to) || n.Inside[w.Text(to)] && n.plainWord(w, to+1) && n.closes(w, to+2) // "rania el masry", or "carlos el plomero"
		asks := w.asks(end) && !slices.ContainsFunc(name[1:], func(p piece) bool { return p.upper })
		if asks || !whole && len(name) == 1 {
			continue
		}
		out = append(out, found{name: name, from: start, to: to, open: open})
	}
	return out
}

// lone is which everyday words can be a name with no other word.
type lone int

const (
	noLone      lone = iota
	loneCapital      // one with a capital
	loneName         // also one that is a first name: "my name is june"
	loneAny          // any that can be a surname: "my last name is park"
)

// at reads the name that starts at i, and where it ends. It is nil when there is none, or when it is too long to be one.
// Open says that it can go on: a name is never cut without telling.
func (n namer) at(w Written, i int, alone lone) (name []piece, to int, open bool) {
	if i < 0 || i >= len(w.Sentence) {
		return nil, i, false
	}
	if w.runs[i] != nil {
		return []piece{{word: w.Raw[i], upper: true}}, i + 1, false
	}
	i, kin := n.skipTitles(w, i)
	cased := false // a capital that isn't there for the start of a sentence: from here on, a name has them
	to = i
	for j := i; j < len(w.Sentence) && len(name) < 3*n.Most; {
		if j > i {
			next := n.skipHesitation(w, j)
			if next == j && w.Stop(j) != 0 {
				break
			}
			j = next
		}
		if w.runs[j] != nil {
			break
		}
		after := len(name) > 0 && name[len(name)-1].upper
		if n.initial(w, j, len(name) > 0) {
			name = append(name, piece{word: strings.ToUpper(w.Raw[j]), upper: w.upper(j), initial: true})
			j++
			to = j
			continue
		}
		k := j
		for w.Stop(k+1) == 0 && n.Particles[w.Text(k)] && !(len(name) == 0 && k == j && (n.Given[w.Text(k)] || n.Also[w.Text(k)]) && !n.Particles[w.Text(k+1)]) {
			k++
		}
		inside := len(name) == 1 && k == j && n.Inside[w.Text(j)] && w.upper(j) && n.beforeCapital(w, j)
		if inside {
			k++
		} else if k > j && n.Everyday[w.Text(j)] && (len(name) == 0 || !w.upper(k)) {
			break
		}
		upper, ends := w.upper(k), n.ends(w, k+1)
		takes, unclear := false, false
		switch {
		case n.plainWord(w, k):
			takes = !cased || upper || ends
			unclear = !takes
		case k > j && n.letter(w, k): // "Juan Carlos de la O"
			takes = ends
		case n.commonWord(w, k):
			switch {
			case upper && (after || n.beforeCapital(w, k)):
				takes = true
			case k > j: // "Ana Pérez de la oficina"
				takes = upper
				unclear = !upper && !cased
			case len(name) > 0:
				takes = ends
				unclear = !ends && !cased
			default:
				takes = ends && (alone == loneAny || alone >= loneCapital && upper || alone == loneName && n.First[w.Text(k)]) ||
					alone == loneName && w.Stop(k+1) == 0 && n.plainWord(w, k+1) || n.First[w.Text(k)] && n.whole(w, k+1) // "june carter"
			}
		case n.Last[w.Text(k)] && len(name) == 1:
			takes = n.closes(w, k+1)
		case n.Also[w.Text(k)] && !n.things[w.Text(k)] && upper:
			takes = after || n.beforeCapital(w, k) || alone > noLone && ends && !n.Paired[w.Text(k)]
		case n.Also[w.Text(k)] && !n.Paired[w.Text(k)] && len(name) == 0 && (alone == loneName || n.First[w.Text(k)]): // "my name is will carter"
			takes = w.Stop(k+1) == 0 && n.plainWord(w, k+1) && (alone == loneName || n.ends(w, k+2)) // one word: "will wi williams" is a false start
		case len(name) > 0 && !n.everyday(w.Text(k)) && (n.Particles[w.Text(k)] || n.letter(w, k)): // cut off: "Juan de"
			unclear = !(w.Stop(k+1) == 0 && n.letter(w, k+1)) // "Lang, l a n g"
		case len(name) > 0 && k == j && n.Firms[w.Text(k)]:
			unclear = !cased
		}
		if !takes {
			open = unclear && len(name) > 0
			break
		}
		raw, own := w.Raw[k], false
		if n.Own != "" {
			raw, own = strings.CutSuffix(raw, n.Own)
		}
		particles := strings.Join(w.Raw[j:k], " ")
		if particles == "el" { // "Rania El Masry". Unlike "de", it has a capital
			particles = capital(particles)
		}
		name = append(name, piece{particles: particles, word: capital(raw), upper: upper})
		cased = cased || upper && !(k == i && w.Stop(k) != 0)
		j = k + 1
		to = j
		if own {
			if n.kin(w, j) {
				return nil, to, false // "Ingrid's mother"
			}
			break
		}
	}
	if w.Stop(to) == 0 && n.Firms[w.Text(to)] && w.upper(to) {
		return nil, to, false // "Coastal Pharmacy"
	}
	name = tidy(name)
	if len(name) == 3 && plain(name[0].String()) == plain(name[2].String()) { // "lopez, maria lopez"
		name = name[1:]
	}
	if count := full(name); count == 0 || count > n.Most || kin && count == 1 && !name[0].upper {
		return nil, to, false
	}
	return name, to, open
}

// skipTitles goes over "Dr.", "la señora" or "my son". Kin says that it was the last.
func (n namer) skipTitles(w Written, i int) (to int, kin bool) {
	for {
		next := i
		if n.Articles[w.Text(next)] && w.Stop(next+1) == 0 {
			next++
			if n.Kin[w.Text(next)] && w.Stop(next+1) == 0 && !n.Particles[w.Text(next+1)] {
				return next + 1, true
			}
		}
		if !n.Titles[w.Text(next)] || w.Stop(next+1) != 0 {
			return i, false
		}
		i = next + 1
	}
}

// skipHesitation goes over an "um" between two words of a name.
func (n namer) skipHesitation(w Written, i int) int {
	pause := func(i int) bool { return w.Stop(i) == 0 || w.Stop(i) == ',' }
	next := i
	for pause(next) && n.Hesitates[w.Text(next)] {
		next++
	}
	if next > i && pause(next) && n.plainWord(w, next) {
		return next
	}
	return i
}

// tidy drops what a caller says twice, and false starts: "Leo Leo Ramirez", "ed eduardo quiroga". "García García" stays, and
// so does "Jo Jones", which would be left with one word.
func tidy(name []piece) []piece {
	for i := 0; i+1 < len(name); {
		word, next := plain(name[i].String()), plain(name[i+1].String())
		twice, start := word == next && i == 0, word != next && strings.HasPrefix(next, word) && full(name) > 2
		if !name[i].initial && (twice || start) {
			name = slices.Delete(name, i, i+1)
			continue
		}
		i++
	}
	if half := len(name) / 2; half > 1 && len(name)%2 == 0 && plain(join(name[:half])) == plain(join(name[half:])) {
		name = name[half:]
	}
	return name
}

func (n namer) everyday(word string) bool {
	return n.Everyday[word] || n.Common[word] || n.Firms[word] || n.Filler[word] || n.things[word]
}

// nameLike says that the word at i has the letters of a name.
func (n namer) nameLike(w Written, i int) bool {
	text := w.Text(i)
	size := len([]rune(text))
	return size > 1 && size <= longest && !strings.ContainsFunc(text, unicode.IsDigit) && (!n.Particles[text] || n.Given[text])
}

// plainWord says that the word at i is no everyday word, so it can be a name anywhere.
func (n namer) plainWord(w Written, i int) bool {
	return n.nameLike(w, i) && slices.ContainsFunc(strings.Split(w.Raw[i], "-"), func(p string) bool { return !n.everyday(plain(p)) })
}

func (n namer) commonWord(w Written, i int) bool {
	return n.nameLike(w, i) && n.Common[w.Text(i)] && !n.things[w.Text(i)]
}

// beforeCapital says that the word after i is a name with a capital.
func (n namer) beforeCapital(w Written, i int) bool {
	return w.Stop(i+1) == 0 && w.upper(i+1) && n.plainWord(w, i+1)
}

func (n namer) letter(w Written, i int) bool {
	text := []rune(w.Text(i))
	return len(text) == 1 && unicode.IsLetter(text[0])
}

// longest is the letters a word of a name can have.
const longest = 40

// initial says that the word at i is a letter inside a name, or before one: "Ana M. Perez", "J. R. Carter".
func (n namer) initial(w Written, i int, inside bool) bool {
	if !n.letter(w, i) || !w.upper(i) && !inside || n.everyday(w.Text(i)) && !strings.HasSuffix(w.Raw[i], ".") {
		return false
	}
	next := i + 1
	for w.Stop(next) == 0 && n.letter(w, next) {
		next++
	}
	for w.Stop(next) == 0 && n.Particles[w.Text(next)] && !n.Given[w.Text(next)] {
		next++
	}
	return w.Stop(next) == 0 && (n.plainWord(w, next) || n.commonWord(w, next)) && w.upper(next) == w.upper(i)
}

// labelled finds the parts of a name that the caller names, in the order of a name.
func (n namer) labelled(w Written, expected bool, before []piece) []labelled {
	var out []labelled
	surname := false
	for i := 1; i < len(w.Sentence); i++ {
		for _, label := range n.Labels {
			if w.start(i, label.After, true) < 0 {
				continue
			}
			start := i
			for n.Filler[w.Text(start)] {
				start++
			}
			lone := loneAny
			if label.Weak {
				lone = loneName
			}
			name, to, open := n.at(w, start, lone)
			if name == nil {
				break
			}
			_, like := closest(before, name[0])
			if !expected && !name[0].upper && !n.Is[w.Text(i-1)] && !n.instead && like < alike {
				break
			}
			surname = surname || label.Part != Given
			out = append(out, labelled{label.Part, label.Weak, name, start, w.runs[start] != nil && !w.runs[start].short, open})
			i = to - 1
			break
		}
	}
	out = slices.DeleteFunc(out, func(l labelled) bool { return l.weak && !surname })
	slices.SortStableFunc(out, func(a, b labelled) int { return int(a.part) - int(b.part) })
	return slices.CompactFunc(out, func(a, b labelled) bool { return a.part == b.part })
}

type labelled struct {
	part Part
	weak bool
	name []piece
	from int
	cut  bool // it was spelled, so it can lack the last letters
	open bool
}
