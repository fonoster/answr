package nlu

import (
	"context"
	"reflect"
	"slices"
	"strings"

	"github.com/fonoster/answr/spec"
)

// clause is a part of a sentence that can be matched alone.
type clause struct {
	from, to int
	text     string
	match    Match
	values   []spec.ValueReading
	question bool // its values are only what it asks about
}

// said is a sentence with its questions apart.
type said struct {
	intents []spec.IntentReading
	values  []spec.ValueReading
	match   Match  // of what isn't a question
	text    string // what isn't a question
}

// apart leaves out the values that are only part of a question: in "make it Monday, and how much is a whitening?" the
// caller chooses Monday and no service. False: the sentence has no value, or no question.
func (r *Reader) apart(ctx context.Context, text string, t spec.Turn, m Match, values []spec.ValueReading) (said, bool, error) {
	clauses := r.cut(text, t)
	if len(values) == 0 && !slices.ContainsFunc(clauses, func(c clause) bool { return len(c.values) > 0 }) {
		return said{}, false, nil
	}
	for i := range clauses {
		c := &clauses[i]
		c.match = m
		if len(clauses) > 1 {
			var err error
			if c.match, err = r.match(ctx, c.text); err != nil {
				return said{}, false, err
			}
		}
	}
	r.markQuestions(text, clauses, t)
	if !slices.ContainsFunc(clauses, func(c clause) bool { return c.question }) {
		return said{}, false, nil
	}

	out := said{match: m, intents: []spec.IntentReading{{ID: m.Intent, Confidence: m.Confidence}}}
	if len(clauses) == 1 {
		return out, true, nil
	}
	out.intents = r.together(clauses, m)

	var kept []clause
	left := ""
	for i, c := range clauses {
		switch {
		case c.question:
			continue
		case i > 0 && !clauses[i-1].question:
			left += text[clauses[i-1].to:c.from] + c.text // as it was written
		case left != "":
			left += ", " + c.text
		default:
			left = c.text
		}
		kept = append(kept, c)
	}
	if len(kept) == 0 {
		return out, true, nil
	}
	var doubted []string
	out.text = left
	out.values, doubted, _ = r.values(left, t, false)
	switch {
	case len(kept) == 1:
		out.match = kept[0].match
	case len(doubted) > 0:
		var err error
		if out.match, err = r.match(ctx, left); err != nil {
			return said{}, false, err
		}
	}
	out.values = without(out.values, doubted, out.match)
	return out, true, nil
}

// without drops the names that were heard only because we asked for one, when the words are for something else.
func without(values []spec.ValueReading, doubted []string, m Match) []spec.ValueReading {
	if m.Intent == inform || m.Intent == spec.OffMap {
		return values
	}
	return slices.DeleteFunc(values, func(v spec.ValueReading) bool { return slices.Contains(doubted, v.Entity) })
}

// together is every intent of a sentence that has a question and more. A yes in a clause isn't taken: it can write, so it
// has to come from the whole sentence.
func (r *Reader) together(clauses []clause, m Match) []spec.IntentReading {
	var out []spec.IntentReading
	add := func(m Match) {
		if !has(out, m.Intent) {
			out = append(out, spec.IntentReading{ID: m.Intent, Confidence: m.Confidence})
		}
	}
	if r.graph.Intents[m.Intent].Kind == spec.KindControl && m.Intent != inform {
		add(m)
	}
	for i, c := range clauses {
		// "That's all, but how much is it?" isn't over, and "hang on" alone sounds like a goodbye to the matcher.
		if c.match.Intent == goodbye && (i < len(clauses)-1 || r.lang.Aside(c.text)) {
			continue
		}
		if r.graph.Intents[c.match.Intent].Kind == spec.KindFlow || slices.Contains([]string{stopTask, goodbye, deny}, c.match.Intent) {
			add(c.match)
		}
	}
	if r.answers(m) { // it knows more than a clause: "how much is it" alone doesn't say of what
		add(m)
		return out
	}
	for _, c := range clauses {
		if c.question && r.answers(c.match) {
			add(c.match)
		}
	}
	return out
}

