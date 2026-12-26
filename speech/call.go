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
	"github.com/fonoster/answr/spec"
)

// quiet is how long nobody speaks before the agent does something about it, in ms.
const quiet = 10000

// patience is how long a provider may take to connect a recognizer, or to give the next sound of a voice. Good ones take well
// under a second, and a caller who hears nothing for longer than this hangs up.
const patience = 5 * time.Second

// liveWait is how long the live LLM has at least, in ms. When the agent is still speaking by then, it has until the end of that.
const liveWait = 2500

// maxEarly is how many seconds of audio wait for the recognizer. A client may send faster than the caller speaks.
const maxEarly = 30

// tooLate is how long after they were spoken words may come before the call says so, in ms. The recognizer tells of its progress
// about four times a second.
const tooLate = 2000

const maxTurn = 2000 // characters of one turn. Reading them takes time that grows with the square of their length

// ErrTooLong says that the caller spoke for too long without a pause.
var ErrTooLong = fmt.Errorf("one turn of the caller has more than %d characters", maxTurn)

// ErrNotHeard says that a call has no recognizer.
var ErrNotHeard = errors.New("nothing hears the caller in this call")

var (
	errSlow  = &providers.Error{Provider: "speech", Kind: providers.KindTimeout, Message: "it took more than 5 seconds"}
	errEarly = errors.New("too much audio came before the recognizer was there")
)

// Options are what a call over audio needs.
type Options struct {
	Session  *session.Session
	Greeting session.Reply    // what Greet says
	STT      providers.STT    // nil when the caller only types
	Listen   providers.Listen // how to hear the caller. Its Rate is that of Write
	Voice    Voice
	Sorry    []string    // what to say when the voice fails, in the first wording that has a recording
	Out      func(Event) // gets the events in order, one at a time. The call waits for it
}

// Event is what happens in a call: SpeechStarted, Words, Turn, TurnGoesOn, Audio, Said, Interrupted, Late, Failed or Over.
// Words, Turn and Interrupted have what was said, so they aren't for a log. Neither are the errors.
type Event interface{ event() }

// SpeechStarted says that the caller began to speak. The client stops what it plays.
type SpeechStarted struct{ AtMs int64 }

// Words are what the caller has said so far in their turn.
type Words struct{ Text string }

// Turn is a turn of the caller, over now, and all that followed.
type Turn struct {
	AtMs   int64
	Reply  int    // the number of what the agent says, 0 for nothing
	Text   string // "" for the greeting, and when nobody has spoken for a while
	Typed  bool
	Steps  []session.Step
	Status session.Status
	Spare  bool // it isn't from the session: the voice failed, and this takes the place of what was to be said
}

// TurnGoesOn has the whole turn, with all that followed since the Turn with the same Reply.
type TurnGoesOn struct{ Turn }

// Audio is a part of the sound of a reply: PCM, 16-bit little-endian mono, at the rate of the voice.
type Audio struct {
	Reply    int
	Sentence int
	PCM      []byte
	Recorded bool
}

// Said says that all the sound of a reply was sent. It can still be playing.
type Said struct{ Reply int }

// Interrupted says that a reply was stopped, or that its voice failed, how much of it had played, and the words of that part. Reply is 0 for a greeting
// that was never said, because the caller spoke first or the call ended before.
type Interrupted struct {
	Reply    int
	PlayedMs int64
	Heard    string
	Err      error // why the voice failed, or nil. Not for a client
}

// Late says that words of the caller came more than 2 seconds after they were spoken, because of the network or the recognizer.
// There is at most one in a call.
type Late struct{ By time.Duration }

// Failed is something that went wrong in a call that goes on.
type Failed struct{ Err error }

// Over says that the agent ended the call or handed it off, and that its last words were sent.
type Over struct{ Status session.Status }

func (SpeechStarted) event() {}
func (Words) event()         {}
func (Turn) event()          {}
func (TurnGoesOn) event()    {}
func (Audio) event()         {}
func (Said) event()          {}
func (Interrupted) event()   {}
func (Late) event()          {}
func (Failed) event()        {}
func (Over) event()          {}

