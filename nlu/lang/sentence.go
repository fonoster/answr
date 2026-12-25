package lang

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Word is a word in lower case, without accents or apostrophes: "o'clock" is "oclock" and "miércoles" is "miercoles".
// Digits are apart from letters ("9am" is two words), and a time in digits is one word: "10:30".
type Word struct {
	Text string
	Stop rune // the punctuation after it, or 0
}

// Sentence is a list of words. An index out of range is an empty word, so grammars can look around freely.
type Sentence []Word

// Go's regexp can't look around and its \b breaks on accents, so everything works on words.

// Parse splits a text into words.
func Parse(text string) Sentence {
	var s Sentence
	runes := []rune(strings.ToLower(text))
	digit := func(i int) bool { return i >= 0 && i < len(runes) && runes[i] >= '0' && runes[i] <= '9' }
	var word []rune
	flush := func() {
		if len(word) > 0 {
			s = append(s, Word{Text: string(word)})
			word = word[:0]
		}
	}
	for i := 0; i < len(runes); i++ {
		r := fold(runes[i])
		switch {
		case r == '\'', unicode.Is(unicode.Mn, r):
		case digit(i):
			if len(word) > 0 && !digit(i-1) {
				flush()
			}
			word = append(word, r)
		case (r == ':' || r == '.') && len(word) > 0 && len(word) <= 2 && digit(i-1) && digit(i+1) && digit(i+2) && !digit(i+3):
			word = append(word, ':', runes[i+1], runes[i+2])
			i += 2
			flush()
		case r == '/' && digit(i-1) && digit(i+1): // "12/25" is neither a 12 nor a 25
			word = append(word, r)
		case unicode.IsLetter(r):
			if digit(i - 1) {
				flush()
			}
			word = append(word, r)
		case r == '$', r == '€', r == '%':
			flush()
			s = append(s, Word{Text: string(r)})
		default:
			flush()
			if len(s) > 0 && strings.ContainsRune(".,;:!?…—–¿¡()", r) && (s[len(s)-1].Stop == 0 || r == '?') {
				s[len(s)-1].Stop = r
			}
		}
	}
	flush()
	return halves(s)
}

// halves makes "am" of "a.m.", "a. m." and "a m". The dot after it ends no sentence.
func halves(s Sentence) Sentence {
	var out Sentence
	for i := 0; i < len(s); i++ {
		w := s[i]
		if (w.Text == "a" || w.Text == "p") && s.Text(i+1) == "m" {
			i++
			w = Word{Text: w.Text + "m", Stop: s[i].Stop}
			if w.Stop == '.' {
				w.Stop = 0
			}
		}
		out = append(out, w)
	}
	return out
}

func fold(r rune) rune {
	switch r {
	case 'á', 'à', 'â', 'ä', 'ã':
		return 'a'
	case 'é', 'è', 'ê', 'ë':
		return 'e'
	case 'í', 'ì', 'î', 'ï':
		return 'i'
	case 'ó', 'ò', 'ô', 'ö', 'õ':
		return 'o'
	case 'ú', 'ù', 'û', 'ü':
		return 'u'
	case 'ñ':
		return 'n'
	case '’', '‘', 'ʼ', '`', '´':
		return '\''
	}
	return r
}

// Text is the word at i, or "".
func (s Sentence) Text(i int) string {
	if i < 0 || i >= len(s) {
		return ""
	}
	return s[i].Text
}

// Is says that the word at i is one of the words.
func (s Sentence) Is(i int, words ...string) bool {
	return i >= 0 && i < len(s) && slices.Contains(words, s[i].Text)
}

// Stop is the punctuation between the words i-1 and i, or 0. The ends of the sentence are stops.
func (s Sentence) Stop(i int) rune {
	if i <= 0 || i >= len(s) {
		return '.'
	}
	return s[i-1].Stop
}

