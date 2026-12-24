package lang

import (
	"slices"
	"strings"
	"unicode"

	"github.com/fonoster/answr/spec"
)

// Names is what a language says around a name. Each language writes its own.
type Names struct {
	Strong, Middle, Weak Phrases // what introduces a name, by how sure it is
	Most                 int     // the words a name can have, besides particles and initials

	Everyday  Words  // end a name
	Also      Words  // of those, the ones that are names too when they have a capital next to another: "Will Carter"
	Particles Words  // join the word after them: "de la Cruz"
	Given     Words  // of those, the ones that are also a first name: "Van"
	Titles    Words  // are not part of the name: "Dr."
	Short     Words  // are written with a dot
	Apart     Words  // are another word without their accent, so they keep it: "llamó"
	Articles  Words  // can go before a title: "la señora"
	Own       string // the end of a possessive, or ""
	Kin       Words  // after a possessive, are somebody else: "Ingrid's mother"
	Firms     Words  // after a name, make it a business: "Coastal Pharmacy"

	Filler Words // around a name: "yes", "um", "please"
	Breaks Words // start another part of a sentence: "and"
	Refuse Words // turn down the name after them. One that is also Filler doesn't at the start of a sentence, where it answers
	Fix    Words // say that the name after them replaces the one before: "sorry"
	Seeks  Words // before a weak phrase, say that what follows in lower case is no name: "looking for parking"
	Goes   Words // after a weak phrase and a word in lower case, say that it is no name: "I'm allergic to"

	Labels []Label
	Is     Words // the verb of a label

	Spelling  Words   // around letters: "with", "spelled"
	Naming    Words   // before a letter that they only talk about: "with an o"
	About     Words   // the name itself: "name", "surname"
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
	led      bool // after a phrase
	strong   bool // after a phrase that is only for names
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
	things Words // more everyday words
}

// hearName finds a person_name.
func (l language) hearName(text string, e spec.Entity, h Hint) (Value, bool) {
	n := namer{l.grammar.Names(), Words{}}
	for _, thing := range h.Things {
		for _, w := range Parse(thing) {
			n.things[w.Text] = true
		}
	}
	w := n.write(text)
	var name []piece
	if f, ok := n.find(w, h.Expected, nil); ok {
		name = f.name
	}
	if labelled := n.labelled(w, h.Expected, nil); len(labelled) > 1 || len(labelled) == 1 && len(name) < 2 {
		name = nil
		for _, l := range labelled {
			name = append(name, l.name...)
		}
	}
	if len(name) == 0 {
		return Value{}, false
	}
	if len(name) < e.MinWords {
		return Value{Value: join(name), Problem: spec.ProblemPartial}, true
	}
	return Value{Value: join(name)}, true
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
		fixed := false
		for i := best.to; i < f.from; i++ {
			fixed = fixed || n.Fix[w.Text(i)]
		}
		if f.score() > best.score() || fixed && min(len(f.name), 2) >= min(len(best.name), 2) {
			best = f
		}
	}
	return best, len(best.name) > 0
}

