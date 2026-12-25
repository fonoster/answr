package core

import (
	"maps"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/fonoster/answr/spec"
)

// TestRandomWritesWereReadBack loses replies on the way to the caller. A write with a confirm before it may only have values
// that the caller heard since no task was open. It is apart from
// TestRandomWritesAreAgreed because what counts as agreed there would need to know the rules for a lost reply.
func TestRandomWritesWereReadBack(t *testing.T) {
	sessions := 1500
	if more, err := strconv.Atoi(os.Getenv("ANSWR_TEST_SESSIONS")); err == nil {
		sessions = more
	}
	for _, file := range []string{cases + "/graphs/visits.json", cases + "/graphs/trips.json", dentalGraph} {
		t.Run(file[strings.LastIndex(file, "/")+1:], func(t *testing.T) {
			g, writes := loadGraph(t, file), 0
			for seed := range uint64(sessions) {
				writes += readBackSession(t, g, rand.New(rand.NewPCG(seed, 1)))
				if t.Failed() {
					return
				}
			}
			if writes < sessions/20 {
				t.Errorf("only %d writes went out, so this shows little", writes)
			}
		})
	}
}

func readBackSession(t *testing.T, g *spec.Graph, random *rand.Rand) (writes int) {
	s, _, err := Step(g, spec.State{}, spec.Start{Context: contextOf(g), Date: "2026-12-21"})
	if err != nil {
		t.Fatal(err)
	}
	var lookups []string
	for _, id := range slices.Sorted(maps.Keys(g.Flows)) {
		if !writesIn(g, id) {
			lookups = append(lookups, id)
		}
	}
	calls, log := map[string]string{}, []string{}
	heard, reply := map[any]bool{}, []spec.Say{} // the values the caller heard, and what may still be lost
	for range 40 {
		e := purposefulEvent(g, s, calls, random)
		if random.IntN(3) == 0 {
			e = randomEvent(g, s, calls, random)
		}
		h, isHeard := e.(spec.Heard)
		if isHeard && !busy(s) {
			h.Unheard = random.IntN(3) == 0
			if h.Unheard && len(lookups) > 0 && random.IntN(2) == 0 {
				h.Reading = sentence([]string{pick(lookups, random)}).Reading
			}
			e = h
		}
		next, effects, err := Step(g, s, e)
		if err != nil {
			if !strings.Contains(err.Error(), "not supported yet") {
				t.Fatalf("%s: %v", encode(t, e), err)
			}
			continue
		}
		log = append(log, encode(t, e)+"\n    "+encode(t, effects))
		if isHeard && h.Reading.Complete && !h.Reading.Aside { // any other does nothing
			for _, line := range reply {
				for _, value := range line.Values {
					heard[value] = heard[value] || !h.Unheard
				}
			}
			reply = nil
		}
		for _, effect := range effects {
			if line, ok := effect.(spec.Say); ok {
				reply = append(reply, line)
				if line.Text == "" {
					t.Errorf("nothing is said\n%s", strings.Join(log, "\n"))
					return writes
				}
			}
			call, ok := effect.(spec.Call)
			if !ok {
				continue
			}
			calls[call.Call] = call.Tool
			if g.Tools[call.Tool].Effect != spec.EffectWrite {
				continue
			}
			writes++
			step := stepOf(g, next)
			i := slices.IndexFunc(g.Flows[next.Task.Flow].Steps, func(s spec.Step) bool { return s.ID == closestConfirm(g.Flows[next.Task.Flow].Steps, step) })
			said := slotsIn(g.Lines[g.Flows[next.Task.Flow].Steps[i].Confirm].Text)
			for parameter, slot := range step.With {
				if slices.Contains(said, slot) && !heard[call.Arguments[parameter]] {
					t.Errorf("the caller never heard %v\n%s", call.Arguments[parameter], strings.Join(log, "\n"))
					return writes
				}
			}
		}
		if s = next; s.Ended {
			return writes
		}
		if s.Task.Flow == "" {
			clear(heard)
		}
	}
	return writes
}
