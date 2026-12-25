package speech

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/fonoster/answr/notes"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/session"
)

const maxTurn = 2000 // characters of one turn. Reading them takes time that grows with the square of their length

// ErrTooLong says that the caller spoke for too long without a pause.
var ErrTooLong = fmt.Errorf("one turn of the caller has more than %d characters", maxTurn)

// ErrNotHeard says that a call has no recognizer.
var ErrNotHeard = errors.New("nothing hears the caller in this call")

// Options are what a call over audio needs.
type Options struct {
	Session  *session.Session
	Greeting session.Reply    // what Greet says
	STT      providers.STT    // nil when the caller only types
	Listen   providers.Listen // how to hear the caller. Its Rate is that of Write
	Voice    Voice
	Out      func(Event) // gets the events in order, one at a time. The call waits for it
}

// Event is what happens in a call: SpeechStarted, Words, Turn, Audio, Said, Interrupted, Failed or Over.
// Words, Turn and Interrupted have what was said, so they aren't for a log. Neither is the error of Failed.
type Event interface{ event() }

// SpeechStarted says that the caller began to speak. The client stops what it plays.
type SpeechStarted struct{ AtMs int64 }

// Words are what the caller has said so far in their turn.
type Words struct{ Text string }

// Turn is a turn of the caller, over now, and all that followed.
type Turn struct {
	AtMs   int64
	Reply  int    // the number of what the agent says, 0 for nothing
	Text   string // "" for the greeting
	Typed  bool
	Steps  []session.Step
	Status session.Status
}

// Audio is a part of the sound of a reply: PCM, 16-bit little-endian mono, at the rate of the voice.
type Audio struct {
	Reply    int
	Sentence int
	PCM      []byte
	Recorded bool
}

// Said says that all the sound of a reply was sent. It can still be playing.
type Said struct{ Reply int }

// Interrupted says that a reply was stopped, how much of it had played, and the words of that part. Reply is 0 for a greeting
// that was never said, because the caller spoke first or the call ended before.
type Interrupted struct {
	Reply    int
	PlayedMs int64
	Heard    string
}

// Failed is something that went wrong in a call that goes on.
type Failed struct{ Err error }

// Over says that the agent ended the call or handed it off, and that its last words were sent.
type Over struct{ Status session.Status }

func (SpeechStarted) event() {}
func (Words) event()         {}
func (Turn) event()          {}
func (Audio) event()         {}
func (Said) event()          {}
func (Interrupted) event()   {}
func (Failed) event()        {}
func (Over) event()          {}

// Call is one call over audio. Its methods are safe for concurrent use.
type Call struct {
	Options
	ctx    context.Context
	cancel context.CancelFunc
	began  time.Time
	stream providers.Stream
	done   chan struct{}
	err    error // for after done

	mu      sync.Mutex
	written int // bytes of the caller's audio
	queue   []input
	wake    chan struct{}

	// These are only for the loop.
	again   int64 // when the turn may be over, 0 for never
	from    int64 // when the caller began to speak, to know what they had heard by then
	opened  bool  // the greeting was said, or it is too late for it
	replies int
	last    *utterance // nil until the agent says something
	pieces  chan piece // of last. nil when there are no more
	hush    context.CancelFunc
}

// input is what the loop does next.
type input struct {
	at int64
	do func(at int64) error // an error ends the call
}

// Start begins a call. The agent listens, and says nothing before Greet. It ends when the agent ends it, when ctx ends, or with Close.
func Start(ctx context.Context, o Options) (*Call, error) {
	if o.Voice.Rate <= 0 || o.STT != nil && o.Listen.Rate <= 0 {
		return nil, errors.New("the audio has no rate")
	}
	ctx, cancel := context.WithCancel(ctx)
	c := &Call{Options: o, ctx: ctx, cancel: cancel, began: time.Now(), done: make(chan struct{}), wake: make(chan struct{}, 1)}
	if o.STT != nil {
		var err error
		if c.stream, err = o.STT.Listen(ctx, o.Listen); err != nil {
			cancel()
			return nil, err
		}
		go c.receive()
	}
	go c.run()
	return c, nil
}