// introduced finds the names after a phrase.
func (n namer) introduced(w Written, expected bool, before []piece) []found {
	var out []found
	for i := 1; i < len(w.Sentence); i++ {
		from, start := w.start(i, n.Strong, true), i
		strong, middle := from >= 0, false
		if strong {
			for start < len(w.Sentence) && n.Filler[w.Text(start)] {
				start++
			}
		} else if from = w.start(i, n.Middle, false); from >= 0 {
			middle = true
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
		name, to := n.at(w, start)
		if name == nil {
			continue
		}
		if w.Stop(from) == 0 && n.Refuse[w.Text(from-1)] && (!w.opens(from-1) || before == nil || sameName(before, name)) {
			continue
		}
		count, caps := len(name), capitals(name)
		ok := strong
		switch {
		case strong:
		case before == nil && name[0].particles != "" && !w.upper(start): // "soy de Santo Domingo" is where they are from
			ok = false
		case expected:
			ok = caps || !n.Seeks[w.Text(from-1)] && !(count == 1 && w.Stop(to) == 0 && n.Goes[w.Text(to)])
		case middle:
			ok = name[0].upper
		default:
			ok = count > 1 && caps
		}
		if ok {
			out = append(out, found{name: name, from: from, to: to, led: true, strong: strong})
		}
	}
	return out
}

// alone finds the names that are a whole part of a sentence, or that start one when they have two words or more.
func (n namer) alone(w Written) []found {
	var out []found
	for i := range w.Sentence {
		if w.Stop(i) == 0 && !n.Breaks[w.Text(i-1)] {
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
		name, to := n.at(w, start)
		if name == nil {
			continue
		}
		end := to
		for w.Stop(end) == 0 && n.Filler[w.Text(end)] {
			end++
		}
		whole := w.Stop(end) != 0 || n.Breaks[w.Text(end)]
		asks := w.asks(end) && !slices.ContainsFunc(name[1:], func(p piece) bool { return p.upper })
		if asks || !whole && len(name) == 1 {
			continue
		}
		out = append(out, found{name: name, from: start, to: to})
	}
	return out
}

// at reads the name that starts at i, and where it ends. It is nil when there is none, or when it is too long to be one.
func (n namer) at(w Written, i int) (name []piece, to int) {
	if i < len(w.runs) && w.runs[i] != nil {
		return []piece{{word: w.Raw[i], upper: true}}, i + 1
	}
	for {
		next := i
		if n.Articles[w.Text(next)] && w.Stop(next+1) == 0 && n.Titles[w.Text(next+1)] {
			next++
		}
		if !n.Titles[w.Text(next)] || w.Stop(next+1) != 0 {
			break
		}
		i = next + 1
	}
	cased := false // a capital that isn't there for the start of a sentence: from here on, a name has them
	to = i
	for j := i; j < len(w.Sentence) && (j == i || w.Stop(j) == 0) && len(name) < 3*n.Most; {
		if w.runs[j] != nil {
			break
		}
		if n.initial(w, j, len(name) > 0) {
			name = append(name, piece{word: strings.ToUpper(w.Raw[j]), upper: w.upper(j), initial: true})
			j++
			to = j
			continue
		}
		k := j
		for w.Stop(k+1) == 0 && n.Particles[w.Text(k)] && !(len(name) == 0 && k == j && n.Given[w.Text(k)] && !n.Particles[w.Text(k+1)]) {
			k++
		}
		if k > j && n.Everyday[w.Text(j)] && (len(name) == 0 || !w.upper(k)) {
			break
		}
		if !n.word(w, k, k == j && len(name) > 0 && name[len(name)-1].upper) || cased && !w.upper(k) {
			break
		}
		raw, own := w.Raw[k], false
		if n.Own != "" {
			raw, own = strings.CutSuffix(raw, n.Own)
		}
		name = append(name, piece{particles: strings.Join(w.Raw[j:k], " "), word: capital(raw), upper: w.upper(k)})
		cased = cased || w.upper(k) && !(k == i && w.Stop(k) != 0)
		j = k + 1
		to = j
		if own {
			if w.Stop(j) == 0 && n.Kin[w.Text(j)] {
				return nil, to // "Ingrid's mother"
			}
			break
		}
	}
	if w.Stop(to) == 0 && n.Firms[w.Text(to)] && w.upper(to) {
		return nil, to // "Coastal Pharmacy"
	}
	for len(name) > 1 && plain(name[0].String()) == plain(name[1].String()) { // "Leo Leo Ramirez", but "García García" stays
		name = name[1:]
	}
	if half := len(name) / 2; half > 1 && len(name)%2 == 0 && plain(join(name[:half])) == plain(join(name[half:])) {
		name = name[half:]
	}
	if count := full(name); count == 0 || count > n.Most {
		return nil, to
	}
	return name, to
}

func (n namer) everyday(word string) bool {
	return n.Everyday[word] || n.Firms[word] || n.Filler[word] || n.things[word]
}

// word says that the word at i can be one of a name. After is true when the word before it is one, with a capital.
func (n namer) word(w Written, i int, after bool) bool {
	text := w.Text(i)
	if size := len([]rune(text)); size < 2 || size > longest || strings.ContainsFunc(text, unicode.IsDigit) {
		return false
	}
	if n.Particles[text] && !n.Given[text] {
		return false
	}
	every := func(i int) bool {
		return !slices.ContainsFunc(strings.Split(w.Raw[i], "-"), func(p string) bool { return !n.everyday(plain(p)) })
	}
	if !every(i) {
		return true
	}
	return n.Also[text] && w.upper(i) && (after || w.Stop(i+1) == 0 && w.upper(i+1) && len(w.Text(i+1)) > 1 && !every(i+1))
}

// longest is the letters a word of a name can have.
const longest = 40

// initial says that the word at i is a letter inside a name, or before one: "Ana M. Perez", "J. R. Carter".
func (n namer) initial(w Written, i int, inside bool) bool {
	letter := func(i int) bool { return len([]rune(w.Text(i))) == 1 && unicode.IsLetter([]rune(w.Text(i))[0]) }
	if !letter(i) || !w.upper(i) && !inside || n.everyday(w.Text(i)) && !strings.HasSuffix(w.Raw[i], ".") {
		return false
	}
	next := i + 1
	for w.Stop(next) == 0 && letter(next) {
		next++
	}
	for w.Stop(next) == 0 && n.Particles[w.Text(next)] && !n.Given[w.Text(next)] {
		next++
	}
	return w.Stop(next) == 0 && n.word(w, next, true) && w.upper(next) == w.upper(i)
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
			name, to := n.at(w, start)
			if name == nil {
				break
			}
			_, like := closest(before, name[0])
			if !expected && !name[0].upper && !n.Is[w.Text(i-1)] && like < alike {
				break
			}
			surname = surname || label.Part != Given
			out = append(out, labelled{label.Part, label.Weak, name, start, w.runs[start] != nil})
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
}