// Call is one call over audio. Its methods are safe for concurrent use.
type Call struct {
	Options
	ctx    context.Context
	cancel context.CancelFunc
	began  time.Time
	done   chan struct{}
	err    error // for after done

	mu      sync.Mutex
	written int // bytes of the caller's audio
	queue   []input
	wake    chan struct{}

	listening sync.Mutex       // for what follows
	stream    providers.Stream // nil until the recognizer is there
	early     []byte           // audio that came before
	finalize  bool             // so did a Finalize

	// These are only for the loop.
	again     int64 // when the turn may be over, 0 for never
	from      int64 // when the caller began to speak, to know what they had heard by then
	active    int64 // when the caller last spoke, or the agent last did something
	opened    bool  // the greeting was said, or it is too late for it
	replies   int
	last      *utterance // nil until the agent says something
	pieces    chan piece // of last. nil when there are no more
	hush      context.CancelFunc
	meanwhile *meanwhile // what is said during a turn, nil when nothing is
	broken    error      // why the voice failed, until voiceFailed
}

// meanwhile is what the agent says while a turn goes on.
type meanwhile struct {
	sent chan struct{} // closed when all of it was sent
	end  int64         // when it has played, for after sent
}

// input is what the loop does next.
type input struct {
	at int64
	do func(at int64) error // an error ends the call
}

// Start begins a call. The agent listens, and says nothing before Greet. It ends when the agent ends it, when ctx ends, or with
// Close.
func Start(ctx context.Context, o Options) (*Call, error) {
	if o.Voice.Rate <= 0 || o.STT != nil && o.Listen.Rate <= 0 {
		return nil, errors.New("the audio has no rate")
	}
	ctx, cancel := context.WithCancel(ctx)
	c := &Call{Options: o, ctx: ctx, cancel: cancel, began: time.Now(), done: make(chan struct{}), wake: make(chan struct{}, 1)}
	if o.STT != nil {
		go c.listen()
	}
	go c.run()
	return c, nil
}

// Write gives audio of the caller to the recognizer: PCM, 16-bit little-endian mono. While that connects, the audio waits.
func (c *Call) Write(pcm []byte) error {
	if c.STT == nil {
		return ErrNotHeard
	}
	c.mu.Lock()
	c.written += len(pcm)
	c.mu.Unlock()
	c.listening.Lock()
	defer c.listening.Unlock()
	if c.stream != nil {
		return c.stream.Write(pcm)
	}
	if len(c.early)+len(pcm) > 2*c.Listen.Rate*maxEarly {
		return errEarly
	}
	c.early = append(c.early, pcm...)
	return nil
}

// Finalize asks the recognizer for the words of what it has.
func (c *Call) Finalize() error {
	if c.STT == nil {
		return ErrNotHeard
	}
	c.listening.Lock()
	defer c.listening.Unlock()
	if c.stream != nil {
		return c.stream.Finalize()
	}
	c.finalize = true
	return nil
}

// listen connects the recognizer, gives it what the caller said meanwhile, and receives.
func (c *Call) listen() {
	ctx, cancel := context.WithCancelCause(c.ctx)
	defer cancel(nil)
	limit := time.AfterFunc(patience, func() { cancel(errSlow) })
	stream, err := c.STT.Listen(ctx, c.Options.Listen)
	if !limit.Stop() {
		err = errSlow
	}
	if err == nil {
		err = c.connected(stream)
	}
	if err != nil {
		if stream != nil {
			stream.Close()
		}
		c.push(func(int64) error { return fmt.Errorf("the recognizer can't hear: %w", err) })
		return
	}
	defer stream.Close()
	c.receive(stream)
}

func (c *Call) connected(stream providers.Stream) error {
	c.listening.Lock()
	defer c.listening.Unlock()
	if len(c.early) > 0 {
		if err := stream.Write(c.early); err != nil {
			return err
		}
	}
	if c.finalize {
		if err := stream.Finalize(); err != nil {
			return err
		}
	}
	c.stream, c.early = stream, nil
	return nil
}