// Only says that from and to are in one phrase, and that every word between them is one of the words.
func (s Sentence) Only(from, to int, words ...string) bool {
	if from > to || s.Stop(from) != 0 {
		return false
	}
	for i := from; i < to; i++ {
		if !s.Is(i, words...) || s.Stop(i+1) != 0 {
			return false
		}
	}
	return true
}

// Back goes from i over the words that come before it, in the same phrase, and returns where they start.
func (s Sentence) Back(i int, words ...string) int {
	for i > 0 && s.Stop(i) == 0 && s.Is(i-1, words...) {
		i--
	}
	return i
}

// Name says that a name starts at i, and where it ends. Any word of it can be plural.
func (s Sentence) Name(i int, name Sentence) (to int, ok bool) {
	if len(name) == 0 || i < 0 || i+len(name) > len(s) {
		return 0, false
	}
	for j, w := range name {
		text := s[i+j].Text
		if text != w.Text && text != w.Text+"s" && text != w.Text+"es" || j > 0 && s.Stop(i+j) != 0 {
			return 0, false
		}
	}
	return i + len(name), true
}

// Named says that one of the names is exactly the words from from up to to.
func (s Sentence) Named(from, to int, names []Sentence) bool {
	return slices.ContainsFunc(names, func(name Sentence) bool {
		end, ok := s.Name(from, name)
		return ok && end == to
	})
}

// Extra counts the numbers right around the words from from up to to, in the same phrase.
func (s Sentence) Extra(from, to int, isNumber func(word string) bool) int {
	number := func(i int) bool {
		_, ok := s.Number(i)
		return ok || isNumber(s.Text(i))
	}
	n := 0
	for i := from; s.Stop(i) == 0 && number(i-1); i-- {
		n++
	}
	for i := to; s.Stop(i) == 0 && number(i); i++ {
		n++
	}
	return n
}

// Number is the word at i when it is written in digits.
func (s Sentence) Number(i int) (n int, ok bool) {
	n, err := strconv.Atoi(s.Text(i))
	return n, err == nil
}

// Clock is the word at i when it is a time in digits, such as "10:30".
func (s Sentence) Clock(i int) (hour, minute int, ok bool) {
	h, m, found := strings.Cut(s.Text(i), ":")
	if !found {
		return 0, 0, false
	}
	hour, errHour := strconv.Atoi(h)
	minute, errMinute := strconv.Atoi(m)
	return hour, minute, errHour == nil && errMinute == nil && minute < 60
}

// Compact is the word at i when it is a time in digits without its colon, as speech recognition can write it: "930", "0930" or
// "1600". A year isn't one, nor a piece of a longer number.
func (s Sentence) Compact(i int, year ...string) (hour, minute int, ok bool) {
	n, isNumber := s.Number(i)
	size := len(s.Text(i))
	hour, minute = n/100, n%100
	if !isNumber || size < 3 || size > 4 || hour < 1 || hour > 23 || minute > 59 || s.Stop(i) == 0 && s.Is(i-1, year...) ||
		s.Extra(i, i+1, func(string) bool { return false }) > 0 {
		return 0, 0, false
	}
	return hour, minute, true
}

// Phrases are patterns of words. In a pattern, "a|b" is either word, "a|b?" may be missing, "travel*" is any word that starts
// so, "*ed" any that ends so, and "_" is any word.
type Phrases [][]slot

type slot struct {
	words    []string // nil for any word
	optional bool
}

// NewPhrases reads patterns.
func NewPhrases(patterns ...string) Phrases {
	ps := make(Phrases, len(patterns))
	for i, pattern := range patterns {
		for _, field := range strings.Fields(pattern) {
			text, optional := strings.CutSuffix(field, "?")
			sl := slot{optional: optional}
			if text != "_" {
				sl.words = strings.Split(text, "|")
			}
			ps[i] = append(ps[i], sl)
		}
	}
	return ps
}