// Write gives audio of the caller to the recognizer: PCM, 16-bit little-endian mono.
func (c *Call) Write(pcm []byte) error {
	if c.stream == nil {
		return ErrNotHeard
	}
	c.mu.Lock()
	c.written += len(pcm)
	c.mu.Unlock()
	return c.stream.Write(pcm)
}

// Finalize asks the recognizer for the words of what it has.
func (c *Call) Finalize() error {
	if c.stream == nil {
		return ErrNotHeard
	}
	return c.stream.Finalize()
}

// Greet says the greeting, unless the caller spoke first or it was said already.
func (c *Call) Greet() {
	c.push(func(int64) error {
		if !c.opened {
			c.opened = true
			c.reply(Turn{Steps: c.Greeting.Steps})
		}
		return nil
	})
}

// Type gives the agent a whole sentence as text.
func (c *Call) Type(text string) { c.push(func(at int64) error { return c.typed(text, at) }) }

// Stop stops what the agent is saying.
func (c *Call) Stop() { c.push(func(int64) error { c.interrupt(); return nil }) }

// Played says that the client stopped a reply, and how much of it had played. Without it, the clock decides.
func (c *Call) Played(reply int, ms int64) {
	c.push(func(int64) error {
		if c.last != nil && c.last.id == reply {
			c.last.cut = max(0, ms)
			c.interrupt()
		}
		return nil
	})
}

// Close hangs up. A tool that was called still gets to answer.
func (c *Call) Close() { c.cancel() }

// Wait gives why the call ended, once it did: nil when the agent ended it, and the error of the context after Close.
func (c *Call) Wait() error {
	<-c.done
	return c.err
}

func (c *Call) now() int64 { return time.Since(c.began).Milliseconds() }

func (c *Call) push(do func(int64) error) {
	c.mu.Lock()
	c.queue = append(c.queue, input{c.now(), do})
	c.mu.Unlock()
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *Call) next() (input, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.queue) == 0 {
		return input{}, false
	}
	in := c.queue[0]
	c.queue = c.queue[1:]
	return in, true
}

// receive takes the transcripts as they come, also while a turn runs, so that each has its time.
func (c *Call) receive() {
	for t := range c.stream.Transcripts() {
		c.mu.Lock()
		written := int64(c.written) * 1000 / int64(2*c.Listen.Rate)
		c.mu.Unlock()
		var late int64 // how long ago the caller said it
		if t.EndMs > 0 {
			late = max(0, written-int64(t.EndMs))
		}
		c.push(func(at int64) error { return c.heard(t, at, at-late) })
	}
	c.push(func(int64) error {
		return fmt.Errorf("the recognizer stopped: %w", cmp.Or(c.stream.Err(), errors.New("it gave no reason")))
	})
}

func (c *Call) run() {
	defer close(c.done)
	defer func() {
		if c.err != nil {
			c.interrupt() // nobody hears the rest of what the agent was saying
		}
		c.skipGreeting()
		c.cancel()
		if c.stream != nil {
			c.stream.Close()
		}
	}()
	for {
		if c.err = c.ctx.Err(); c.err != nil {
			return
		}
		if c.pieces == nil && c.Session.Status() != session.Open {
			c.Out(Over{c.Session.Status()})
			return
		}
		if in, ok := c.next(); ok {
			if c.err = in.do(in.at); c.err != nil {
				return
			}
			continue
		}
		var due <-chan time.Time
		if c.again > 0 {
			due = time.After(time.Duration(c.again-c.now()) * time.Millisecond)
		}
		select {
		case <-c.ctx.Done():
		case <-c.wake:
		case <-due:
			if c.err = c.endTurn(c.again); c.err != nil {
				return
			}
		case p, ok := <-c.pieces:
			c.sound(p, ok)
		}
	}
}

