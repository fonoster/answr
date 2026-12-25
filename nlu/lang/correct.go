package lang

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"github.com/fonoster/answr/spec"
)

// alike is the ratio from which one word is taken for another.
const alike = 0.5

func (l language) Correct(text string, c Correction) (Value, bool) {
	n := namer{Names: l.grammar.Names(), grammar: l.grammar, asked: c.Expected, fixing: c.Before != ""}
	w := n.spell(n.write(text), c.Expected)
	before := n.split(c.Before)
	if refused, _ := n.refused(w, before); c.Refused && len(refused) == 0 {
		return Value{}, false
	}
	name, clear := n.correct(w, c, before)
	if !clear {
		return Value{Problem: spec.ProblemInvalid}, true
	}
	if len(name) > 0 {
		return Value{Value: join(name)}, true
	}
	if refused, _ := n.refused(w, before); len(refused) > 0 || n.wrong(w, c.Expected) {
		return Value{Problem: spec.ProblemInvalid}, true
	}
	return Value{}, false
}

// correct gives the name after the sentence, or none. Clear is false when the letters they spell fit in two places as well.
func (n namer) correct(w Written, c Correction, before []piece) (name []piece, clear bool) {
	refused, at := n.refused(w, before)
	n.instead = len(refused) > 0
	if parts := n.labelled(w, c.Expected, before); len(parts) > 0 {
		name = before
		for _, p := range parts {
			if p.open {
				return nil, true
			}
			name = setPart(name, p)
			w.runs[p.from] = nil
		}
		for _, r := range w.runs {
			if r != nil {
				if spelled, like, clear := spellInto(name, r); like >= alike {
					if !clear {
						return nil, false
					}
					name = spelled
				}
			}
		}
		return name, true
	}

	rest, spelled := w.rest()
	f, ok := n.find(rest, true, before)
	if spelled {
		for i := range rest.Sentence { // "Priya, p r i y a, Nair"
			rest.Sentence[i].Stop = 0
		}
		if g, _ := n.find(rest, true, before); len(g.name) > len(f.name) {
			f, ok = g, true
		}
	}
	ok = ok && !f.open
	if !ok && len(refused) > 0 {
		f.name = n.upTo(w, at) // "I said Liza, not Lisa"
		ok = len(f.name) > 0
	}
	// Speech recognition writes names with a capital, so without one only a phrase or a likeness makes it a name.
	other := f.led && n.plainName(f.name) && n.Fix[w.Text(0)] // "no, it's for paul wells"
	if ok && !c.Expected && !f.strong && !other && len(refused) == 0 && slices.ContainsFunc(f.name, func(p piece) bool {
		_, like := closest(before, p)
		return !p.upper && like < alike
	}) {
		ok = false
	}
	// One word of a sentence about something else isn't a name because it looks like ours: "ooh, can we make it two?"
	if ok && !c.Expected && !f.led && !spelled && len(refused) == 0 && len(f.name) == 1 && !n.nothingElse(rest, f.from, f.to) {
		ok = false
	}
	if ok && len(refused) > 0 {
		name = instead(before, refused, f.name)
	} else if ok {
		name = merge(before, f.name, c.Expected || f.strong || spelled)
	}
	if !spelled {
		return name, true
	}

	if len(name) == 0 || fits(before, w.runs) > fits(name, w.runs) {
		name = before
	}
	heard := ok
	var apart []piece // words that resemble nothing in the name
	for _, r := range w.runs {
		if r == nil {
			continue
		}
		next, like, clear := spellInto(name, r)
		if r.named && !ok && sameName(before, next) { // "with h, u, g, o" is Hugo and not the Ugo we have
			next, like, clear = spellInto(name, &run{groups: r.groups, short: r.short})
		}
		if like < alike && !ok {
			switch {
			case len(refused) > 0:
				next = instead(before, refused, spellNew(r.groups))
			case !c.Expected && (len(before) > 0 || !n.onlySpelling(w)): // "do you take P P O"
				continue
			default: // two words can be spelled apart: "p r i y a and n a i r"
				apart = append(apart, spellNew(r.groups)...)
				next = apart
			}
		}
		if like >= alike && !clear {
			return nil, false
		}
		name, heard = next, true
	}
	if !heard {
		return nil, true
	}
	return name, true
}

