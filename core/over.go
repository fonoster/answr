package core

import (
	"maps"
	"slices"

	"github.com/fonoster/answr/spec"
)

// markOver notes that the active flow finished, or failed: the same request no longer waits, and the sentences that still do
// were said before it.
func (t *turn) markOver(flow string, failed bool) {
	t.dropRequests(flow, t.known())
	t.forgetStops()
	over := spec.Over{Flow: flow, Slots: maps.Clone(t.state.Task.Slots), Failed: failed}
	for i, k := range t.state.Kept {
		t.state.Kept[i].Over = append(slices.Clone(k.Over), over)
	}
	t.state.Over = append(slices.Clone(t.state.Over), over)
}

// aboutOver reads a sentence that was said while a flow was active, and is only handled now that the flow is over. See the
// table in "Walking a flow" of spec/answr.md.
func (t *turn) aboutOver(r reading) reading {
	i := slices.IndexFunc(r.over, func(o spec.Over) bool { return t.isAbout(r, o) })
	if i < 0 {
		return r
	}
	over := r.over[i]
	named := r.has(over.Flow)
	switch {
	case !t.hasNews(r, over):
		return t.withoutFlow(r, over.Flow)
	case !t.isLookup(over.Flow) && !named:
		if !t.hasTask() {
			t.renew(r.Values)
		}
		r.Intents = append(slices.Clone(r.Intents), spec.IntentReading{ID: offMap, Confidence: 1})
		return r
	case t.isUnconfirmed(over.Flow):
		return t.withoutFlow(r, over.Flow) // nobody agreed to a second write
	}
	t.runsAgain(over.Flow, r.at)
	if !named {
		r.Intents = append(slices.Clone(r.Intents), spec.IntentReading{ID: over.Flow, Confidence: 1})
	}
	r.flow = over.Flow
	return r
}

// isAbout says that a sentence asks for this flow, or asks for none and has a value for it.
func (t *turn) isAbout(r reading, over spec.Over) bool {
	if r.has(over.Flow) {
		return r.flow == "" || r.flow == over.Flow
	}
	asks := slices.ContainsFunc(r.Intents, func(i spec.IntentReading) bool { return t.graph.Intents[i.ID].Kind == spec.KindFlow })
	return !asks && r.during == over.Flow && slices.ContainsFunc(r.Values, func(v spec.ValueReading) bool { return t.canUse(over.Flow, v) })
}

// hasNews says that a sentence has a value which the flow didn't have. A partial one doesn't count.
func (t *turn) hasNews(r reading, over spec.Over) bool {
	return slices.ContainsFunc(t.fitIn(over.Flow, r.Values), func(v slotValue) bool {
		return v.problem != "" || over.Slots[v.slot] != v.value
	})
}

// withoutFlow leaves out a flow and its values. The others can still be for the active flow.
func (t *turn) withoutFlow(r reading, flow string) reading {
	r.Intents = without(r.Intents, flow)
	r.Values = slices.DeleteFunc(slices.Clone(r.Values), func(v spec.ValueReading) bool {
		return t.canUse(flow, v) || !t.canUse(t.state.Task.Flow, v)
	})
	if r.flow == flow {
		r.flow = ""
	}
	return r
}

// runsAgain makes the sentences after the one that starts a flow again about the new run.
func (t *turn) runsAgain(flow string, at int) {
	for i, k := range t.state.Kept {
		if k.At > at {
			t.state.Kept[i].Over = slices.DeleteFunc(slices.Clone(k.Over), func(o spec.Over) bool { return o.Flow == flow })
		}
	}
}

// isUnconfirmed says that a flow has a write with no confirm before it.
func (t *turn) isUnconfirmed(flow string) bool {
	steps := t.graph.Flows[flow].Steps
	return slices.ContainsFunc(steps, func(s spec.Step) bool { return t.isWrite(s) && closestConfirm(steps, s) == "" })
}

// forgetRepeated leaves out a request that was just carried out, when the caller says it again over a reply they didn't hear.
// It says if there was one.
func (t *turn) forgetRepeated(r *reading) bool {
	i := slices.IndexFunc(t.state.Over, func(o spec.Over) bool {
		return !o.Failed && !t.isLookup(o.Flow) && r.has(o.Flow) && (r.flow == "" || r.flow == o.Flow) && !t.hasNews(*r, o) &&
			(len(r.Values) > 0 || o.Flow != t.state.Task.Flow && t.lastRequest(o.Flow) < 0)
	})
	if i < 0 {
		return false
	}
	*r = t.withoutFlow(*r, t.state.Over[i].Flow)
	return true
}

// saysMore says that a reply to "anything else?" has a value that the task before it didn't have: "no, Friday at ten thirty".
func (t *turn) saysMore(r reading) bool {
	return slices.ContainsFunc(r.Values, func(v spec.ValueReading) bool {
		if v.Problem != nil {
			return *v.Problem == spec.ProblemInvalid
		}
		return !slices.ContainsFunc(t.over, func(o spec.Over) bool {
			return slices.Contains(slices.Collect(maps.Values(o.Slots)), v.Value)
		})
	})
}

// forgetStops takes a stop out of the sentences that wait, with what it was about: the flow it was for is over.
func (t *turn) forgetStops() {
	var kept []spec.Kept
	for _, k := range t.state.Kept {
		if hasStop := t.read(k.Heard).has(stopTask); hasStop {
			k.Heard.Reading = t.withoutOver(k.Heard, t.state.Task.Flow)
			if saysNothing(k.Heard.Reading, meaningless...) {
				continue
			}
		}
		kept = append(kept, k)
	}
	t.state.Kept = kept
}

func flowsOf(over []spec.Over) []string {
	var flows []string
	for _, o := range over {
		flows = append(flows, o.Flow)
	}
	return flows
}
