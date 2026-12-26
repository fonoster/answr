package lang

import "slices"

// Clause is a part of a sentence that says one thing: the words from From up to To.
type Clause struct{ From, To int }

// Stance is what a clause does with the values in it.
type Stance int

// The stances. A clause that is only values and small words, such as "Friday at nine, please", is Open.
const (
	Open     Stance = iota
	Wanted          // "Friday works"
	Turned          // "Friday doesn't work"
	Supposed        // "if Friday is full": it counts only when no other clause has a value of the kind
	Because         // it tells something else: "I'm flying out on Friday"
)

// clauses cuts a sentence into clauses: at the punctuation, where the grammar says that one opens, and between two values of
// a kind that each have their own.
func clauses(g Grammar, s Sentence, all []Mention) []Clause {
	starts := make([]bool, len(s)+1)
	for i := range s {
		starts[i] = s.Stop(i) != 0 || g.Opens(s, i, all)
	}
	for i, b := range all {
		for j := i - 1; j >= 0; j-- {
			if a := all[j]; a.Kind == b.Kind && a.To <= b.From {
				if at := g.Splits(s, a, b); at > a.From && at <= b.From && !anyOf(starts[a.To:b.From+1]) {
					starts[at] = true
				}
				break
			}
		}
	}
	var out []Clause
	for i := range s {
		if starts[i] {
			out = append(out, Clause{From: i})
		}
		out[len(out)-1].To = i + 1
	}
	return out
}

func anyOf(bs []bool) bool {
	for _, b := range bs {
		if b {
			return true
		}
	}
	return false
}

// weigh changes the fates of days and times by what their clauses do with them.
func (l language) weigh(s Sentence, all []Mention, fates []fate, things []Sentence) {
	var (
		before   []int // the values of the clause before
		listed   []int // those that a list can go on from
		rescued  []int // those that it turned down, until "but it'll do"
		supposed []int // the values of every Supposed clause
	)
	wanted := make([]bool, len(all))
	var stance Stance
	for _, c := range clauses(l.grammar, s, all) {
		var in []int
		var ms []Mention
		for i, m := range all {
			if c.From <= m.From && m.From < c.To {
				in, ms = append(in, i), append(ms, m)
			}
		}
		was := stance
		var at int
		stance, at = l.grammar.Stance(s, c, ms, things)
		if len(in) == 0 {
			switch stance {
			case Turned: // "Friday would be nice, but I can't"
				set(fates, before, refused)
			case Wanted: // "Friday isn't great, but it'll do"
				for _, i := range rescued {
					fates[i] = kept
				}
			}
			rescued = nil
			continue
		}
		// "I can't do Monday, Tuesday or Wednesday" goes on after the comma.
		if len(listed) > 0 && stance == Open && len(in) > 1 && s.Stop(c.From) == ',' && ms[0].From-c.From <= 1 && l.grammar.Joined(s, ms[0], ms[1]) {
			stance, at = was, c.From
		}
		listed, rescued = nil, nil
		for _, i := range in {
			wanted[i] = stance == Wanted
		}
		switch stance {
		case Turned:
			hit := l.turned(s, all, in, at)
			set(fates, hit, refused)
			listed, rescued = hit, hit
			// "Monday, Tuesday and Wednesday are out" starts before the comma.
			if at >= ms[len(ms)-1].To && len(hit) > 1 && was == Open && s.Stop(c.From) == ',' && len(before) == 1 && all[before[0]].To == c.From {
				set(fates, before, refused)
			}
		case Because:
			set(fates, in, elsewhere)
			listed = in
		case Supposed:
			supposed = append(supposed, in...)
		case Open:
			for _, i := range in {
				if all[i].Habit { // "on Fridays" is about every week
					set(fates, []int{i}, elsewhere)
				}
			}
		}
		before = in
	}
	for _, i := range supposed {
		for j, m := range all {
			if m.Kind == all[i].Kind && fates[j] == kept && !slices.Contains(supposed, j) {
				set(fates, []int{i}, elsewhere)
			}
		}
	}
	// "Any day but Friday, Friday I sleep in" never takes it back, as "Friday works" does.
	for i, m := range all {
		for j := range i {
			if fates[i] == kept && fates[j] == refused && all[j].same(m) && !wanted[i] {
				fates[i] = refused
			}
		}
	}
	// "Monday? No, Monday doesn't work" turns down both. "Friday at nine doesn't work" leaves another Friday alone.
	for i, m := range all {
		alone := i+1 >= len(all) || all[i+1].Kind == m.Kind || !l.grammar.Linked(s, m, all[i+1], false)
		for j := range i {
			if fates[i] == refused && alone && fates[j] == kept && all[j].same(m) {
				fates[j] = refused
			}
		}
	}
}

// turned are the values that a refusal at a word is about: the closest one after it, or else before it, with those joined to
// it. A day takes its time along, and a time leaves its day: "Friday at nine doesn't work" can still be a Friday.
func (l language) turned(s Sentence, all []Mention, in []int, at int) []int {
	first := -1
	for _, i := range in {
		if all[i].From >= at {
			first = i
			break
		}
	}
	if first < 0 {
		first = in[len(in)-1]
		for i := first - 1; i >= in[0] && all[i].Kind == all[first].Kind && l.grammar.Joined(s, all[i], all[i+1]); i-- {
			first = i
		}
	}
	hit := []int{first}
	for _, i := range in {
		p := hit[len(hit)-1]
		if i > p && (all[i].Kind == all[p].Kind && l.grammar.Joined(s, all[p], all[i]) || all[p].Kind == Day && l.grammar.Linked(s, all[p], all[i], false)) {
			hit = append(hit, i)
		}
	}
	return hit
}

func set(fates []fate, which []int, f fate) {
	for _, i := range which {
		if fates[i] == kept {
			fates[i] = f
		}
	}
}

func (m Mention) same(o Mention) bool {
	return m.Kind == o.Kind && m.Weekday == o.Weekday && m.Hour == o.Hour && m.Minute == o.Minute
}