// spell makes one word of every three letters or more that the caller says one by one. Two are enough after a label, after
// another word that was spelled, or when we asked and they say nothing else.
func (n namer) spell(w Written, expected bool) Written {
	type stretch struct {
		from, to int
		run      []string
		named    bool
		calls    int // the letters, as the caller counts them: "double t" is one
	}
	var all []stretch
	spelled := false
	for i := 0; i < len(w.Sentence); i++ {
		s := stretch{from: i, to: i}
		group := ""
		for s.to < len(w.Sentence) && (s.to == i || !strings.ContainsRune("?!¿¡", w.Stop(s.to))) {
			letters, to := n.grammar.Letter(w, s.to)
			if to == 0 {
				break
			}
			if w.Stop(s.to) != 0 && group != "" {
				s.run = append(s.run, group)
				group = ""
			}
			group += letters
			s.to = to
			s.calls++
		}
		if group != "" {
			s.run = append(s.run, group)
		}
		if s.to == i {
			continue
		}
		// "r a u l, y, m o t a"
		for k := 1; k+1 < len(s.run); k++ {
			if n.Breaks[s.run[k]] && len([]rune(s.run[k-1])) > 2 && len([]rune(s.run[k+1])) > 2 {
				s.run = slices.Delete(s.run, k, k+1)
			}
		}
		named := n.Naming[w.Text(i-1)]
		if named && len(s.run) > 1 && len([]rune(s.run[0])) == 1 && len([]rune(s.run[1])) > 2 {
			s.run, named = s.run[1:], false // "with a k, k r a n e"
		}
		size := len([]rune(plain(strings.Join(s.run, ""))))
		s.named = named
		pair := size == 2 && s.calls == 2 && (n.afterLabel(w, s.from) || spelled && n.Space[w.Text(s.from-1)] ||
			expected && n.nothingElse(w, s.from, s.to) && !n.everyday(plain(strings.Join(s.run, ""))))
		if size < 3 && !pair || size > longest {
			s.run = nil
		}
		if size > 1 {
			all = append(all, s)
			spelled = spelled || s.run != nil
		}
		i = s.to - 1
	}
	if !spelled {
		return w
	}
	var out Written
	next := 0
	for _, s := range all {
		for i := next; i < s.from; i++ {
			out.add(w.Sentence[i], w.Raw[i], nil)
		}
		next = s.to
		refused := n.refuses(w, s.from-1)
		stop := w.Stop(s.to)
		if s.run == nil || refused { // letters that are no word
			if k := len(out.Sentence); k > 0 && out.Sentence[k-1].Stop == 0 {
				out.Sentence[k-1].Stop = ','
			}
			continue
		}
		word := capital(strings.Trim(strings.Join(s.run, ""), "'-"))
		out.add(Word{Text: plain(word), Stop: stop}, word, &run{groups: s.run, named: s.named, short: len(plain(word)) == 2})
	}
	for i := next; i < len(w.Sentence); i++ {
		out.add(w.Sentence[i], w.Raw[i], nil)
	}
	return out
}

func (n namer) afterLabel(w Written, i int) bool {
	for i > 0 && n.Filler[w.Text(i-1)] {
		i--
	}
	return slices.ContainsFunc(n.Labels, func(l Label) bool { return !l.Weak && w.start(i, l.After, true) >= 0 })
}

// nothingElse says that a sentence only has small words around the words from from up to to.
func (n namer) nothingElse(w Written, from, to int) bool {
	for i, word := range w.Sentence {
		if (i < from || i >= to) && !n.Filler[word.Text] && !n.Spelling[word.Text] {
			return false
		}
	}
	return true
}

