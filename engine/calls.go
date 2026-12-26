package engine

import (
	"cmp"
	"container/list"
	"slices"
	"strings"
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
	// byTag has each call by what its tool call ids have, and byKey those that said no id, by the talk of their last request.
	byTag map[string]*call
	byKey map[digest][]*call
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
	unnamed  bool   // the client didn't say which call it is
	key      digest // of byKey
	first    digest // of the talk that began it
	// What the agent said since the last sentence, and the proof of the last answer. Both are "" while a request runs.
	text, proof string
	ranTools    bool // the client was asked to run one

	tag     string // never changes
	agent   string
	session *session.Session // nil until the call starts
	record  *record.Call     // nil when none is kept, and once it was given away
	count   int              // of answers
	last    *answer          // nil when the first turn failed
	began   digest           // the request with the last sentence. The later ones of its turn have the results of tools
	held    string           // what the caller said while a tool ran
	warned  bool             // that the app says other words
}

func (c *call) isOver() bool {
	return c.session != nil && (c.session.Status() == session.Ended || c.session.Status() == session.Handoff)
}

func newCalls() calls {
	return calls{byID: map[string]*call{}, byTag: map[string]*call{}, byKey: map[digest][]*call{}}
}

// find gives the id of the call that a request goes on with, or "" for a new one. A client that doesn't say it sends the whole
// conversation: the ids of its tool calls, or else what was said, tell which call it is. Two calls in which the same was said
// are in the same state, unless tools gave them something that nobody said. Then a guess could book for somebody else.
func (cs *calls) find(r *request) string {
	if r.session != "" {
		return r.session
	}
	for _, m := range slices.Backward(r.messages) {
		for id := range strings.FieldsSeq(m.ids) {
			if c := cs.byTag[tagOf(id)]; c != nil {
				return c.id
			}
		}
	}
	base, spoken := r.before()
	if len(base) == 0 && spoken == "" {
		return ""
	}
	found := slices.DeleteFunc(slices.Clone(cs.byKey[r.digestOf(base)]), func(c *call) bool {
		return !startsWith(c.text, spoken) && (c.proof == "" || !hasWordsOf(spoken, c.proof))
	})
	// Or it is the same request again. Not the one that began a call: many callers begin with the same words.
	if _, said := r.sentence(); said && len(found) != 1 {
		key := r.digestOf(r.talk())
		for _, c := range cs.byKey[key] {
			if c.first != key {
				found = append(found, c)
			}
		}
	}
	// Two sentences in a row: nothing shows that this caller heard what a tool gave the other one, or is about to.
	if spoken == "" {
		found = slices.DeleteFunc(found, func(c *call) bool { return c.ranTools || c.requests > 0 })
	}
	if len(found) == 0 || len(found) > 1 && slices.ContainsFunc(found, func(c *call) bool { return c.ranTools }) {
		return ""
	}
	return found[0].id
}

// startsWith says that a text begins with all the words of another, which an app can cut where the caller spoke.
func startsWith(text, start string) bool {
	all, first := words(text), words(start)
	return len(all) >= len(first) && slices.Equal(all[:len(first)], first)
}

// put says what was said in a call without a name.
func (cs *calls) put(c *call, key digest) {
	cs.unput(c)
	c.key = key
	cs.byKey[key] = append(cs.byKey[key], c)
}

func (cs *calls) unput(c *call) {
	left := slices.DeleteFunc(cs.byKey[c.key], func(other *call) bool { return other == c })
	if len(left) == 0 {
		delete(cs.byKey, c.key)
		return
	}
	cs.byKey[c.key] = left
}

// enter gives the call of an id, a new one when there is none. It gives nil when there are too many. Whoever gets a call
// has to leave it.
func (cs *calls) enter(r *request, now time.Time) *call {
	cs.forgetOld(now)
	id := cs.find(r)
	c, ok := cs.byID[id]
	if !ok {
		if len(cs.byID) >= maxCalls {
			if cs.over.Len() == 0 {
				return nil
			}
			cs.remove(cs.over.Front().Value.(*call))
		}
		tag := newTag()
		c = &call{id: cmp.Or(id, "chat-"+tag), tag: tag, unnamed: id == "", first: r.digestOf(r.talk()), turn: make(chan struct{}, 1)}
		cs.byID[c.id], cs.byTag[tag] = c, c
	}
	if c.unnamed {
		cs.put(c, r.digestOf(r.talk()))
		c.text, c.proof = "", ""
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
		cs.remove(c)
		return
	case c.isOver():
		c.in = &cs.over
	default:
		c.in = &cs.open
	}
	c.used, c.idle = now, c.in.PushBack(c)
	if c.unnamed && c.last != nil {
		cs.put(c, c.last.talk)
		c.text, c.proof = c.last.spoken, c.last.proof
		c.ranTools = c.ranTools || c.last.call != nil
	}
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
	delete(cs.byTag, c.tag)
	if c.unnamed {
		cs.unput(c)
	}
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
	clear(cs.byTag)
	clear(cs.byKey)
	cs.open.Init()
	cs.over.Init()
}