// Greet says the greeting, unless the caller spoke first or it was said already.
func (c *Call) Greet() {
	c.push(func(int64) error {
		if !c.opened {
			c.opened = true
			c.reply(Turn{Steps: c.Greeting.Steps}, false)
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
func (c *Call) receive(stream providers.Stream) {
	warned := false
	for t := range stream.Transcripts() {
		c.mu.Lock()
		written := int64(c.written) * 1000 / int64(2*c.Listen.Rate)
		c.mu.Unlock()
		var late int64 // how long ago the caller said it
		if t.EndMs > 0 {
			late = max(0, written-int64(t.EndMs))
		}
		// Not from late, which has the pause after the last word: a recognizer can end a turn seconds after it.
		if behind := written - int64(t.HeardMs); !warned && t.Text != "" && t.HeardMs > 0 && behind > tooLate {
			warned = true
			c.push(func(int64) error { c.Out(Late{time.Duration(behind) * time.Millisecond}); return nil })
		}
		c.push(func(at int64) error { return c.heard(t, at, at-late) })
	}
	c.push(func(int64) error {
		return fmt.Errorf("the recognizer stopped: %w", cmp.Or(stream.Err(), errors.New("it gave no reason")))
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
		at, do := c.again, c.endTurn
		if at == 0 {
			at, do = c.quietAt(), c.silence
		}
		if at > 0 {
			due = time.After(time.Duration(at-c.now()) * time.Millisecond)
		}
		select {
		case <-c.ctx.Done():
		case <-c.wake:
		case <-due:
			if c.err = do(at); c.err != nil {
				return
			}
		case p, ok := <-c.pieces:
			if c.err = c.sound(p, ok); c.err != nil {
				return
			}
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
	err := c.Session.Listen(c.ctx, notes.Words{
		Text: t.Text, Start: int64(t.StartMs), Ended: t.Ended || t.Final, Unsure: t.Ended && !t.Final, Unheard: c.unheard(),
	}, at)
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
	}
	c.active = at
	if !speaking {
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
	return c.take(Turn{Text: text, Typed: true}, func() (session.Reply, error) {
		return c.Session.Hear(c.ctx, notes.Words{Text: text, Final: true, Unheard: c.unheard()})
	})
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
	return c.take(Turn{Text: c.Session.Words().Text}, func() (r session.Reply, err error) {
		r, c.again, err = c.Session.Next(c.ctx, now)
		return r, err
	})
}

// quietAt is when nobody has spoken for a while, counted from when the caller heard the last word of the agent. It is 0 while
// anybody speaks, and before the greeting.
func (c *Call) quietAt() int64 {
	if c.last == nil || c.pieces != nil || c.Session.Words().Text != "" {
		return 0
	}
	return max(c.active, c.last.end()) + quiet
}

func (c *Call) silence(int64) error {
	return c.take(Turn{}, func() (session.Reply, error) { return c.Session.Silence(c.ctx) })
}

// take runs a turn and says what follows. What comes before a tool or the live LLM is said while that runs.
func (c *Call) take(t Turn, run func() (session.Reply, error)) error {
	started := false
	c.meanwhile = nil
	c.Session.LimitLive(c.limitLive)
	c.Session.BeforeWait(func(r session.Reply) {
		if t.Steps = r.Steps; started || r.Text() != "" {
			c.reply(t, started)
			started = true
			c.sayMeanwhile()
		}
	})
	r, err := run()
	t.Steps, c.active = r.Steps, c.now()
	if len(t.Steps) > 0 {
		c.reply(t, started)
	}
	if err != nil && c.Session.Status() == session.Failed {
		return err
	}
	if err != nil && c.ctx.Err() == nil {
		c.Out(Failed{err})
	}
	if c.broken != nil {
		return c.voiceFailed()
	}
	return nil
}

// reply says what followed a turn, or the rest of it when it has started.
func (c *Call) reply(t Turn, started bool) {
	t.AtMs, t.Status = c.now(), c.Session.Status()
	if !started {
		u := &utterance{id: c.replies + 1, cut: -1}
		u.sentences = sentencesOf(t.Steps)
		if len(u.sentences) == 0 {
			c.Out(t)
			return
		}
		c.say(t, u)
		return
	}
	<-c.meanwhile.sent
	u := c.last
	t.Reply = u.id
	c.Out(TurnGoesOn{t})
	from := len(u.sentences)
	u.sentences = append(u.sentences, sentencesOf(t.Steps)[from:]...)
	if c.broken == nil {
		c.hush()
		c.speak(from)
	}
}

func (c *Call) say(t Turn, u *utterance) {
	c.replies++
	c.last, t.Reply = u, u.id
	c.Out(t)
	c.speak(0)
}

// speak asks for the sound of the last reply, from one of its sentences on.
func (c *Call) speak(from int) {
	ctx, cancel := context.WithCancel(c.ctx)
	c.pieces, c.hush = make(chan piece), cancel
	go c.Voice.say(ctx, c.last.sentences, from, c.pieces)
}

// sayMeanwhile passes on the sound of what was said so far, while the loop is in a turn. The turn waits for the end of it before
// it says more.
func (c *Call) sayMeanwhile() {
	m, pieces := &meanwhile{sent: make(chan struct{})}, c.pieces
	c.meanwhile = m
	if c.broken != nil {
		close(m.sent)
		return
	}
	go func() {
		defer close(m.sent)
		defer func() { m.end = c.last.end() }()
		for p := range pieces {
			if p.err != nil {
				c.broken = p.err
				return
			}
			c.play(p)
		}
	}()
}

// limitLive gives the live LLM until the caller would hear nothing: the end of what is said meanwhile.
func (c *Call) limitLive(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	until, m := c.now()+liveWait, c.meanwhile
	go func() {
		if m != nil {
			select {
			case <-ctx.Done():
				return
			case <-m.sent:
				until = max(until, m.end)
			}
		}
		limit := time.NewTimer(time.Duration(until-c.now()) * time.Millisecond)
		defer limit.Stop()
		select {
		case <-ctx.Done():
		case <-limit.C:
			cancel()
		}
	}()
	return ctx, cancel
}

// sound passes on a piece of the last reply.
func (c *Call) sound(p piece, ok bool) error {
	switch {
	case p.err != nil:
		c.broken = p.err
		return c.voiceFailed()
	case ok:
		c.play(p)
	default:
		c.sent()
		c.Out(Said{c.last.id})
	}
	return nil
}

func (c *Call) play(p piece) {
	u := c.last
	u.add(p.sentence, int64(len(p.pcm))*1000/int64(2*c.Voice.Rate), c.now())
	u.sentences[p.sentence].whole = p.done
	if len(p.pcm) > 0 {
		c.Out(Audio{u.id, p.sentence, p.pcm, p.recorded})
	}
}

func (c *Call) sent() {
	c.hush()
	c.pieces, c.last.sent, c.active = nil, true, c.now()
}

// voiceFailed tells the caller that something is wrong, so that they don't wait in silence. When nothing can be said the call
// ends with an error.
func (c *Call) voiceFailed() error {
	why := fmt.Errorf("the voice failed: %w", c.broken)
	u := c.last
	c.broken = nil
	c.sent()
	end := max(c.active, u.end()) // what was sent still plays
	heard := u.text(end)
	if !u.spare {
		c.Session.Interrupted(heard)
	}
	c.Out(Interrupted{Reply: u.id, PlayedMs: u.played(end), Heard: heard, Err: why})
	if c.Session.Status() != session.Open {
		return nil // it was the last thing to say, and the loop ends the call
	}
	text := c.Voice.recordedOf(c.Sorry)
	if text == "" && len(c.Sorry) > 0 && !errors.Is(why, errSlow) { // a voice that hangs would take as long again
		text = c.Sorry[0]
	}
	if text == "" || u.spare {
		return fmt.Errorf("there is nothing to say: %w", why)
	}
	step := session.Step{Effects: []spec.Effect{spec.Say{Text: text}}}
	c.say(Turn{AtMs: c.now(), Steps: []session.Step{step}, Status: session.Open, Spare: true},
		&utterance{id: c.replies + 1, cut: -1, spare: true, after: end, sentences: sentencesOf([]session.Step{step})})
	return nil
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
	if !c.last.spare {
		c.Session.Interrupted(heard)
	}
	c.Out(Interrupted{Reply: c.last.id, PlayedMs: c.last.played(now), Heard: heard})
}
