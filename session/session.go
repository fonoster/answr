// Package session runs calls: it gives the events of each one to the state machine, in order, and runs the tools that it
// asks for. Every host shares this loop.
package session

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/fonoster/answr/core"
	"github.com/fonoster/answr/nlu"
	"github.com/fonoster/answr/notes"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/live"
	"github.com/fonoster/answr/providers/tools"
	"github.com/fonoster/answr/spec"
)

// maxResults is how many results can follow one sentence. Two calls whose fields change each other's `with` would
// never stop otherwise.
const maxResults = 100

// maxTalk is how many of the last things said the live LLM gets.
const maxTalk = 40

// ErrOver says that the agent ended the call or handed it off.
var ErrOver = errors.New("the call is over")

// ErrReading says that a sentence could not be read. What it wraps can quote the sentence, so it isn't for a log.
var ErrReading = errors.New("the sentence could not be read")

// Tools runs the tools of an agent. *tools.Runner is one.
type Tools interface {
	Run(ctx context.Context, session string, c spec.Call) (spec.ToolResult, error)
}

// Agent is a bundle, ready for calls. Many sessions can run at once.
type Agent struct {
	graph *spec.Graph
	nlu   nlu.Understander
	tools Tools

	llm      providers.LLM // nil for backup lines only
	liveWith spec.Live
}

// Load prepares a bundle. The error is nlu.ErrOtherModel when the classifier or the manifest names another model than e.
// t can be nil for an agent without tools. llm answers the turns off the map, as the live.json of the bundle says. Without
// one of the two, those get their backup lines.
func Load(b *spec.Bundle, e nlu.Embedder, t Tools, llm providers.LLM) (*Agent, error) {
	if named, given := b.Manifest.NLU.Model, e.Model(); named != given {
		return nil, fmt.Errorf("%w: the manifest names %+v, and this is %+v", nlu.ErrOtherModel, named, given)
	}
	head, err := nlu.ReadHead(b.Head)
	if err != nil {
		return nil, fmt.Errorf("reading the classifier: %w", err)
	}
	m, err := nlu.NewMatcher(head, e)
	if err != nil {
		return nil, err
	}
	r, err := nlu.NewReader(b.Graph, m)
	if err != nil {
		return nil, err
	}
	a := New(b.Graph, r, t)
	if b.Live != nil && llm != nil {
		a = a.WithLive(llm, *b.Live)
	}
	return a, nil
}

// New makes an agent from its parts, with backup lines only. It keeps g, which must not change.
func New(g *spec.Graph, u nlu.Understander, t Tools) *Agent {
	return &Agent{graph: g, nlu: u, tools: t}
}

// WithLive gives an agent whose turns off the map go to an LLM.
func (a *Agent) WithLive(llm providers.LLM, l spec.Live) *Agent {
	out := *a
	out.llm, out.liveWith = llm, l
	return &out
}

// Today is the date in the agent's time zone, or in UTC when it has none.
func (a *Agent) Today(now time.Time) (string, error) {
	zone, err := time.LoadLocation(a.graph.Agent.Timezone) // "" is UTC
	if err != nil {
		return "", fmt.Errorf("the time zone of the agent: %w", err)
	}
	return now.In(zone).Format(time.DateOnly), nil
}

// Wordings are the texts of a line that has no values, or nil.
func (a *Agent) Wordings(line string) []string {
	l, ok := a.graph.Lines[line]
	if !ok {
		return nil
	}
	texts := []string{l.Text}
	for _, way := range l.Ways {
		texts = append(texts, way.Text)
	}
	return slices.DeleteFunc(texts, func(text string) bool { return strings.Contains(text, "{") })
}

// Language is what the agent speaks, as en-US.
func (a *Agent) Language() string { return a.graph.Agent.Language }

// Options are what a session starts with.
type Options struct {
	ID      string // goes into the Idempotency-Key of every call. See tools.ValidSession
	Date    string // required, a real day as 2026-12-21
	Seed    int64
	Context spec.Values
	// Client runs a tool that has no http, where the client of the engine can. nil leaves its outcome at "error".
	Client func(context.Context, spec.Call) (spec.ToolResult, error)
	Watch  func(Step) // gets each step as soon as it is done, before its tool runs. May be nil
}

// Status says whether a call goes on.
type Status string

// Every Status.
const (
	Open    Status = "open"
	Ended   Status = "ended"
	Handoff Status = "handoff"
	Failed  Status = "failed" // an error the session could not survive
)