// rest is the sentence without the words that were spelled.
func (w Written) rest() (rest Written, spelled bool) {
	for i, word := range w.Sentence {
		if w.runs[i] == nil {
			rest.add(word, w.Raw[i], nil)
			continue
		}
		spelled = true
		if k := len(rest.Sentence); k > 0 && rest.Sentence[k-1].Stop == 0 {
			rest.Sentence[k-1].Stop = ','
		}
	}
	return rest, spelled
}

// closest is the piece that a word resembles most, and how much.
func closest(name []piece, p piece) (at int, like float64) {
	for i, q := range name {
		r := ratio(plain(p.word), plain(q.word))
		if p.particles != "" && q.particles != "" {
			r = max(r, ratio(plain(p.String()), plain(q.String())))
		}
		if r > like {
			at, like = i, r
		}
	}
	return at, like
}

// keep is the piece the caller says, written as we have it when only the accents differ.
func keep(have, said piece) piece {
	out := said
	if sameWord(have.word, said.word, false) {
		out.word = have.word
	}
	if said.particles == "" || plain(said.particles) == plain(have.particles) {
		out.particles = have.particles
	}
	return out
}

// sameWord says that a word brings nothing that the one we have lacks. Accents count only when the caller spelled them.
func sameWord(have, said string, spelled bool) bool {
	extra := signs(said, spelled)
	return plain(have) == plain(said) && (extra == "" || extra == signs(have, spelled))
}

func sameName(have, said []piece) bool {
	return !slices.ContainsFunc(said, func(p piece) bool {
		return !slices.ContainsFunc(have, func(q piece) bool { return sameWord(q.word, p.word, false) })
	})
}

func replace(name []piece, from, to int, with ...piece) []piece {
	return slices.Concat(name[:from], with, name[to:])
}

// merge puts what the caller says into the name we have: one word for the one it resembles, or a whole new name. Sure says
// that one word that resembles nothing is a name too.
func merge(before, said []piece, sure bool) []piece {
	if len(said) == 1 {
		switch i, like := closest(before, said[0]); {
		case like >= alike:
			return replace(before, i, i+1, keep(before[i], said[0]))
		case sure:
			return said
		}
		return nil
	}
	out := slices.Clone(said)
	if k := len(before); len(said) == k+1 && k > 1 && sameWord(said[0].word, said[k].word, false) { // "Hassan, Adam Hassan"
		if _, like := closest(before[k-1:], said[k]); like >= alike && sameName(before[:k-1], said[1:k]) {
			out = out[1:]
		}
	}
	for i, p := range out {
		if at, like := closest(before, p); like == 1 && sameWord(before[at].word, p.word, false) {
			out[i].word = before[at].word
		}
	}
	return out
}

// instead puts what the caller says in place of the part they turn down: "it's Nguyen, not Win".
func instead(before, refused, said []piece) []piece {
	from, to := len(before), 0
	for i, p := range before {
		if sameName(refused, []piece{p}) {
			from, to = min(from, i), i+1
		}
	}
	shares := slices.ContainsFunc(said, func(p piece) bool { return sameName(before, []piece{p}) })
	if from >= to || len(said) > 1 && (shares || len(said) >= len(before)) {
		return merge(before, said, true)
	}
	if len(said) == 1 && to-from == 1 {
		return replace(before, from, to, keep(before[from], said[0]))
	}
	return replace(before, from, to, said...)
}

