package nlu

import (
	"fmt"
	"slices"
	"strings"

	"github.com/fonoster/answr/nlu/lang"
	"github.com/fonoster/answr/spec"
)

// explainer is a matcher that knows the words of the phrasings it was trained on.
type explainer interface {
	// Explains says that one of the intents has the word in its phrasings. Known is false when the matcher can't tell.
	Explains(word string, intents []string) (explains, known bool)
}

// Explains says that one of the intents has a clean word in its phrasings.
func (m *Matcher) Explains(word string, intents []string) (explains, known bool) {
	return slices.ContainsFunc(m.head.vocabulary[word], func(i int32) bool {
		return slices.Contains(intents, m.head.intents[i])
	}), m.head.vocabulary != nil
}

// enough is how many words have to be unexplained. One is often only another way to say the same.
const enough = 2

// left is what a sentence says besides the reading: from the first word that the reading doesn't explain to the last one.
// A word is explained by the phrasings of an intent that was heard, by a value, or because it says nothing: "please". A word
// about when, such as "after" or "morning", is enough by itself, since a value leaves it out. Settled says that the values are the
// ones they decided on, so another of the kind is what it replaced: "Wednesday, no, Thursday's better".
func (r *Reader) left(text string, intents []spec.IntentReading, values []spec.ValueReading, settled bool) (left string, remark bool) {
	m, ok := r.matcher.(explainer)
	if !ok {
		return "", false
	}
	ids := []string{thanks, greet}
	var whole []string // the intents that explain a word about when: "see you later", "how late are you open", but not a task
	for _, i := range intents {
		if i.ID == goodbye || i.ID == thanks || i.ID == greet || r.graph.Intents[i.ID].Kind == spec.KindAnswer {
			whole = append(whole, i.ID)
		}
		switch i.ID {
		case inform, spec.OffMap:
		case goodbye, deny:
			ids = append(ids, goodbye, deny)
		default:
			ids = append(ids, i.ID)
		}
	}
	about := lang.Heard{}
	said := map[string]bool{}
	for _, v := range values {
		e := r.graph.Entities[v.Entity]
		var texts []string
		if v.Value != nil {
			texts = []string{fmt.Sprint(v.Value), r.lang.Say(e, v.Value)}
		}
		switch e.Type {
		case typeChoice:
			if v.Value != nil {
				texts = append(texts, e.Values[fmt.Sprint(v.Value)].Synonyms...)
			}
		case typeTime:
			about.Time = true
		case typeWeekday:
			about.Day = true
		case typeName:
			about.Name = true
		}
		if settled && v.Value != nil {
			for key, value := range e.Values {
				texts = append(append(texts, key, value.Say), value.Synonyms...)
			}
		}
		for _, t := range texts {
			for _, w := range strings.Fields(Clean(strings.ReplaceAll(t, "_", " "))) {
				said[w], said[w+"s"], said[w+"'s"] = true, true, true
			}
		}
	}
	fields := strings.Fields(text)
	first, last, count, limits := -1, -1, 0, false
	before := ""
	for at, field := range fields {
		for _, w := range strings.Fields(Clean(field)) {
			explained, known := m.Explains(w, ids)
			if !known {
				return "", false
			}
			small, when := r.lang.Adds(w, before, about)
			before = w
			if when {
				if said, _ := m.Explains(w, whole); said {
					when = false
				}
			}
			if said[w] || small || explained && !when || len([]rune(w)) == 1 && !when {
				continue
			}
			if first < 0 {
				first = at
			}
			last = at
			count++
			if when {
				count, limits = enough, true
			} else if r.isDay(w) { // one that they turned down, or that they can't choose yet
				limits = true
			}
		}
	}
	if count < enough {
		return "", false
	}
	out := strings.Trim(strings.Join(fields[first:last+1], " "), " ,.;:")
	asks := r.lang.Asks(strings.Join(fields[max(first-3, 0):last+1], " ")) // "I need a wheelchair ramp" starts before what is left
	if has(intents, goodbye) && !asks {
		return "", false // a remark on the way out: "that's all, my ride is here, bye"
	}
	if about.Day && !about.Time && r.lang.OnlyPart(text) { // the time is what we ask next
		limits = false
	}
	return out, !asks && !limits
}

func (r *Reader) isDay(word string) bool {
	return slices.ContainsFunc(r.entities, func(e entity) bool {
		if e.Type != typeWeekday {
			return false
		}
		_, ok := r.lang.Hear(word, e.Entity, lang.Hint{Expected: true})
		return ok
	})
}

// surely is how sure an intent has to be when the sentence has more than it explains.
const surely = 0.7

// starts is the same when nothing is open. There a task that is missed costs a question more.
const starts = 0.5

// settled drops a value of a sentence with something left over, when it leaves two of them open: "Monday or Thursday, she's out
// of school then". Which one they want is in the rest. It also drops one that we don't offer, unless we asked: "okay, two fifty".
func (r *Reader) settled(text string, t spec.Turn, values []spec.ValueReading) []spec.ValueReading {
	open := t.Waiting == spec.WaitingSlot || t.Waiting == spec.WaitingChange || commits(t)
	return slices.DeleteFunc(slices.Clone(values), func(v spec.ValueReading) bool {
		e := r.graph.Entities[v.Entity]
		if v.Problem != nil {
			return *v.Problem == spec.ProblemInvalid && !open
		}
		h := lang.Hint{Expected: r.graph.Slots[t.Slot].Entity == v.Entity, Date: t.Date, Things: r.things}
		return e.Type != typeName && r.lang.Named(text, e, h) > 1
	})
}

// doubted drops what a sentence with something left over only seems to ask: an intent that the matcher isn't sure of, a yes that
// only opens a remark ("yeah, the forty minutes"), and a no in a sentence that opens with a yes and never takes it back. A task that only a value named is
// as sure as the matcher was of the sentence.
func (r *Reader) doubted(text string, t spec.Turn, intents []spec.IntentReading, sure float64) []spec.IntentReading {
	least := surely
	if t.Flow == "" {
		least = starts
	}
	out := slices.DeleteFunc(slices.Clone(intents), func(i spec.IntentReading) bool {
		kind := r.graph.Intents[i.ID].Kind
		switch {
		case (kind == spec.KindFlow && i.ID != t.Flow || kind == spec.KindAnswer) && (i.Confidence < least || i.Confidence == 1 && sure < least):
			return true
		case i.ID == affirm:
			return t.Waiting == spec.WaitingCompleted
		}
		return i.ID == deny && commits(t) && r.lang.Answer(text) == "yes" && r.lang.Behind(text, r.about(t, nil)).Objects != lang.TakenBack
	})
	if len(out) == 0 && len(intents) > 0 {
		out = append(out, spec.IntentReading{ID: spec.OffMap, Confidence: intents[0].Confidence})
	}
	return out
}