// Session is one call.
type Session struct {
	agent  *Agent
	id     string
	client func(context.Context, spec.Call) (spec.ToolResult, error)
	watch  func(Step)
	before func(Reply)                                                 // see BeforeWait
	limit  func(context.Context) (context.Context, context.CancelFunc) // see LimitLive
	state  spec.State
	status Status
	failed error // why the status is Failed
	notes  notes.Call
	talk   []live.Said // what the live LLM gets of the call. The replies aren't notes
	cut    bool        // talk has only what was heard of the last reply
	early  early
}

// Reply is everything that followed one sentence, in order.
type Reply struct{ Steps []Step }

// Text is every `say`, joined with a space.
func (r Reply) Text() string {
	var said []string
	for _, step := range r.Steps {
		for _, effect := range step.Effects {
			if say, ok := effect.(spec.Say); ok {
				said = append(said, say.Text)
			}
		}
	}
	return strings.Join(said, " ")
}

// Step is one event and what the state machine did with it.
type Step struct {
	Event   spec.Event
	Effects []spec.Effect
	Err     error       // why the outcome of a tool_result is "error", or why a live_done failed. The latter can quote the caller
	Moves   []core.Move // how the state machine got to the effects
}

// IsRetry says that a call failed and was sent again. What the agent says in it, as in "One moment, please.", is no answer.
func (s Step) IsRetry() bool {
	result, ok := s.Event.(spec.ToolResult)
	return ok && slices.ContainsFunc(s.Effects, func(e spec.Effect) bool {
		call, ok := e.(spec.Call)
		return ok && call.Call == result.Call
	})
}

// Start begins a call. The reply has the greeting.
func (a *Agent) Start(ctx context.Context, o Options) (*Session, Reply, error) {
	if !tools.ValidSession(o.ID) {
		return nil, Reply{}, errors.New("the session id must be printable ASCII without quotes or backslashes, and not empty")
	}
	if _, err := time.Parse(time.DateOnly, o.Date); err != nil {
		return nil, Reply{}, fmt.Errorf("the date of the call must be a real day as 2026-12-21, not %q", o.Date)
	}
	if a.tools == nil && len(a.graph.Tools) > 0 {
		return nil, Reply{}, errors.New("the agent has tools, and nothing to run them")
	}
	s := &Session{agent: a, id: o.ID, client: o.Client, watch: o.Watch, status: Open}
	r, err := s.run(ctx, spec.Start{Context: o.Context, Date: o.Date, Seed: o.Seed})
	if err != nil {
		return nil, r, err
	}
	s.talk = said(s.talk, r)
	return s, r, nil
}

// Status says whether the call goes on.
func (s *Session) Status() Status { return s.status }

// BeforeWait gives do what a turn has said so far, each time before a tool or the live LLM is asked. A host that speaks can say
// it at once.
func (s *Session) BeforeWait(do func(Reply)) { s.before = do }

// LimitLive ends the wait for the live LLM when the context that limit gives is over. The planned text is said then, and an answer
// that comes later is dropped. Without it, only the limit of the LLM counts.
func (s *Session) LimitLive(limit func(context.Context) (context.Context, context.CancelFunc)) {
	s.limit = limit
}

// Notes are what the components found so far. They have what the caller said, so they aren't for a log.
func (s *Session) Notes() []notes.Note { return s.notes.Notes() }

// Words are what the caller has said that no turn took yet.
func (s *Session) Words() notes.Words { return s.notes.Words() }

// Hear takes one sentence and returns when the agent has nothing more to say. One at a time. Once the sentence is taken,
// the turn finishes, also when ctx ends.
//
// After an error the session is as before the sentence, unless Status is Failed. Then it can't go on: every later Hear
// returns the same error and sends nothing.
func (s *Session) Hear(ctx context.Context, w notes.Words) (Reply, error) {
	switch {
	case s.status == Failed:
		return Reply{}, s.failed
	case s.status != Open:
		return Reply{}, ErrOver
	}
	at := s.notes.Last()
	call, err := s.read(ctx, s.notes.With(notes.Note{By: notes.Typed, At: at, Words: &w}), at)
	if err != nil {
		return Reply{}, err
	}
	call, heard, _ := notes.Next(call, at)
	if heard == nil {
		s.notes = call
		return Reply{}, nil
	}
	r, err := s.turn(ctx, *heard)
	if len(r.Steps) > 0 { // or the state machine refused the sentence, and the client sends it again
		s.notes = call
	}
	return r, err
}

