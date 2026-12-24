package lang

import (
	"slices"
	"strings"
	"unicode"
)

// Talk is what a language says to answer, to think aloud or to talk to someone else. Each language writes its own.
type Talk struct {
	Openers  Words   // can come before an answer: "oh", "well"
	Yes, No  Phrases // an answer when a sentence opens with one
	Agree    Phrases // a yes only when the sentence has nothing else: "sounds good"
	Polite   Phrases // can be with those: "please"
	Neither  Phrases // open like an answer and aren't one: "no problem"
	Stressed Words   // are another word without their accent, so they need it when a word follows: "sí", "sé"

	Unsure  Phrases // end a sentence: "I don't know"
	Hanging Words   // end a sentence that isn't over: "the". With an accent it is another word: "él"
	Stalls  Phrases // the same, for more than one word: "let me see"
	Ends    Phrases // end a sentence that is over, although their last word is in Hanging: "I think so"

	Aside      Phrases // may be for someone else: "hang on"
	AsideAlone Phrases // the same, with nothing else in the clause
	FirstName  Phrases // "first name"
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
	for answer != "" {
		next, end := t.answer(w, to)
		if next == "" {
			break
		}
		// "Yeah, no, that won't do" is neither, and "Yes, no changes" is a yes.
		if next != answer && (w.Stop(to) == 0 || w.Stop(end) != 0) {
			return ""
		}
		if next != answer {
			break
		}
		to = end
	}
	return answer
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

// written keeps the accents, which tell "sí" from "si".
func (l language) written(text string) Written { return l.grammar.Names().write(text) }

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
