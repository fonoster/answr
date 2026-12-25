// Package engine serves agents over HTTP, as OpenAI's Chat Completions. See docs/ARCHITECTURE.md § LLM interface.
package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/fonoster/answr/nlu"
	"github.com/fonoster/answr/notes"
	"github.com/fonoster/answr/session"
	"github.com/fonoster/answr/spec"
)

// maxBody is how many bytes a request can have.
const maxBody = 1 << 20

// Agent is an agent and the name that clients use for it, as `model`.
type Agent struct {
	Name  string
	Agent *session.Agent
}

// Options are the same for every agent.
type Options struct {
	Now  func() time.Time // the day of each call and `created`. nil is time.Now
	Seed int64            // of every session
	Log  *slog.Logger     // nil logs nothing
}

// Engine is an http.Handler with POST /v1/chat/completions and GET /v1/models.
type Engine struct {
	Options
	agents  []Agent
	started time.Time
	mux     *http.ServeMux

	turns sync.RWMutex // held for reading by every turn, so that Reset can wait for them
	mu    sync.Mutex   // for the two maps
	calls map[string]*call
	// ignored has the fields that were already logged.
	ignored map[ignoredField]bool
}

type ignoredField struct{ agent, field string }

// call is one session. The state is only for whoever has the turn.
type call struct {
	turn    chan struct{} // holds one value during a turn. Unlike a mutex, it is first come, first served
	agent   string
	session *session.Session // nil until the call starts
	count   int              // of answers
	last    *answer          // nil when the first turn failed
	warned  bool             // that the app says other words
}

// answer is what a turn gave, and the messages it was for.
type answer struct {
	id       string
	created  int64
	model    string
	says     []string
	proof    string // the words that show it was heard
	status   session.Status
	messages []message
}

// New serves the agents. Two with one name, or one with none, is an error.
func New(agents []Agent, o Options) (*Engine, error) {
	names := map[string]bool{}
	for _, a := range agents {
		switch {
		case a.Name == "":
			return nil, errors.New("an agent has no name")
		case names[a.Name]:
			return nil, fmt.Errorf("two agents have the name %q", a.Name)
		}
		names[a.Name] = true
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	e := &Engine{
		Options: o, agents: slices.Clone(agents), started: o.Now(), mux: http.NewServeMux(),
		calls: map[string]*call{}, ignored: map[ignoredField]bool{},
	}
	e.mux.HandleFunc("POST /v1/chat/completions", e.chat)
	e.mux.HandleFunc("GET /v1/models", e.models)
	return e, nil
}

func (e *Engine) ServeHTTP(w http.ResponseWriter, r *http.Request) { e.mux.ServeHTTP(w, r) }

// Reset forgets every session, once the turns that are running end.
func (e *Engine) Reset() {
	e.turns.Lock()
	defer e.turns.Unlock()
	clear(e.calls)
}

func (e *Engine) models(w http.ResponseWriter, _ *http.Request) {
	list := modelList{Object: "list", Data: []model{}}
	for _, a := range e.agents {
		list.Data = append(list.Data, model{a.Name, "model", e.started.Unix(), "answr"})
	}
	writeJSON(w, http.StatusOK, list)
}

func (e *Engine) chat(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		writeFailure(w, badRequest("the body can't be read, or has more than 1 MiB"))
		return
	}
	req, failed := parse(r.Header, body)
	if failed != nil {
		writeFailure(w, failed)
		return
	}
	i := slices.IndexFunc(e.agents, func(a Agent) bool { return a.Name == req.model })
	if i < 0 {
		names := make([]string, len(e.agents))
		for i, a := range e.agents {
			names[i] = a.Name
		}
		writeFailure(w, &failure{http.StatusNotFound, "model_not_found", "model",
			"no agent has that name. There are: " + strings.Join(names, ", ")})
		return
	}
	e.logIgnored(req)
	// A client that leaves must not stop a sentence halfway. It will ask again, and gets this answer.
	a, failed := e.answer(context.WithoutCancel(r.Context()), e.agents[i], req)
	switch {
	case failed != nil:
		writeFailure(w, failed)
	case req.stream:
		writeStream(w, a, req.includeUsage)
	default:
		writeJSON(w, http.StatusOK, completionOf(a))
	}
}

func (e *Engine) logIgnored(req *request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, field := range req.ignored {
		if key := (ignoredField{req.model, field}); !e.ignored[key] {
			e.ignored[key] = true
			e.Log.Info("ignoring a field that means nothing to Answr", "agent", req.model, "field", field)
		}
	}
}

func (e *Engine) callOf(id string) *call {
	e.mu.Lock()
	defer e.mu.Unlock()
	c, ok := e.calls[id]
	if !ok {
		c = &call{turn: make(chan struct{}, 1)}
		e.calls[id] = c
	}
	return c
}