// Listen takes words from speech to text, which came at a time in ms on the clock of the host. They only end a turn in Next.
// When they can't be read they stay in the notes, since a recognizer doesn't send them again, and Next reads them.
func (s *Session) Listen(ctx context.Context, w notes.Words, at int64) error {
	switch {
	case s.status == Failed:
		return s.failed
	case s.status != Open:
		return ErrOver
	}
	waiting := s.state.Turn().Waiting
	w.Deciding = waiting == spec.WaitingConfirm || waiting == spec.WaitingOffer
	s.notes = s.notes.With(notes.Note{By: notes.Speech, At: at, Words: &w})
	var err error
	s.notes, err = s.read(ctx, s.notes, at)
	if s.Words().Text == "" { // the recognizer took it all back
		s.early.stop()
	}
	return err
}

// Next ends the turn if the caller is done by now, and returns when the agent has nothing more to say, as Hear does. When the
// turn goes on the reply has no steps, and again is when to ask next if no other words come. 0 is never.
//
// A host asks at that time, and before it gives words that came after it. So the notes and their times give the same turns.
// ctx has to live until the turn is over: a question to the live LLM can start in one call and be used in a later one.
func (s *Session) Next(ctx context.Context, now int64) (r Reply, again int64, err error) {
	switch {
	case s.status == Failed:
		return Reply{}, 0, s.failed
	case s.status != Open:
		return Reply{}, 0, ErrOver
	}
	if s.notes, err = s.read(ctx, s.notes, now); err != nil {
		return Reply{}, 0, err
	}
	call, heard, again := notes.Next(s.notes, now)
	s.notes = call
	if heard == nil {
		s.askEarly(ctx, again)
		return Reply{}, again, nil
	}
	r, err = s.turn(ctx, *heard)
	return r, 0, err
}

// Silence says that nobody has spoken for a while, and returns as Hear does. While the caller speaks, the reply has no steps.
func (s *Session) Silence(ctx context.Context) (Reply, error) {
	switch {
	case s.status == Failed:
		return Reply{}, s.failed
	case s.status != Open:
		return Reply{}, ErrOver
	case s.Words().Text != "":
		return Reply{}, nil
	}
	r, err := s.run(ctx, spec.Silence{})
	if len(r.Steps) > 0 {
		s.talk, s.cut = said(s.talk, r), false
	}
	return r, err
}

// read adds what the words of the open turn mean, unless a reading is about them already. After an error the call is c.
func (s *Session) read(ctx context.Context, c notes.Call, at int64) (notes.Call, error) {
	if !c.Unread() {
		return c, nil
	}
	reading, err := s.agent.nlu.Read(ctx, c, s.state.Turn())
	if err != nil {
		return c, fmt.Errorf("%w: %w", ErrReading, err)
	}
	return c.With(notes.Note{By: notes.Intent, At: at, Reading: &reading, About: c.Len()}), nil
}

// turn runs a sentence, and keeps it and the reply for the live LLM.
func (s *Session) turn(ctx context.Context, heard spec.Heard) (Reply, error) {
	defer func() {
		s.early.stop()
		s.early = early{}
	}()
	before := s.talk
	s.talk = s.talkBefore(heard)
	r, err := s.run(ctx, heard)
	if len(r.Steps) == 0 { // the state machine refused the sentence
		s.talk = before
		return r, err
	}
	s.talk, s.cut = said(append(slices.Clip(s.talk), live.Said{Text: heard.Text}), r), false
	return r, err
}

// talkBefore is the talk without a reply that the caller hadn't heard when they said something.
func (s *Session) talkBefore(heard spec.Heard) []live.Said {
	if last := len(s.talk) - 1; heard.Unheard && !s.cut && last >= 0 && s.talk[last].Agent {
		return s.talk[:last]
	}
	return s.talk
}

// Interrupted keeps only the words that the caller heard of the last reply, for the live LLM.
func (s *Session) Interrupted(heard string) {
	last := len(s.talk) - 1
	if last < 0 || !s.talk[last].Agent {
		return
	}
	s.talk = slices.Clone(s.talk[:last])
	s.cut = true
	if heard != "" {
		s.talk = append(s.talk, live.Said{Agent: true, Text: heard})
	}
}