func (r *Reader) markQuestions(text string, clauses []clause, t spec.Turn) {
	about := map[string]bool{} // the entities of the last question
	for i := range clauses {
		c := &clauses[i]
		if r.answers(c.match) {
			c.question = !r.chooses(*c, c.text, t)
			if i > 0 && c.question { // "actually, a checkup"
				c.question = !r.chooses(*c, text[clauses[i-1].from:c.to], t)
			}
			if c.question && (i == 0 || !clauses[i-1].question) {
				c.question = !r.opens(*c, t)
			}
			about = map[string]bool{}
			for _, v := range c.values {
				about[v.Entity] = true
			}
			continue
		}
		// "How much is a checkup and a cleaning?"
		c.question = i > 0 && clauses[i-1].question && !strings.ContainsAny(clauses[i-1].text[len(clauses[i-1].text)-1:], ".?!;") &&
			(c.match.Intent == inform || c.match.Intent == spec.OffMap) &&
			!slices.ContainsFunc(c.values, func(v spec.ValueReading) bool { return !about[v.Entity] })
	}
}

// opens says that a clause begins with its value and asks nothing, whatever it matches: "a checkup instead".
func (r *Reader) opens(c clause, t spec.Turn) bool {
	first := strings.Fields(c.text)
	values, _, _ := r.values(strings.Join(first[:min(2, len(first))], " "), t, false)
	return len(values) > 0 && !r.lang.Behind(c.text, r.about(t, c.values)).Asks
}

// chooses says that a clause gives its value, although it matches an answer: "Saturday", or "can I get a cleaning?".
func (r *Reader) chooses(c clause, text string, t spec.Turn) bool {
	if len(words(c.text)) == 1 {
		return len(c.values) > 0
	}
	first := strings.Fields(r.lang.Request(text))
	values, _, _ := r.values(strings.Join(first[:min(2, len(first))], " "), t, false)
	return len(values) > 0
}

// cut splits a sentence at its signs and joining words, except where that loses or changes a value: "las nueve y media".
func (r *Reader) cut(text string, t spec.Turn) []clause {
	hear := func(from, to int) clause {
		for from < to && text[from] == ' ' {
			from++
		}
		for from < to && text[to-1] == ' ' {
			to--
		}
		c := clause{from: from, to: to, text: text[from:to]}
		c.values, _, _ = r.values(c.text, t, false)
		return c
	}
	var out []clause
	rest := hear(0, len(text))
	for _, g := range r.gaps(text) {
		if g.from <= rest.from || len(words(text[rest.from:g.from])) == 0 || len(words(text[g.to:])) == 0 {
			continue
		}
		left, right := hear(rest.from, g.from), hear(g.to, len(text))
		sides := slices.Concat(left.values, right.values)
		if slices.ContainsFunc(rest.values, func(v spec.ValueReading) bool {
			return !slices.ContainsFunc(sides, func(s spec.ValueReading) bool { return reflect.DeepEqual(s, v) })
		}) {
			continue
		}
		out = append(out, left)
		rest = right
	}
	return append(out, rest)
}

// gap is where a sentence can be cut. What is between from and to is left out.
type gap struct{ from, to int }

func (r *Reader) gaps(text string) []gap {
	const signs = ".?!;,"
	var out []gap
	last := ' ' // before this word, but for spaces
	word := 0
	for i, c := range text + " " {
		if c == '¿' || c == '¡' {
			out = append(out, gap{i, i})
		}
		if c != ' ' {
			continue
		}
		if w := text[word:i]; w != "" {
			if word > 0 && !strings.ContainsRune(signs+"¿¡", last) &&
				slices.ContainsFunc(r.lang.Joins(), func(j string) bool { return strings.EqualFold(j, w) }) {
				out = append(out, gap{word, i})
			}
			runes := []rune(w)
			last = runes[len(runes)-1]
			if strings.ContainsRune(signs, last) {
				out = append(out, gap{i, i})
			}
		}
		word = i + 1
	}
	return out
}
