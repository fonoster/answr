package lang

import (
	"slices"
	"strings"
	"unicode"
)

// Written is a Sentence with how each word is written, for names. Unlike in Parse, "Smith-Jones" is one word.
type Written struct {
	Sentence
	Raw  []string
	runs []*run // the words that were spelled. nil for the others
}

// run is a word that was spelled.
type run struct {
	groups []string // the letters, in the groups the caller made: "s o f i a, k i m"
	named  bool     // the first letter can be one they only talk about: "with an o s o f i a"
	short  bool     // two letters, which are a whole word and not the start of one
}

// Words is a set of words, in lower case and without accents or apostrophes.
type Words map[string]bool

// NewWords reads words separated by spaces.
func NewWords(texts ...string) Words {
	ws := Words{}
	for _, text := range texts {
		for _, w := range strings.Fields(text) {
			ws[w] = true
		}
	}
	return ws
}

// write splits a text into words. The dot after an initial, or after a short word ("Dr."), ends nothing.
func (n *Names) write(text string) Written {
	var w Written
	runes := []rune(text)
	letter := func(i int) bool {
		return i >= 0 && i < len(runes) && (unicode.IsLetter(runes[i]) || unicode.Is(unicode.Mn, runes[i]))
	}
	var word []rune
	flush := func() {
		raw := string(word)
		word = word[:0]
		if raw == "" {
			return
		}
		pieces := strings.Split(raw, "-")
		if !slices.ContainsFunc(pieces, func(p string) bool { return len([]rune(p)) == 1 }) { // "L-E-O", "double-t"
			pieces = []string{raw}
		}
		for _, p := range pieces {
			text := plain(p)
			if lower := strings.ToLower(p); n.Apart[lower] {
				text = lower
			}
			w.add(Word{Text: text}, p, nil)
		}
	}
	for i, r := range runes {
		switch {
		case letter(i) && (len(word) > 0 || unicode.IsLetter(r)), r >= '0' && r <= '9':
			word = append(word, r)
		case (fold(r) == '\'' || strings.ContainsRune("-‐‑", r)) && letter(i-1) && letter(i+1) && len(word) > 0:
			if fold(r) == '\'' {
				word = append(word, '\'')
			} else {
				word = append(word, '-')
			}
		default:
			flush()
			n := len(w.Sentence)
			if n > 0 && strings.ContainsRune(".,;:!?…—–¿¡()-", r) && (w.Sentence[n-1].Stop == 0 || r == '?') {
				w.Sentence[n-1].Stop = r
			}
		}
	}
	flush()
	for i, word := range w.Sentence {
		if word.Stop == '.' && w.upper(i) && w.upper(i+1) && (len(word.Text) == 1 || n.Short[word.Text]) {
			w.Sentence[i].Stop = 0
			w.Raw[i] += "."
		}
	}
	return w
}

func (w *Written) add(word Word, raw string, r *run) {
	w.Sentence = append(w.Sentence, word)
	w.Raw = append(w.Raw, raw)
	w.runs = append(w.runs, r)
}

// upper says that the word at i starts with a capital.
func (w Written) upper(i int) bool {
	return i >= 0 && i < len(w.Raw) && unicode.IsUpper([]rune(w.Raw[i])[0])
}

// asks says that the words before i end a question.
func (w Written) asks(i int) bool {
	return i > 0 && i <= len(w.Sentence) && w.Sentence[i-1].Stop == '?'
}

// opens says that a sentence starts at i.
func (w Written) opens(i int) bool { return i == 0 || strings.ContainsRune(".!?…¿¡", w.Stop(i)) }

// start is where one of the phrases starts when it ends right before i, or -1. The longest wins. Loose ignores punctuation
// after the phrase, unless it asks: "my name is, Ana".
func (s Sentence) start(i int, ps Phrases, loose bool) int {
	if i <= 0 || i > len(s) || s.Stop(i) != 0 && (!loose || s.Stop(i) == '?') {
		return -1
	}
	best := -1
	for _, p := range ps {
		if from := s.back(i, i, p); from >= 0 && from < i && (best < 0 || from < best) {
			best = from
		}
	}
	return best
}

func (s Sentence) back(i, end int, p []slot) int {
	if len(p) == 0 {
		return i
	}
	sl, rest := p[len(p)-1], p[:len(p)-1]
	if i > 0 && (i == end || s.Stop(i) == 0) && sl.fits(s, i-1) {
		if from := s.back(i-1, end, rest); from >= 0 {
			return from
		}
	}
	if sl.optional {
		return s.back(i, end, rest)
	}
	return -1
}

// meant is where one of the phrases ends when it starts at i, or -1.
func (s Sentence) meant(i int, ps Phrases) int {
	for end := i + 1; i >= 0 && end < len(s) && end <= i+3; end++ {
		if s.start(end, ps, true) == i {
			return end
		}
	}
	return -1
}

// plain is a word as names are compared: lower case, without accents, apostrophes or hyphens.
func plain(word string) string {
	return strings.Map(func(r rune) rune {
		if r = fold(unicode.ToLower(r)); r == '\'' || r == '-' || r == '.' || unicode.Is(unicode.Mn, r) {
			return -1
		}
		return r
	}, word)
}

// signs is what a word has besides its plain letters: "'" in "O'Brien", and "ñ", which is a letter and not an accent.
func signs(word string, accents bool) string {
	return strings.Map(func(r rune) rune {
		if r = unicode.ToLower(r); r == 'ñ' || r == '\'' || r == '-' || accents && strings.ContainsRune("áéíóú", r) {
			return r
		}
		return -1
	}, word)
}

// capital writes a word as a name. A word with a capital somewhere stays as it is, apart from its first letter.
func capital(word string) string {
	runes := []rune(word)
	mixed := slices.ContainsFunc(runes, unicode.IsUpper)
	for i := range runes {
		// "O'Brien" and "Smith-Jones", but "N'dour's" has one start only.
		if i == 0 || !mixed && (runes[i-1] == '-' || runes[i-1] == '\'' && i == 2) {
			runes[i] = unicode.ToUpper(runes[i])
		}
	}
	return string(runes)
}