// setPart puts a labelled part into a name.
func setPart(name []piece, l labelled) []piece {
	size := len(name)
	if size == 0 {
		return l.name
	}
	from, to := size-1, size
	switch {
	case l.part == Given:
		from, to = 0, 1
		if size == 1 {
			return l.name
		}
		if size > 2 { // "Mary Ann" for "Marian"
			said := plain(join(l.name))
			if ratio(said, plain(join(name[:2]))) > ratio(said, plain(join(name[:1]))) {
				to = 2
			}
		}
	case size == 1:
		if _, like := closest(name, l.name[0]); like >= alike {
			return l.name
		}
		return append(slices.Clone(name), l.name...)
	case l.part == SecondSurname && size == 2:
		from = size
	case l.part == FirstSurname && size > 2:
		from, to = size-2, size-1
	case l.part == Surname && len(l.name) > 1:
		from = max(1, size-len(l.name))
	case l.part == Surname:
		if i, like := closest(name[1:], l.name[0]); like >= alike {
			from, to = i+1, i+2
		}
	}
	if len(l.name) == 1 && to-from == 1 {
		have := name[from]
		if strings.HasPrefix(plain(have.word), plain(l.name[0].word)) && l.cut {
			return name
		}
		if l.name[0].particles == "" {
			have.particles = "" // "Kim" for "de la Cruz"
		}
		return replace(name, from, to, keep(have, l.name[0]))
	}
	return replace(name, from, to, l.name...)
}

// fits says how well the spelled words are in a name.
func fits(name []piece, runs []*run) float64 {
	best := 0.0
	for _, r := range runs {
		if r != nil && len(name) > 0 {
			_, like, _ := spellInto(name, r)
			best = max(best, like)
		}
	}
	return best
}

func spellNew(run []string) []piece {
	if slices.ContainsFunc(run, func(g string) bool { return len([]rune(plain(g))) < 3 }) {
		run = []string{strings.Join(run, "")} // the caller only stops to think
	}
	var out []piece
	for _, group := range run {
		out = append(out, piece{word: capital(strings.Trim(group, "'-"))})
	}
	return out
}

// What it costs to read spelled letters as words of the name we have. Each letter that differs costs 1.
const (
	costOdd   = 1.5  // a pause inside a word, "m a r, t i n e z", or the last name first, "o l s e n, e r i k"
	costHalf  = 0.5  // a letter that lacks at the end when they stop, or a first one they only talk about: "with an o s o f i a"
	costFar   = 0.15 // with no pause, the square of what differs in a word: not "Sara Hreed" for "Sara Reid", but "Sarah Reed"
	costClose = 0.5  // two readings that are this near are as good
)

// reading is a way to put spelled letters into a name.
type reading struct {
	name []piece
	cost float64
	like float64 // how alike the letters and the words they replace are
}

// spellInto puts spelled letters where they belong in a name, and says how well they fit there. Clear is false when they
// belong in two places as well.
func spellInto(name []piece, r *run) (out []piece, like float64, clear bool) {
	if len(name) == 0 {
		return spellNew(r.groups), 0, true
	}
	all := readings{best: reading{cost: math.Inf(1)}, next: reading{cost: math.Inf(1)}}
	all.read(name, r)
	if len(r.groups) == 2 && len(name) > 1 { // "o l s e n, e r i k"
		for i := range name[1:] {
			first, one, like := spelledPiece(name[i], r.groups[1])
			last, two, alike := spelledPiece(name[i+1], r.groups[0])
			all.add(reading{replace(name, i, i+2, first, last), costOdd + one + two, min(like, alike)})
		}
	}
	return all.best.name, all.best.like, all.next.cost-all.best.cost > costClose
}

// readings are the best way to put spelled letters into a name, and the best one that gives another name.
type readings struct{ best, next reading }

func (all *readings) add(found reading) {
	switch same := join(found.name) == join(all.best.name); {
	case found.cost < all.best.cost:
		if !same {
			all.next = all.best
		}
		all.best = found
	case !same && found.cost < all.next.cost:
		all.next = found
	}
}

// read adds the readings of the letters in the order they come.
func (all *readings) read(name []piece, r *run) {
	letters := []rune(strings.Join(r.groups, ""))
	pauses := map[int]bool{}
	at := 0
	for _, group := range r.groups[:len(r.groups)-1] {
		at += len([]rune(group))
		pauses[at] = true
	}
	for i, p := range slices.Backward(name) {
		if lacks, ok := cutOff(p, string(letters)); ok && !r.short {
			all.add(reading{name, costHalf*float64(lacks) + costOdd*float64(len(pauses)), 1})
		}
		all.place(name, i, letters, 0, pauses, 0)
	}
	if r.named && len(letters) > 3 {
		cost := costHalf
		if pauses[1] { // it counts as in the other readings: "con ese, o, efe, i, a"
			cost += costOdd
		}
		for i := range slices.Backward(name) {
			all.place(name, i, letters, 1, pauses, cost)
		}
	}
}

