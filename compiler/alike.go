package compiler

import (
	"cmp"
	"maps"
	"slices"

	"github.com/fonoster/answr/nlu"
	"github.com/fonoster/answr/spec"
)

// Two intents are too alike when at least a tenth of their phrasings are mixed up, and no fewer than 4, since of a few phrasings
// one or two always are. With a lower share, agents that understand well would get warnings too.
const (
	alikeShare = 10 // percent
	leastAlike = 4  // phrasings
)

// AlikePair is two intents that are too alike.
type AlikePair struct {
	A, B         string
	Mixed, Total int          // phrasings of both: those that were nearest to the other one, and all
	Mistaken     []nlu.Result // one of each intent that has one
}

// Alike finds the pairs of intents that are too alike, the worst first. It can't find them all: most of what callers say that
// goes wrong is on pairs that training seldom mixes up. The control intents are left out: every agent has them, and the author
// can't merge them.
func Alike(results []nlu.Result, intents map[string]spec.Intent) []AlikePair {
	fixed := func(intent string) bool { return intent == spec.OffMap || intents[intent].Kind == spec.KindControl }
	total := map[string]int{}
	mixed := map[[2]string][]nlu.Result{}
	for _, r := range results {
		total[r.Want]++
		if r.Nearest != r.Want && !fixed(r.Want) && !fixed(r.Nearest) {
			pair := [2]string{min(r.Want, r.Nearest), max(r.Want, r.Nearest)}
			mixed[pair] = append(mixed[pair], r)
		}
	}
	var alike []AlikePair
	for _, pair := range slices.SortedFunc(maps.Keys(mixed), func(a, b [2]string) int { return slices.Compare(a[:], b[:]) }) {
		misses := mixed[pair]
		p := AlikePair{A: pair[0], B: pair[1], Mixed: len(misses), Total: total[pair[0]] + total[pair[1]]}
		if p.Mixed < leastAlike || 100*p.Mixed < alikeShare*p.Total {
			continue
		}
		// The agent would have acted on the most harmful ones.
		slices.SortStableFunc(misses, func(a, b nlu.Result) int { return cmp.Compare(harm(b), harm(a)) })
		for _, intent := range pair {
			if i := slices.IndexFunc(misses, func(r nlu.Result) bool { return r.Want == intent }); i >= 0 {
				p.Mistaken = append(p.Mistaken, misses[i])
			}
		}
		alike = append(alike, p)
	}
	slices.SortStableFunc(alike, func(a, b AlikePair) int { return cmp.Compare(b.Mixed*a.Total, a.Mixed*b.Total) })
	return alike
}