// heard takes words of the caller that came at a time. They were said by the time said.
func (c *Call) heard(t providers.Transcript, at, said int64) error {
	if err := c.endTurnBy(at); err != nil {
		return err
	}
	speaking := c.Session.Words().Text != ""
	if !speaking {
		c.from = said
	}
	err := c.Session.Listen(c.ctx, notes.Words{Text: t.Text, Start: int64(t.StartMs), Unheard: c.unheard()}, at)
	switch {
	case errors.Is(err, session.ErrOver):
		return nil
	case err != nil && c.Session.Status() == session.Failed:
		return err
	}
	text := c.Session.Words().Text
	switch {
	case utf8.RuneCountInString(text) > maxTurn:
		return ErrTooLong
	case text == "": // silence, or a correction of a turn that is over
		c.again = 0
		return nil
	case !speaking:
		c.Out(SpeechStarted{at})
		c.skipGreeting()
		c.interrupt()
	}
	c.Out(Words{text})
	return c.endTurn(at) // which reads the words again if that failed
}

func (c *Call) typed(text string, at int64) error {
	if err := c.endTurnBy(at); err != nil {
		return err
	}
	if utf8.RuneCountInString(text) > maxTurn {
		c.Out(Failed{ErrTooLong})
		return nil
	}
	c.from, c.again = at, 0
	c.skipGreeting()
	c.interrupt()
	r, err := c.Session.Hear(c.ctx, notes.Words{Text: text, Final: true, Unheard: c.unheard()})
	return c.turned(Turn{Text: text, Steps: r.Steps, Typed: true}, err)
}

// unheard says that the caller began to speak before they had heard the last reply.
func (c *Call) unheard() bool { return c.last != nil && !c.last.heard(c.from) }

// endTurnBy ends a turn that was over before something else came.
func (c *Call) endTurnBy(at int64) error {
	if c.again == 0 || c.again > at {
		return nil
	}
	return c.endTurn(c.again)
}

func (c *Call) endTurn(now int64) error {
	text := c.Session.Words().Text
	r, again, err := c.Session.Next(c.ctx, now)
	c.again = again
	return c.turned(Turn{Text: text, Steps: r.Steps}, err)
}

func (c *Call) turned(t Turn, err error) error {
	if len(t.Steps) > 0 {
		c.reply(t)
	}
	if err != nil && c.Session.Status() == session.Failed {
		return err
	}
	if err != nil && c.ctx.Err() == nil {
		c.Out(Failed{err})
	}
	return nil
}

// reply says what followed a turn.
func (c *Call) reply(t Turn) {
	t.AtMs, t.Status = c.now(), c.Session.Status()
	u := newUtterance(c.replies+1, t.Steps)
	if len(u.sentences) == 0 {
		c.Out(t)
		return
	}
	c.replies++
	c.last, t.Reply = u, u.id
	c.Out(t)
	ctx, cancel := context.WithCancel(c.ctx)
	c.pieces, c.hush = make(chan piece), cancel
	go c.Voice.say(ctx, u.texts(), c.pieces)
}

// sound passes on a piece of the last reply.
func (c *Call) sound(p piece, ok bool) {
	u := c.last
	if !ok || p.err != nil {
		c.hush()
		c.pieces, u.sent = nil, true
		if p.err != nil {
			c.Out(Failed{fmt.Errorf("the voice failed: %w", p.err)})
		}
		c.Out(Said{u.id})
		return
	}
	u.add(p.sentence, int64(len(p.pcm))*1000/int64(2*c.Voice.Rate), c.now())
	u.sentences[p.sentence].whole = p.done
	if len(p.pcm) > 0 {
		c.Out(Audio{u.id, p.sentence, p.pcm, p.recorded})
	}
}

// skipGreeting takes a greeting that wasn't said out of the call, so that nobody believes the caller heard it.
func (c *Call) skipGreeting() {
	if !c.opened {
		c.opened = true
		c.Session.Interrupted("")
		c.Out(Interrupted{})
	}
}

// interrupt stops the last reply, if it still plays.
func (c *Call) interrupt() {
	now := c.now()
	if c.last == nil || !c.last.playing(now) {
		return
	}
	c.hush()
	c.pieces = nil
	c.last.stopped, c.last.stop = true, now
	heard := c.last.text(now)
	c.Session.Interrupted(heard)
	c.Out(Interrupted{c.last.id, c.last.played(now), heard})
}