// place gives the letters from start on to the word at first and those after it, cut in every way.
func (all *readings) place(name []piece, first int, letters []rune, start int, pauses map[int]bool, cost float64) {
	said := plain(string(letters[start:]))
	parts := make([][]reading, len(letters)) // the two best ways to use the letters up to each one: a third is never needed
	parts[start] = []reading{{cost: cost, like: 1}}
	for i := first; i < len(name); i++ {
		whole := strings.ReplaceAll(plain(join(name[first:i+1])), " ", "")
		next := make([][]reading, len(letters))
		for from, before := range parts {
			if len(before) == 0 {
				continue
			}
			inside := 0.0
			for to := from + 1; to <= len(letters); to++ {
				word, differs, like := spelledPiece(name[i], string(letters[from:to]))
				if len(pauses) == 0 {
					differs += costFar * differs * differs
				} else if to < len(letters) && !pauses[to] {
					differs += costOdd // two words where they don't pause
				}
				for _, b := range before {
					part := reading{append(slices.Clone(b.name), word), b.cost + inside + differs, min(b.like, like)}
					if to == len(letters) {
						part.name, part.like = replace(name, first, i+1, part.name...), max(part.like, ratio(said, whole))
						all.add(part)
						continue
					}
					next[to] = append(next[to], part)
					slices.SortStableFunc(next[to], func(a, b reading) int { return cmp.Compare(a.cost, b.cost) })
					next[to] = next[to][:min(2, len(next[to]))]
				}
				if pauses[to] {
					inside += costOdd
				}
			}
		}
		parts = next
	}
}

// cutOff says how many letters lack at the end of what the caller spelled to be the word p.
func cutOff(p piece, said string) (lacks int, ok bool) {
	for _, have := range []string{p.word, p.String()} {
		extra := signs(said, true)
		word, part := strings.ReplaceAll(plain(have), " ", ""), plain(said)
		if strings.HasPrefix(word, part) && (extra == "" || strings.HasPrefix(signs(have, true), extra)) {
			return len([]rune(word)) - len([]rune(part)), true
		}
	}
	return 0, false
}

// spelledPiece is the piece have with the letters that the caller spells for it, how many differ, and how alike they are.
func spelledPiece(have piece, word string) (out piece, differs, like float64) {
	said, old := plain(word), plain(have.word)
	letters := distance(said, old)
	if after, ok := strings.CutPrefix(said, plain(strings.ReplaceAll(have.particles, " ", ""))); ok && have.particles != "" && len(after) > 1 {
		if d := distance(after, old); d < letters {
			word, said, letters = after, after, d
		}
	}
	if !sameWord(have.word, word, true) {
		have.word = capital(strings.Trim(word, "'-"))
	}
	return have, float64(letters), ratio(said, old)
}

func (n namer) onlySpelling(w Written) bool {
	for i, word := range w.Sentence {
		if w.runs[i] == nil && !n.Filler[word.Text] && !n.Spelling[word.Text] {
			return false
		}
	}
	return true
}

// upTo is the longest name that ends right before the word at i.
func (n namer) upTo(w Written, i int) []piece {
	var best []piece
	for start := i - 1; start >= 0 && w.runs[start] == nil; start-- {
		if name, to, open := n.at(w, start, loneAny); name != nil && to == i && !open && len(name) > len(best) {
			best = name
		} else if len(best) > 0 {
			break
		}
	}
	return best
}