// answer runs a turn, or gives the last answer again when the caller said nothing new.
func (e *Engine) answer(ctx context.Context, a Agent, req *request) (*answer, *failure) {
	e.turns.RLock()
	defer e.turns.RUnlock()
	c := e.callOf(req.session)
	c.turn <- struct{}{}
	defer func() { <-c.turn }()

	sentence, said := req.sentence()
	if c.session != nil {
		switch {
		case c.agent != a.Name:
			return nil, invalid("other_model", "model", "this session started with another agent")
		case c.last != nil && slices.Equal(c.last.messages, req.messages):
			e.Log.Info("the same messages again: nothing was heard, and the last answer was sent again", "session", req.session)
			return c.last, nil
		case c.last != nil && !said:
			return c.last, nil
		}
	}

	s := c.session
	var reply session.Reply
	if s == nil {
		now := e.Now()
		date, err := a.Agent.Today(now)
		if err == nil {
			s, reply, err = a.Agent.Start(ctx, session.Options{ID: req.session, Date: date, Seed: e.Seed})
		}
		if err != nil {
			return nil, e.failed(req, err)
		}
	}
	unheard := said && e.isUnheard(c, req)
	if s.Status() == session.Ended || s.Status() == session.Handoff {
		if unheard { // or the caller would get no goodbye, and the client wouldn't know that the call is over
			return c.last, nil
		}
		return nil, invalid("session_ended", "", "the call of this session is over")
	}
	if said || c.session != nil {
		var err error
		reply, err = s.Hear(ctx, notes.Words{Text: sentence, Final: true, Unheard: unheard})
		if err != nil {
			// A new call that heard nothing never started. One that failed may have sent a booking, so it stays.
			if s.Status() == session.Failed {
				c.agent, c.session = a.Name, s
			}
			return nil, e.failed(req, err)
		}
	}
	c.agent, c.session = a.Name, s
	c.count++
	c.last = &answer{
		id: fmt.Sprintf("chatcmpl-%s-%d", req.session, c.count), created: e.Now().Unix(), model: a.Name,
		says: says(reply.Steps), proof: proof(reply), status: s.Status(), messages: req.messages,
	}
	return c.last, nil
}

// isUnheard says that the caller spoke again before the last answer reached them. The request then has the sentence that was
// answered and, after it, none of the words of the answer.
func (e *Engine) isUnheard(c *call, req *request) bool {
	if c.last == nil {
		return false
	}
	sentence, said := (&request{messages: c.last.messages}).sentence()
	if !said {
		return false
	}
	// The last message is the new sentence, which can have the same words. The history can be cut at the start.
	earlier := req.messages[:len(req.messages)-1]
	i := len(earlier) - 1
	for i >= 0 && earlier[i] != (message{user, sentence}) {
		i--
	}
	if i < 0 {
		return false // the app only sends the last sentence
	}
	var spoken []string
	for _, m := range earlier[i:] {
		if m.role == assistant {
			spoken = append(spoken, m.text)
		}
	}
	text := strings.Join(spoken, " ")
	if hasWordsOf(text, c.last.proof) {
		return false
	}
	if len(words(text)) > 0 && !c.warned {
		c.warned = true
		e.Log.Warn("the assistant messages have none of the words of the last answer, so it doesn't count as heard: "+
			"an app has to send back what it said", "session", req.session)
	}
	return true
}

// hasWordsOf says that a text has enough of an answer to show that it was said: its first two words in a row, or any three.
// Of an answer with fewer than three, it needs all.
func hasWordsOf(text, answer string) bool {
	said, want := words(text), words(answer)
	has := func(part []string) bool {
		for i := range said {
			if len(said)-i >= len(part) && slices.Equal(said[i:i+len(part)], part) {
				return true
			}
		}
		return false
	}
	if len(want) < 3 {
		return len(want) == 0 || has(want)
	}
	for i := range len(want) - 2 {
		if has(want[i : i+3]) {
			return true
		}
	}
	return has(want[:2])
}

// words leaves out case and punctuation.
func words(text string) []string {
	text = strings.NewReplacer("'", "", "’", "").Replace(strings.ToLower(text))
	return strings.FieldsFunc(text, func(r rune) bool { return !unicode.In(r, unicode.L, unicode.M, unicode.N) })
}

// failed logs why a turn failed, without what the caller said: an error of nlu can quote it, so only its kind is logged.
func (e *Engine) failed(req *request, err error) *failure {
	if errors.Is(err, session.ErrReading) {
		kind := session.ErrReading
		for _, cause := range []error{nlu.ErrModel, context.DeadlineExceeded} {
			if errors.Is(err, cause) {
				kind = fmt.Errorf("%w: %w", kind, cause)
			}
		}
		err = kind
	}
	e.Log.Error("a turn failed", "agent", req.model, "session", req.session, "reason", err)
	return &failure{http.StatusInternalServerError, "engine_error", "", "the turn failed"}
}

// proof is what shows that a reply was heard: all of it but the line of a retry, as in "One moment, please.", which an app can
// say by itself while it waits.
func proof(r session.Reply) string {
	return strings.Join(says(slices.DeleteFunc(slices.Clone(r.Steps), isRetry)), " ")
}

// isRetry says that a call failed and was sent again.
func isRetry(s session.Step) bool {
	result, ok := s.Event.(spec.ToolResult)
	return ok && slices.ContainsFunc(s.Effects, func(e spec.Effect) bool {
		call, ok := e.(spec.Call)
		return ok && call.Call == result.Call
	})
}

func says(steps []session.Step) []string {
	var out []string
	for _, step := range steps {
		for _, effect := range step.Effects {
			if say, ok := effect.(spec.Say); ok {
				out = append(out, say.Text)
			}
		}
	}
	return out
}
