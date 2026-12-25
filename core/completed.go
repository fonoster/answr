package core

import (
	"fmt"
	"hash/fnv"
	"slices"

	"github.com/fonoster/answr/spec"
)

// ending is what a reply is about when nothing is open after it.
type ending int

const (
	afterAnswer ending = iota // and after a lookup
	afterTask
)

// completed ends a reply, once no task is open and nothing waits. The graph says if it offers more help. Without the offer, the
// last line is said in one of its `closing` wordings.
func (t *turn) completed(e ending) {
	if t.moreToDo() {
		t.wait(spec.Waiting{})
		t.owed = func() { t.completed(e) }
		return
	}
	t.wait(spec.Waiting{For: spec.WaitingCompleted, Line: t.graph.Completed.Say})
	percent := 100
	if after := t.graph.Completed.After; after != nil {
		percent = after.Answer
		if e == afterTask {
			percent = after.Task
		}
	}
	said := slices.ContainsFunc(t.effects, func(effect spec.Effect) bool { _, ok := effect.(spec.Say); return ok })
	acknowledge := t.graph.Completed.Unasked[affirm]
	switch {
	case t.mayOffer(percent), !said && (e == afterTask || acknowledge.Say == ""):
		t.offer()
	case !said: // nobody may be left in silence
		t.say(acknowledge.Say)
	default:
		t.close()
	}
}

func (t *turn) offer() {
	t.state.Offers++
	t.say(t.graph.Completed.Say)
}

// mayOffer draws with the seed, so that calls differ. With a variety of 0 nothing is drawn.
func (t *turn) mayOffer(percent int) bool {
	if most := t.graph.Completed.Times; most > 0 && t.state.Offers >= most {
		return false
	}
	if t.graph.Policy.Variety == 0 {
		return percent >= 50
	}
	return t.draw("offer", 100) < percent
}

// draw gives a number under n. It is the same one for the same seed, sentence and purpose.
func (t *turn) draw(what string, n int) int {
	h := fnv.New32a()
	fmt.Fprintf(h, "%d/%d/%s", t.state.Seed, t.state.Heard, what)
	return int(h.Sum32() % uint32(n))
}

// offered says that a reply had the offer, or asked how we can help.
func (t *turn) offered(reply []spec.Say) bool {
	return slices.ContainsFunc(reply, func(s spec.Say) bool { return s.Line == t.graph.Completed.Say || s.Line == spec.LineHowHelp })
}

// isLive says that a reply ended with words of the live model.
func isLive(reply []spec.Say) bool { return len(reply) > 0 && reply[len(reply)-1].Line == "" }

// close says the last line of the reply in a wording for the end.
func (t *turn) close() {
	reply := t.state.Reply
	if len(t.effects) == 0 || len(reply) == 0 {
		return
	}
	last, ok := t.effects[len(t.effects)-1].(spec.Say)
	if !ok || last.Line != reply[len(reply)-1].Line || last.Text != reply[len(reply)-1].Text {
		return
	}
	ways := closings(t.graph, last)
	if len(ways) == 0 {
		return
	}
	if t.state.Said == nil {
		t.state.Said = map[string]int{}
	}
	if t.state.Said[last.Text]--; t.state.Said[last.Text] <= 0 {
		delete(t.state.Said, last.Text)
	}
	fewest := t.state.Said[slices.MinFunc(ways, func(a, b spec.Way) int { return t.state.Said[a.Text] - t.state.Said[b.Text] }).Text]
	ways = slices.DeleteFunc(ways, func(w spec.Way) bool { return t.state.Said[w.Text] > fewest })
	total := 0
	for _, w := range ways {
		total += w.Weight
	}
	at := t.draw(last.Line, total)
	i := slices.IndexFunc(ways, func(w spec.Way) bool { at -= w.Weight; return at < 0 })
	last.Text = ways[i].Text
	t.state.Said[last.Text]++
	t.effects[len(t.effects)-1] = last
	t.state.Reply = append(slices.Clone(reply[:len(reply)-1]), last)
}

// closings are the wordings of a line for the end of a reply, with its values.
func closings(g *spec.Graph, line spec.Say) []spec.Way {
	if g.Policy.Variety == 0 {
		return nil
	}
	l := g.Lines[line.Line]
	var ways []spec.Way
	for _, way := range l.Closing {
		if slices.Equal(slotsIn(way.Text), slotsIn(l.Text)) {
			way.Text, _ = fillIn(g, way.Text, line.Values)
			ways = append(ways, way)
		}
	}
	return ways
}