// refused is the part of the name we have that the caller turns down, and where they do: "it's not Safia".
func (n namer) refused(w Written, before []piece) ([]piece, int) {
	n.instead = true
	for i := range w.Sentence {
		if len(before) == 0 || !n.Refuse[w.Text(i)] || w.Stop(i+1) != 0 {
			continue
		}
		start := n.skipPhrase(w, i+1)
		if start == i+1 && !n.refuses(w, i) {
			continue // "No Safía Pérez" is an answer
		}
		name, _, _ := n.at(w, start, loneAny)
		if name == nil && start < len(w.Sentence) && w.runs[start] == nil && n.ends(w, start+1) { // "it's Nguyen, not When"
			name = []piece{{word: w.Raw[start]}}
		}
		if name != nil && sameName(before, name) {
			return name, i
		}
	}
	n.instead = false
	rest, _ := w.rest()
	if f, _ := n.find(rest, true, before); len(f.instead) > 0 && sameName(before, f.instead) { // "Safia, no, Sofia"
		return f.instead, f.from
	}
	return nil, 0
}

// wrong says that the caller only tells that the name is wrong, or only says "the name".
func (n namer) wrong(w Written, expected bool) bool {
	size := len(w.Sentence)
	for i := 0; i < size; {
		to := i + 1
		for to < size && !w.opens(to) && !n.Breaks[w.Text(to)] {
			to++
		}
		if n.wrongIn(w, i, to, expected) {
			return true
		}
		i = to
	}
	return false
}

// wrongIn looks at one sentence, and first at the parts of it between commas: "the name is fine, the day is wrong".
func (n namer) wrongIn(w Written, from, to int, expected bool) bool {
	part := from
	for i := from + 1; i <= to; i++ {
		if i < to && w.Stop(i) == 0 {
			continue
		}
		if n.wrongPart(w, part, i, expected) {
			return true
		}
		part = i
	}
	return part > from && !slices.ContainsFunc(w.Sentence[from:to], func(word Word) bool { return n.Fine[word.Text] }) &&
		n.wrongPart(w, from, to, false)
}

func (n namer) wrongPart(w Written, from, to int, expected bool) bool {
	for from < to && n.Filler[w.Text(from)] && !(n.Mistake[w.Text(from)] && w.Stop(from+1) == 0) {
		from++
	}
	about, mistake, withheld, bare, pointing := false, false, false, from < to, from < to
	for i := from; i < to; i++ {
		text := w.Text(i)
		name := n.About[text] && !w.After(i+1, n.NotAbout) && !n.OtherName[w.Text(i-1)] && !n.spared(w, i)
		about = about || name || w.start(i+1, n.Misspelt, true) >= from
		mistake = mistake || n.Mistake[text]
		withheld = withheld || n.Withheld[text]
		bare = bare && (name || n.Bare[text])
		pointing = pointing && (n.Pointing[text] || n.Mistake[text] || n.Filler[text])
	}
	return about && (mistake && !withheld || bare) || expected && mistake && pointing
}

// spared says that the name at i isn't what is wrong, because the caller names something else that is: "the day, not the
// name". In "that's not the name" and "the day is right, but not the name", it is.
func (n namer) spared(w Written, i int) bool {
	from := w.start(i+1, n.Spares, true)
	if from < 0 || w.Stop(i+1) == 0 || w.Stop(from) == 0 && (n.Pointing[w.Text(from-1)] || n.Breaks[w.Text(from-1)]) ||
		slices.ContainsFunc(w.Sentence, func(word Word) bool { return n.Fine[word.Text] }) {
		return false
	}
	for j := range w.Sentence { // a clause that is only "the day", "it's the day" or "the day is wrong"
		if !n.Articles[w.Text(j)] || w.Stop(j+1) != 0 || n.About[w.Text(j+1)] || n.Bare[w.Text(j+1)] ||
			w.Stop(j) == 0 && !n.Pointing[w.Text(j-1)] && !n.Filler[w.Text(j-1)] {
			continue
		}
		to := j + 2
		for w.Stop(to) == 0 && to != from && (n.Pointing[w.Text(to)] || n.Mistake[w.Text(to)]) {
			to++
		}
		if to == from || w.Stop(to) != 0 {
			return true
		}
	}
	return false
}