func (sl slot) fits(s Sentence, i int) bool {
	if sl.words == nil {
		return i >= 0 && i < len(s)
	}
	return slices.ContainsFunc(sl.words, func(word string) bool {
		if stem, ok := strings.CutSuffix(word, "*"); ok {
			return strings.HasPrefix(s.Text(i), stem)
		}
		if ending, ok := strings.CutPrefix(word, "*"); ok {
			return strings.HasSuffix(s.Text(i), ending)
		}
		return s.Is(i, word)
	})
}

// Find is the first word of a clause where one of the phrases starts, or -1.
func (s Sentence) Find(from, to int, ps Phrases) int {
	for i := max(from, 0); i < to; i++ {
		for _, p := range ps {
			if s.match(i, to, p, false) {
				return i
			}
		}
	}
	return -1
}

// Whole says that a clause is one of the phrases and nothing else.
func (s Sentence) Whole(c Clause, ps Phrases) bool {
	return slices.ContainsFunc(ps, func(p []slot) bool { return s.match(c.From, c.To, p, true) })
}

func (s Sentence) match(i, to int, p []slot, whole bool) bool {
	if len(p) == 0 {
		return !whole || i == to
	}
	return i < to && p[0].fits(s, i) && s.match(i+1, to, p[1:], whole) || p[0].optional && s.match(i, to, p[1:], whole)
}

// Before says that one of the phrases ends right before i, with no punctuation in between.
func (s Sentence) Before(i int, ps Phrases) bool {
	return slices.ContainsFunc(ps, func(p []slot) bool { return s.before(i, p) })
}

func (s Sentence) before(i int, p []slot) bool {
	if len(p) == 0 {
		return true
	}
	sl, rest := p[len(p)-1], p[:len(p)-1]
	if s.Stop(i) == 0 && sl.fits(s, i-1) && s.before(i-1, rest) {
		return true
	}
	return sl.optional && s.before(i, rest)
}

// After says that one of the phrases starts at i, with no punctuation before it or inside it.
func (s Sentence) After(i int, ps Phrases) bool {
	return slices.ContainsFunc(ps, func(p []slot) bool { return s.after(i, p) })
}

func (s Sentence) after(i int, p []slot) bool {
	if len(p) == 0 {
		return true
	}
	if s.Stop(i) == 0 && p[0].fits(s, i) && s.after(i+1, p[1:]) {
		return true
	}
	return p[0].optional && s.after(i, p[1:])
}

// Forth goes from i over the words that follow, in the same phrase, and returns where they end.
func (s Sentence) Forth(i int, words ...string) int {
	for s.Stop(i) == 0 && s.Is(i, words...) {
		i++
	}
	return i
}

// Phrase is the words around the word at i, up to the punctuation or to where opens says that a clause starts.
func (s Sentence) Phrase(i int, opens func(i int) bool) Clause {
	c := Clause{From: i, To: i + 1}
	for s.Stop(c.From) == 0 && !opens(c.From) {
		c.From--
	}
	for s.Stop(c.To) == 0 && !opens(c.To) {
		c.To++
	}
	return c
}

// Alone says that the words from from up to to are a whole phrase, with nothing around them but the filler.
func (s Sentence) Alone(from, to int, filler ...string) bool {
	return s.Stop(s.Back(from, filler...)) != 0 && s.Stop(s.Forth(to, filler...)) != 0
}

// Corrected makes times of the bare numbers that correct a time: "nine, sorry, ten". Only the words can be in between.
func (s Sentence) Corrected(times []Mention, words ...string) []Mention {
	for i := 1; i < len(times); i++ {
		from, to := times[i-1].To, times[i].From
		if times[i].Weak && !times[i-1].Weak && from < to && !s.Is(to-1, "or", "o") &&
			!slices.ContainsFunc(s[from:to], func(w Word) bool { return !slices.Contains(words, w.Text) }) {
			times[i].Weak = false
		}
	}
	return times
}
