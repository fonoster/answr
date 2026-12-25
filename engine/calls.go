package engine

import (
	"container/list"
	"time"

	"github.com/fonoster/answr/record"
	"github.com/fonoster/answr/session"
)

const (
	maxCalls   = 10_000
	forgetOpen = time.Hour        // after the last request of a call
	forgetOver = 10 * time.Minute // when the agent ended it or handed it off
)

// calls are the calls that the engine remembers. Whoever uses it holds Engine.mu.
type calls struct {
	byID map[string]*call
	// The calls that no request is using, those used last at the back. So the next one to forget is always in front.
	open, over list.List
	// forgets gets each call that nobody came back to, before it is gone. It may be nil.
	forgets func(*call)
}

// call is one session. The state is only for whoever has the turn.
type call struct {
	id   string
	turn chan struct{} // holds one value during a turn. Unlike a mutex, it is first come, first served

	// These are for calls.
	requests int // that run or wait
	idle     *list.Element
	in       *list.List // the list of idle
	used     time.Time

	agent   string
	session *session.Session // nil until the call starts
	record  *record.Call     // nil when none is kept, and once it was given away
	count   int              // of answers
	last    *answer          // nil when the first turn failed
	warned  bool             // that the app says other words
}

func (c *call) isOver() bool {
	return c.session != nil && (c.session.Status() == session.Ended || c.session.Status() == session.Handoff)
}

// enter gives the call of an id, a new one when there is none. It gives nil when there are too many. Whoever gets a call
// has to leave it.
func (cs *calls) enter(id string, now time.Time) *call {
	cs.forgetOld(now)
	c, ok := cs.byID[id]
	if !ok {
		if len(cs.byID) >= maxCalls {
			if cs.over.Len() == 0 {
				return nil
			}
			cs.remove(cs.over.Front().Value.(*call))
		}
		c = &call{id: id, turn: make(chan struct{}, 1)}
		cs.byID[id] = c
	}
	cs.busy(c)
	c.requests++
	return c
}

func (cs *calls) leave(c *call, now time.Time) {
	c.requests--
	switch {
	case c.requests > 0:
		return
	case c.session == nil: // it never started
		delete(cs.byID, c.id)
		return
	case c.isOver():
		c.in = &cs.over
	default:
		c.in = &cs.open
	}
	c.used, c.idle = now, c.in.PushBack(c)
}

// count counts a call with a turn as open too: only its turn knows whether it is over.
func (cs *calls) count(now time.Time) (open, running int) {
	cs.forgetOld(now)
	running = len(cs.byID) - cs.open.Len() - cs.over.Len()
	return cs.open.Len() + running, running
}

func (cs *calls) forgetOld(now time.Time) {
	cs.forget(&cs.open, now.Add(-forgetOpen))
	cs.forget(&cs.over, now.Add(-forgetOver))
}

func (cs *calls) forget(idle *list.List, until time.Time) {
	for e := idle.Front(); e != nil && !e.Value.(*call).used.After(until); e = idle.Front() {
		if cs.forgets != nil {
			cs.forgets(e.Value.(*call))
		}
		cs.remove(e.Value.(*call))
	}
}

func (cs *calls) remove(c *call) {
	cs.busy(c)
	delete(cs.byID, c.id)
}

// busy takes a call out of the list it waits in.
func (cs *calls) busy(c *call) {
	if c.idle != nil {
		c.in.Remove(c.idle)
		c.idle, c.in = nil, nil
	}
}

func (cs *calls) clear() {
	clear(cs.byID)
	cs.open.Init()
	cs.over.Init()
}
