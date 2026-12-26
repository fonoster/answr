package nlu

import (
	"context"
	"reflect"
	"slices"
	"strings"

	"github.com/fonoster/answr/nlu/lang"
	"github.com/fonoster/answr/spec"
)

// clause is a part of a sentence that can be matched alone.
type clause struct {
	from, to int
	text     string
	match    Match
	values   []spec.ValueReading
	question bool // its values are only what it asks about
	points   bool // it takes them from the question before it: "let's do that"
	takes    []spec.ValueReading
}

// maxClauses keeps a long sentence from taking long: each cut hears the rest again, and each clause asks the matcher.
const maxClauses = 8

// fewWords is too short for a value and a request for it: "and a cleaning", "a cleaning, how much".
const fewWords = 3

// said is a sentence with its questions apart.
type said struct {
	intents []spec.IntentReading
	values  []spec.ValueReading
	match   Match  // of what isn't a question
	text    string // what isn't a question
	apart   bool   // it has a question
	long    bool   // it has too many clauses
	ofIt    bool   // it asks about what another piece names: "a whitening, how much is it?"
	goesOn  bool   // more comes after a question with a new value
}

// apart leaves out the values that are only part of a question: in "make it Monday, and how much is a whitening?" the
// caller chooses Monday and no service. False: the sentence has no value, no question, or too many clauses.
func (r *Reader) apart(ctx context.Context, text string, t spec.Turn, m Match, values []spec.ValueReading) (said, bool, error) {
	clauses := r.cut(text, t)
	if clauses == nil {
		return said{long: true}, false, nil
	}
	if len(values) == 0 && !slices.ContainsFunc(clauses, func(c clause) bool { return len(c.values) > 0 }) {
		return said{}, false, nil
	}
	for i := range clauses {
		c := &clauses[i]
		c.match = m
		if len(clauses) > 1 {
			var err error
			if c.match, err = r.match(ctx, c.text, t); err != nil {
				return said{}, false, err
			}
		}
	}
	r.markQuestions(text, clauses, t)
	if !slices.ContainsFunc(clauses, func(c clause) bool { return c.question }) {
		return said{}, false, nil
	}

	out := said{apart: true, match: m, intents: []spec.IntentReading{{ID: m.Intent, Confidence: m.Confidence}}}
	if len(clauses) == 1 {
		return out, true, nil
	}
	out.intents = r.together(clauses, m)
	out.ofIt = r.answers(m) && !slices.ContainsFunc(clauses, func(c clause) bool { return c.match.Intent == m.Intent })

	var kept []clause
	left := ""
	for i, c := range clauses {
		out.goesOn = out.goesOn || c.question && i < len(clauses)-1 && r.fresh(t, c.values)
		switch {
		case c.question:
			continue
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
	out.text = left
	values, _, _ = r.values(left, t, false)
	if len(kept) == 1 {
		out.match = kept[0].match
	}
	out.values = r.take(clauses, values)
	return out, true, nil
}

// take adds what the clauses take from a question. It replaces what came before, and a later value replaces it.
func (r *Reader) take(clauses []clause, values []spec.ValueReading) []spec.ValueReading {
	var out []spec.ValueReading
	for _, e := range r.entities {
		is := func(v spec.ValueReading) bool { return v.Entity == e.id }
		from := values
		for _, c := range clauses {
			if slices.ContainsFunc(c.takes, is) {
				from = c.takes
			} else if !c.question && slices.ContainsFunc(c.values, is) {
				from = values
			}
		}
		for _, v := range from {
			if is(v) {
				out = append(out, v)
			}
		}
	}
	return out
}

// pointed is what a clause takes from the last question: "I'd like to book one". It is nothing when the question has two of
// a kind, or the clause its own. Doubt lets a clause take it that doesn't surely choose.
func (r *Reader) pointed(c clause, asked []clause, t spec.Turn, doubt bool) (takes []spec.ValueReading, ok bool) {
	if len(asked) == 0 {
		return nil, false
	}
	if !r.lang.PointsBack(c.text, r.graph.Intents[c.match.Intent].Kind == spec.KindFlow) && !(doubt && r.stays(c, asked, t)) {
		return nil, false
	}
	var last []spec.ValueReading
	for _, q := range asked {
		for i, char := range q.text + " " { // "a cleaning or a whitening" is only the last one
			if char == ' ' {
				before, _, _ := r.values(q.text[:i], t, false)
				last = slices.Concat(last, slices.DeleteFunc(before, func(v spec.ValueReading) bool { return !r.isThing(v) }))
			}
		}
	}
	for _, v := range last {
		if !slices.ContainsFunc(slices.Concat(last, c.values), func(o spec.ValueReading) bool {
			return o.Entity == v.Entity && !reflect.DeepEqual(o, v)
		}) && !slices.ContainsFunc(takes, func(o spec.ValueReading) bool { return reflect.DeepEqual(o, v) }) {
			takes = append(takes, v)
		}
	}
	return takes, true
}

// isThing says that a value is one of a list, such as a service. "One" means it, before a day or a time.
func (r *Reader) isThing(v spec.ValueReading) bool {
	return r.graph.Entities[v.Entity].Type == typeChoice
}

// stays says that a clause may take what was asked about, in words we don't know: "how much is a cleaning? Fine, sign me up".
// In doubt it does, where it can't replace another value.
func (r *Reader) stays(c clause, asked []clause, t spec.Turn) bool {
	starts := r.graph.Intents[c.match.Intent].Kind == spec.KindFlow
	return (starts || len(c.values) == 0) && !r.asksAbout(c.text, t) && !slices.ContainsFunc(asked, func(q clause) bool {
		return slices.ContainsFunc(q.values, func(v spec.ValueReading) bool {
			return slices.ContainsFunc(r.collected(t, v), func(slot string) bool { return t.Slots[slot] != nil })
		})
	})
}

// without drops the names that were heard only because we asked for one, when the words are for something else.
func without(values []spec.ValueReading, doubted []string, m Match) []spec.ValueReading {
	if m.Intent == inform || m.Intent == spec.OffMap {
		return values
	}
	return slices.DeleteFunc(values, func(v spec.ValueReading) bool { return slices.Contains(doubted, v.Entity) })
}

// together is every intent of a sentence that has a question and more. A yes in a clause isn't taken: it can write, so it
// has to come from the whole sentence. Neither is a "never mind", which is about the question.
func (r *Reader) together(clauses []clause, m Match) []spec.IntentReading {
	var out []spec.IntentReading
	add := func(m Match) {
		if !has(out, m.Intent) {
			out = append(out, spec.IntentReading{ID: m.Intent, Confidence: m.Confidence})
		}
	}
	for i, c := range clauses {
		// "That's all, but how much is it?" isn't over, and "hang on" alone sounds like a goodbye to the matcher.
		if c.match.Intent == goodbye && (i < len(clauses)-1 || r.lang.Aside(c.text)) {
			continue
		}
		if r.graph.Intents[c.match.Intent].Kind == spec.KindFlow || slices.Contains([]string{goodbye, deny}, c.match.Intent) {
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
	var last []clause          // the last question with a value, or with a thing in it
	doubt := !slices.ContainsFunc(clauses, func(c clause) bool { return slices.Contains([]string{deny, stopTask, goodbye}, c.match.Intent) })
	hasThing := func(c clause) bool { return slices.ContainsFunc(c.values, r.isThing) }
	for i := range clauses {
		c := &clauses[i]
		if c.takes, c.points = r.pointed(*c, last, t, doubt); c.points {
			continue
		}
		if r.answers(c.match) {
			c.question = r.asksAbout(c.text, t) || len(c.values) == 0 && r.lang.Behind(c.text, r.about(t, nil)).Asks
			about = map[string]bool{}
			for _, v := range c.values {
				about[v.Entity] = true
			}
			if c.question && hasThing(*c) {
				last = []clause{*c}
			}
			continue
		}
		// "How much is a checkup and a cleaning?"
		c.question = i > 0 && clauses[i-1].question && !strings.ContainsAny(clauses[i-1].text[len(clauses[i-1].text)-1:], ".?!;") &&
			r.adds(text[clauses[i-1].to:c.to], r.about(t, c.values)) &&
			!slices.ContainsFunc(c.values, func(v spec.ValueReading) bool { return !about[v.Entity] })
		if c.question {
			last = append(last, *c)
		} else if hasThing(*c) { // "how much is a checkup? A cleaning, please"
			doubt = false
		}
	}
}

// adds says that a text only adds something to the question before it: "and a cleaning". Not "a cleaning, please", or "and
// Friday works".
func (r *Reader) adds(text string, about lang.About) bool {
	first, rest, _ := strings.Cut(strings.TrimSpace(text), " ")
	joins := slices.Concat(r.lang.Joins(), r.lang.Ors())
	return slices.Contains(joins, strings.ToLower(first)) && len(words(rest)) < fewWords &&
		!r.lang.Shape(rest, about).Suits
}

// asksAbout says that a clause surely asks something about its value. In doubt it doesn't: "I'd like a cleaning if it
// doesn't cost too much" gives the value before it asks, but "a cleaning, how much" has little more than the value there.
func (r *Reader) asksAbout(text string, t spec.Turn) bool {
	before, detail, ok := r.lang.AsksAbout(text)
	if all, _, _ := r.values(text, t, false); !detail && slices.ContainsFunc(all, r.isThing) {
		return false // "what's the soonest I could get a cleaning?"
	}
	values, _, _ := r.values(before, t, false)
	return ok && (len(values) == 0 || len(words(before)) <= fewWords)
}

// cut splits a sentence at its signs and joining words, except where that loses or changes a value: "las nueve y media".
// A sentence with more than maxClauses has none.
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
	rest.values, _, _ = r.values(text, t, true) // with what only the whole sentence gives
	at := 0
	gaps := slices.DeleteFunc(r.gaps(text), func(g gap) bool {
		if g.from <= at || len(words(text[at:g.from])) == 0 || len(words(text[g.to:])) == 0 {
			return true
		}
		at = g.to
		return false
	})
	if len(gaps) >= maxClauses {
		return nil
	}
	for _, g := range gaps {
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