// said adds a reply to the talk, and drops what is too old.
func said(talk []live.Said, r Reply) []live.Said {
	if text := r.Text(); text != "" {
		talk = append(slices.Clip(talk), live.Said{Agent: true, Text: text})
	}
	return talk[max(0, len(talk)-maxTalk):]
}

// run gives an event to the state machine, and then the answer to each call and each ask_live that follows from it.
func (s *Session) run(ctx context.Context, first spec.Event) (Reply, error) {
	var r Reply
	asked, err := s.step(&r, Step{Event: first})
	if err != nil {
		return r, err
	}
	// A booking that went out must reach the state. Each tool has its own time limit.
	ctx = context.WithoutCancel(ctx)
	for results := 0; len(asked) > 0; results++ {
		if results == maxResults {
			return r, s.fail(fmt.Errorf("more than %d events after one sentence", maxResults))
		}
		if s.before != nil {
			s.before(r)
		}
		more, err := s.step(&r, s.answer(ctx, asked[0]))
		if err != nil {
			return r, s.fail(err)
		}
		asked = append(asked[1:], more...)
	}
	return r, nil
}

// answer runs a tool, or asks the live LLM.
func (s *Session) answer(ctx context.Context, asked spec.Effect) Step {
	call, ok := asked.(spec.Call)
	if !ok {
		return s.askLive(ctx, asked.(spec.AskLive))
	}
	result, err := s.agent.tools.Run(ctx, s.id, call)
	if errors.Is(err, tools.ErrNoHTTP) && s.client != nil {
		result, err = s.client(ctx, call)
	}
	return Step{Event: result, Err: err}
}

func (s *Session) askLive(ctx context.Context, asked spec.AskLive) Step {
	a := s.agent
	if a.llm == nil {
		failed := true
		return Step{Event: spec.LiveDone{Failed: &failed}}
	}
	if s.limit != nil {
		var cancel context.CancelFunc
		ctx, cancel = s.limit(ctx)
		defer cancel()
	}
	turn := liveTurn(asked, s.state, s.talk)
	var step Step
	if s.early.isAbout(turn) {
		select {
		case <-s.early.done: // it has a time limit
			return *s.early.step
		case <-ctx.Done():
			s.early.stop()
		}
	} else {
		step = a.ask(ctx, turn)
	}
	if ctx.Err() != nil && (step.Event == nil || step.Err != nil) {
		failed := true
		provider, _, _ := strings.Cut(a.liveWith.LLM, "/")
		late := &providers.Error{Provider: provider, Kind: providers.KindTimeout, Message: "the answer came too late to be said"}
		return Step{Event: spec.LiveDone{Failed: &failed}, Err: late}
	}
	return step
}

func liveTurn(asked spec.AskLive, state spec.State, talk []live.Said) live.Turn {
	now := state.Turn()
	return live.Turn{Ask: asked, Date: now.Date, Known: now.Slots, Talk: talk}
}

func (a *Agent) ask(ctx context.Context, turn live.Turn) Step {
	done, _, err := live.Answer(ctx, a.llm, a.graph, a.liveWith.SystemPrompt, turn)
	if e, ok := errors.AsType[*providers.Error](err); ok && e.Provider == "" {
		e.Provider, _, _ = strings.Cut(a.liveWith.LLM, "/")
	}
	return Step{Event: done, Err: err}
}

// step gives one event to the state machine. It adds the step to the reply, and gives the effects that wait for an answer.
func (s *Session) step(r *Reply, step Step) (asked []spec.Effect, err error) {
	next, effects, moves, err := core.Trace(s.agent.graph, s.state, step.Event)
	if err != nil {
		// Why a live turn failed can quote the caller, and this error is logged.
		if _, ok := step.Event.(spec.ToolResult); ok && step.Err != nil {
			err = fmt.Errorf("%w: %w", err, step.Err)
		}
		return nil, err
	}
	s.state, step.Effects, step.Moves = next, effects, moves
	r.Steps = append(r.Steps, step)
	if s.watch != nil {
		s.watch(step)
	}
	for _, effect := range effects {
		switch e := effect.(type) {
		case spec.Say:
		case spec.Call, spec.AskLive:
			asked = append(asked, e)
		case spec.End:
			s.status = Ended
		case spec.Handoff:
			s.status = Handoff
		default:
			return nil, s.fail(fmt.Errorf("the effect %T is not supported yet", effect))
		}
	}
	return asked, nil
}

func (s *Session) fail(err error) error {
	s.status, s.failed = Failed, err
	return err
}
