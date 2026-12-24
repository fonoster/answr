package lang

import (
	"slices"
	"strings"

	"github.com/fonoster/answr/spec"
)

// alike is the ratio from which one word is taken for another.
const alike = 0.5

func (l language) Correct(text string, c Correction) (Value, bool) {
	n := namer{Names: l.grammar.Names(), grammar: l.grammar}
	w := n.spell(n.write(text), c.Expected)
	before := n.split(c.Before)
	if refused, _ := n.refused(w, before); c.Refused && len(refused) == 0 {
		return Value{}, false
	}
	if name := n.correct(w, c, before); len(name) > 0 {
		return Value{Value: join(name)}, true
	}
	if refused, _ := n.refused(w, before); len(refused) > 0 || n.wrong(w, c.Expected) {
		return Value{Problem: spec.ProblemInvalid}, true
	}
	return Value{}, false
}

func (n namer) correct(w Written, c Correction, before []piece) []piece {
	refused, at := n.refused(w, before)
	n.instead = len(refused) > 0
	if parts := n.labelled(w, c.Expected, before); len(parts) > 0 {
		name := before
		for _, p := range parts {
			if p.open {
				return nil
			}
			name = setPart(name, p)
			w.runs[p.from] = nil
		}
		for _, r := range w.runs {
			if r != nil {
				if spelled, like := spellInto(name, r); like >= alike {
					name = spelled
				}
			}
		}
		return name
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
	if len(refused) == 0 && len(f.instead) > 0 && sameName(before, f.instead) { // "Safia, no, Sofia"
		refused = f.instead
	}
	ok = ok && !f.open
	if !ok && len(refused) > 0 {
		f.name = n.upTo(w, at) // "I said Liza, not Lisa"
		ok = len(f.name) > 0
	}
	// Speech recognition writes names with a capital, so without one only a phrase or a likeness makes it a name.
	if ok && !c.Expected && !f.strong && len(refused) == 0 && slices.ContainsFunc(f.name, func(p piece) bool {
		_, like := closest(before, p)
		return !p.upper && like < alike
	}) {
		ok = false
	}
	var name []piece
	if ok && len(refused) > 0 {
		name = instead(before, refused, f.name)
	} else if ok {
		name = merge(before, f.name, c.Expected || f.strong || spelled)
	}
	if !spelled {
		return name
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
		next, like := spellInto(name, r)
		if r.named && !ok && sameName(before, next) { // "with h, u, g, o" is Hugo and not the Ugo we have
			next, like = spellInto(name, &run{groups: r.groups, short: r.short})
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
		name, heard = next, true
	}
	if !heard {
		return nil
	}
	return name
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
			_, like := spellInto(name, r)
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

// spellInto puts spelled letters where they belong in a name, and says how well they fit there.
func spellInto(name []piece, r *run) ([]piece, float64) {
	if len(name) == 0 {
		return spellNew(r.groups), 0
	}
	whole := strings.Trim(strings.Join(r.groups, ""), "'-")
	out, like := spellWord(name, whole, r.named, r.short)
	if len(r.groups) < 2 || like == 1 {
		return out, like
	}
	apart, worst := name, 1.0
	for _, group := range r.groups {
		size := len([]rune(plain(group)))
		if size < 2 {
			return out, like
		}
		next, fit := spellWord(apart, strings.Trim(group, "'-"), false, size == 2)
		apart, worst = next, min(worst, fit)
	}
	one := 0.0
	for _, p := range name {
		one = max(one, ratio(plain(whole), plain(p.word)))
	}
	// The pause decides when each group is a word of its own, "e r i k, o l s e n", and fits it better than all the letters
	// fit one word. In "m a r, t i n e z" they fit Martines better than "m a r" and "t i n e z" fit Maria and Martines.
	if worst >= alike && worst > one && each(apart, r.groups) {
		return apart, worst
	}
	return out, like
}

// each says that every group is in a word of its own.
func each(name []piece, groups []string) bool {
	used := make([]bool, len(name))
	for _, group := range groups {
		found := false
		for i, p := range name {
			if !used[i] && strings.HasPrefix(plain(p.word), plain(group)) {
				used[i], found = true, true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func spellWord(name []piece, word string, named, short bool) ([]piece, float64) {
	for _, p := range name { // already right, or cut off before the last letters
		for _, have := range []string{p.word, p.String()} {
			extra := signs(word, true)
			if (strings.HasPrefix(plain(have), plain(word)) && !short || plain(have) == plain(word)) && (extra == "" || strings.HasPrefix(signs(have, true), extra)) {
				return name, 1
			}
		}
	}
	var best []piece
	like, size := -1.0, 0
	try := func(r float64, letters []rune, with func() []piece) {
		if r > like || r == like && len(letters) > size {
			best, like, size = with(), r, len(letters)
		}
	}
	letters := []rune(word)
	options := [][]rune{letters}
	if named && len(letters) > 3 {
		options = append(options, letters[1:]) // "with an o s o f i a"
	}
	for _, o := range options {
		said := plain(string(o))
		for i, p := range slices.Backward(name) { // a tie goes to the last name, the one heard worse
			particles := plain(strings.ReplaceAll(p.particles, " ", ""))
			if after, ok := strings.CutPrefix(said, particles); ok && particles != "" && len(after) > 1 {
				try(ratio(after, plain(p.word)), o, func() []piece {
					return replace(name, i, i+1, piece{particles: p.particles, word: capital(after)})
				})
			}
			try(ratio(said, plain(p.word)), o, func() []piece {
				return replace(name, i, i+1, spelledPiece(p, string(o)))
			})
			if i == 0 {
				continue
			}
			first := name[i-1]
			try(ratio(said, plain(first.word)+plain(p.word)), o, func() []piece {
				cut, sum := 1, -1.0
				for c := 1; c < len(o); c++ {
					r := ratio(plain(string(o[:c])), plain(first.word)) + ratio(plain(string(o[c:])), plain(p.word))
					if r > sum {
						cut, sum = c, r
					}
				}
				return replace(name, i-1, i+1, spelledPiece(first, string(o[:cut])), spelledPiece(p, strings.Trim(string(o[cut:]), "'-")))
			})
		}
	}
	return best, like
}

func spelledPiece(have piece, word string) piece {
	if !sameWord(have.word, word, true) {
		have.word = capital(strings.Trim(word, "'-"))
	}
	return have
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
		if name, _, _ := n.at(w, start, loneAny); name != nil && sameName(before, name) {
			return name, i
		}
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
		name := n.About[text] && !w.After(i+1, n.NotAbout) && !n.OtherName[w.Text(i-1)]
		about = about || name || w.start(i+1, n.Misspelt, true) >= from
		mistake = mistake || n.Mistake[text]
		withheld = withheld || n.Withheld[text]
		bare = bare && (name || n.Bare[text])
		pointing = pointing && (n.Pointing[text] || n.Mistake[text] || n.Filler[text])
	}
	return about && (mistake && !withheld || bare) || expected && mistake && pointing
}
