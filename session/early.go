package session

import (
	"context"
	"reflect"

	"github.com/fonoster/answr/core"
	"github.com/fonoster/answr/notes"
	"github.com/fonoster/answr/providers/live"
	"github.com/fonoster/answr/spec"
)

// maxEarly is how many times one turn may ask the live LLM before it is over. Each one is paid for.
const maxEarly = 3

// early is a question to the live LLM that was sent while the turn still waited for more words. The caller hears the answer that
// much sooner. When they do go on, nobody uses it.
type early struct {
	turn   live.Turn
	asked  int
	cancel context.CancelFunc // nil when nothing was asked
	done   chan struct{}
	step   *Step // for after done
}

func (e *early) stop() {
	if e.cancel != nil {
		e.cancel()
		e.cancel = nil
	}
}

// isAbout says that the answer is one to this turn. A recognizer adds the punctuation late, and that isn't another question.
func (e *early) isAbout(t live.Turn) bool {
	if e.cancel == nil || !notes.SameWords(e.turn.Ask.Text, t.Ask.Text) {
		return false
	}
	t.Ask.Text = e.turn.Ask.Text
	return reflect.DeepEqual(e.turn, t)
}

// askEarly asks the live LLM now, if the turn would ask it at the time when it ends, and nothing changes until then. Only words
// that look complete are worth it.
func (s *Session) askEarly(ctx context.Context, ends int64) {
	if s.agent.llm == nil || ends == 0 || ends-s.notes.Last() > notes.Pause {
		s.early.stop()
		return
	}
	_, heard, _ := notes.Next(s.notes, ends)
	if heard == nil {
		return
	}
	state, effects, err := core.Step(s.agent.graph, s.state, *heard)
	if err != nil {
		return // the turn itself reports it
	}
	for _, effect := range effects {
		switch asked := effect.(type) {
		case spec.Call: // its outcome changes what the LLM is told
			s.early.stop()
			return
		case spec.AskLive:
			turn := liveTurn(asked, state, s.talkBefore(*heard))
			if s.early.isAbout(turn) || s.early.asked == maxEarly {
				return
			}
			s.early.stop()
			s.early = s.agent.askEarly(ctx, turn, s.early.asked+1)
			return
		}
	}
	s.early.stop()
}

func (a *Agent) askEarly(ctx context.Context, turn live.Turn, asked int) early {
	ctx, cancel := context.WithCancel(ctx)
	e := early{turn: turn, asked: asked, cancel: cancel, done: make(chan struct{}), step: &Step{}}
	go func() {
		defer close(e.done)
		*e.step = a.ask(ctx, turn)
	}()
	return e
}
