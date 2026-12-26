// Package engine serves agents over HTTP, as OpenAI's Chat Completions. See docs/ARCHITECTURE.md § LLM interface.
package engine

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fonoster/answr/nlu"
	"github.com/fonoster/answr/notes"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/secret"
	"github.com/fonoster/answr/record"
	"github.com/fonoster/answr/session"
	"github.com/fonoster/answr/spec"
)

const (
	maxBody     = 1 << 20 // bytes of a request
	maxSentence = 2000    // characters. Reading one takes time that grows with the square of its length

	maxIgnored     = 100 // names of fields that are logged for each agent
	maxIgnoredName = 80  // characters
)

// Agent is an agent and the name that clients use for it, as `model`.
type Agent struct {
	Name  string
	Agent *session.Agent
	// Speech is for GET /v1/realtime. nil refuses calls over audio.
	Speech *Speech
	Bundle *spec.Bundle // what the agent was made from. Only for Options.Record
}

// Options are the same for every agent.
type Options struct {
	Now  func() time.Time // the day of each call and `created`. nil is time.Now
	Seed int64            // of every session. 0 gives each its own, so that calls differ
	Log  *slog.Logger     // nil logs nothing
	// CallID gives the id that a new session sends to its tools, from the key of its session. nil uses the key itself.
	CallID func(key string) string
	Key    secret.Value // what clients must send. The zero Value asks for none
	// Record gets the record of each call when it is over, and of one that nobody came back to when it is forgotten. It must
	// not wait. nil keeps no records.
	Record func(record.VCon)
}

// Engine is an http.Handler with POST /v1/chat/completions, GET /v1/models and GET /v1/realtime.
type Engine struct {
	Options
	agents  []Agent
	started time.Time
	mux     *http.ServeMux

	turns sync.RWMutex // held for reading by every turn, so that Reset can wait for them
	mu    sync.Mutex   // for the two below
	calls calls
	// ignored has the fields that were already logged, by agent.
	ignored map[string]map[string]bool
	// realtimes are the calls over audio, also under mu.
	realtimes map[*realtime]bool
}

// answer is what a turn gave, and what it was for.
type answer struct {
	id       string
	created  int64
	model    string
	says     []string
	proof    string // the words that show it was heard
	status   session.Status
	request  [sha256.Size]byte // the digest of its messages
	sentence string
	said     bool // there was a sentence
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
		case o.Record != nil && a.Bundle == nil:
			return nil, fmt.Errorf("the agent %q has no bundle for its records", a.Name)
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
		calls: calls{byID: map[string]*call{}}, ignored: map[string]map[string]bool{}, realtimes: map[*realtime]bool{},
	}
	e.calls.forgets = e.keep
	e.mux.HandleFunc("POST /v1/chat/completions", e.chat)
	e.mux.HandleFunc("GET /v1/models", e.models)
	e.mux.HandleFunc("GET /v1/realtime", e.realtime)
	return e, nil
}

func (e *Engine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !e.allows(r.Header.Get("Authorization")) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeFailure(w, &failure{http.StatusUnauthorized, "invalid_api_key", "",
			"the key is missing or wrong. Send it as Authorization: Bearer <key>"})
		return
	}
	e.mux.ServeHTTP(w, r)
}

// allows compares digests, so that the time it takes doesn't show the length of the key either.
func (e *Engine) allows(authorization string) bool {
	key := e.Key.Reveal()
	if key == "" {
		return true
	}
	scheme, sent, _ := strings.Cut(authorization, " ")
	want, got := sha256.Sum256([]byte(key)), sha256.Sum256([]byte(sent))
	return strings.EqualFold(scheme, "Bearer") && subtle.ConstantTimeCompare(want[:], got[:]) == 1
}

// Reset forgets every session, without a record, once the turns that are running end. It hangs up the calls over audio.
func (e *Engine) Reset() {
	e.HangUp(context.Background())
	e.turns.Lock()
	defer e.turns.Unlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	e.calls.clear()
}

// Close gives the records of the calls that are still open, after the last request and HangUp. A call with a turn that runs has
// none, since the turn is using it.
func (e *Engine) Close() {
	if e.Record == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for idle := e.calls.open.Front(); idle != nil; idle = idle.Next() {
		e.keep(idle.Value.(*call))
	}
	lost := func(id string) { e.Log.Error("a call has no record: its turn didn't end in time", "session", id) }
	for id, c := range e.calls.byID {
		if c.idle == nil {
			lost(id)
		}
	}
	for c := range e.realtimes {
		lost(c.id)
	}
}

// newRecord starts the record of a call. It is nil when none is kept.
func (e *Engine) newRecord(a Agent, id string) *record.Call {
	if e.Record == nil {
		return nil
	}
	return record.New(record.Options{Session: id, Agent: a.Name, Bundle: a.Bundle, Now: e.Now})
}

// watch is what a session tells a record, which may be nil.
func watch(r *record.Call) func(session.Step) {
	if r == nil {
		return nil
	}
	return r.Watch
}

// keep gives the record of a call away, once.
func (e *Engine) keep(c *call) {
	if c.record != nil {
		e.Record(c.record.VCon(c.session))
		c.record = nil
	}
}

// Calls counts the calls that aren't over, and those with a turn that is running.
func (e *Engine) Calls() (open, running int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.calls.count(e.Now())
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
	names := make([]string, len(e.agents))
	for i, a := range e.agents {
		names[i] = a.Name
	}
	there := "There are: " + strings.Join(names, ", ")
	req, failed := parse(r.Header, body, there)
	if failed != nil {
		writeFailure(w, failed)
		return
	}
	i := slices.Index(names, req.model)
	if i < 0 {
		writeFailure(w, &failure{http.StatusNotFound, "model_not_found", "model", "no agent has that name. " + there})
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
	logged := e.ignored[req.model]
	if logged == nil {
		logged = map[string]bool{}
		e.ignored[req.model] = logged
	}
	for _, field := range req.ignored {
		if utf8.RuneCountInString(field) > maxIgnoredName {
			field = string([]rune(field)[:maxIgnoredName])
		}
		switch {
		case len(logged) > maxIgnored:
			return
		case logged[field]:
			continue
		case len(logged) == maxIgnored:
			e.Log.Info("ignoring more fields that mean nothing to Answr. Their names are not logged", "agent", req.model)
		default:
			e.Log.Info("ignoring a field that means nothing to Answr", "agent", req.model, "field", field)
		}
		logged[field] = true
	}
}

func (e *Engine) enter(id string) *call {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.calls.enter(id, e.Now())
}

func (e *Engine) leave(c *call) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.calls.leave(c, e.Now())
}

// answer runs a turn, or gives the last answer again when the caller said nothing new.
func (e *Engine) answer(ctx context.Context, a Agent, req *request) (*answer, *failure) {
	e.turns.RLock()
	defer e.turns.RUnlock()
	c := e.enter(req.session)
	if c == nil {
		return nil, &failure{http.StatusServiceUnavailable, "too_many_sessions", "", "there are too many open calls to start another one"}
	}
	defer e.leave(c)
	c.turn <- struct{}{}
	defer func() { <-c.turn }()

	sentence, said := req.sentence()
	digest := req.digest()
	if c.session != nil {
		switch {
		case c.agent != a.Name:
			return nil, invalid("other_model", "model", "this session started with another agent")
		case c.last != nil && c.last.request == digest:
			e.Log.Info("the same messages again: nothing was heard, and the last answer was sent again", "session", req.session)
			return c.last, nil
		case c.last != nil && !said:
			return c.last, nil
		}
	}

	unheard := said && e.isUnheard(c, req)
	if c.isOver() {
		if unheard { // or the caller would get no goodbye, and the client wouldn't know that the call is over
			return c.last, nil
		}
		return nil, invalid("session_ended", "", "the call of this session is over")
	}
	if said && utf8.RuneCountInString(sentence) > maxSentence {
		return nil, badField("messages", fmt.Sprintf("must end with a sentence of at most %d characters", maxSentence))
	}

	s, rec := c.session, c.record
	var reply session.Reply
	if s == nil {
		id := req.session
		if e.CallID != nil {
			id = e.CallID(id)
		}
		now := e.Now()
		date, err := a.Agent.Today(now)
		if err == nil {
			rec = e.newRecord(a, id)
			s, reply, err = a.Agent.Start(ctx, session.Options{ID: id, Date: date, Seed: e.seed(), Watch: watch(rec)})
		}
		if err != nil {
			return nil, e.failed(req, err)
		}
	}
	if greeting := reply.Text(); said && greeting != "" && !slices.Contains(req.messages, message{assistant, greeting}) {
		// This answer has the reply to the caller and not the greeting, so nobody ever hears it.
		s.Interrupted("")
		if rec != nil {
			rec.Interrupted("")
		}
	}
	if said || c.session != nil {
		var err error
		reply, err = s.Hear(ctx, notes.Words{Text: sentence, Final: true, Unheard: unheard})
		e.logFailures(req.model, req.session, reply.Steps)
		if err != nil {
			// A new call that heard nothing never started. One that failed may have sent a booking, so it stays.
			if s.Status() == session.Failed {
				c.agent, c.session, c.record = a.Name, s, rec
				e.keep(c)
			}
			return nil, e.failed(req, err)
		}
	}
	if c.session == nil && req.sentences() > 1 {
		e.Log.Warn("a new session with an earlier conversation: it starts from the beginning", "agent", a.Name, "session", req.session)
	}
	c.agent, c.session, c.record = a.Name, s, rec
	if c.isOver() {
		e.keep(c)
	}
	c.count++
	c.last = &answer{
		id: fmt.Sprintf("chatcmpl-%s-%d", req.session, c.count), created: e.Now().Unix(), model: a.Name,
		says: says(reply.Steps), proof: proof(reply), status: s.Status(),
		request: digest, sentence: sentence, said: said,
	}
	return c.last, nil
}

// isUnheard says that the caller spoke again before the last answer reached them. The request then has the sentence that was
// answered and, after it, none of the words of the answer.
func (e *Engine) isUnheard(c *call, req *request) bool {
	if c.last == nil || !c.last.said {
		return false
	}
	// The last message is the new sentence, which can have the same words. The history can be cut at the start.
	earlier := req.messages[:len(req.messages)-1]
	i := len(earlier) - 1
	for i >= 0 && earlier[i] != (message{user, c.last.sentence}) {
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

// brokeItsWord says that a tool answered, and that the state machine took it for an error. A tool of the client is only
// checked there.
func brokeItsWord(step session.Step) bool {
	return step.Err == nil && len(step.Moves) > 0 && step.Moves[0].Handler == "tool_error"
}

// logFailures logs why each tool and each live turn failed. It never logs what a tool answered.
func (e *Engine) logFailures(agent, id string, steps []session.Step) {
	for _, step := range steps {
		if result, ok := step.Event.(spec.ToolResult); ok && brokeItsWord(step) {
			reason := "its outcome or its fields aren't what the agent declares"
			if result.Outcome == spec.OutcomeError {
				reason = "it says so"
			}
			e.Log.Warn("a tool failed", "agent", agent, "session", id, "call", result.Call, "reason", reason)
		}
		if step.Err == nil {
			continue
		}
		switch event := step.Event.(type) {
		case spec.ToolResult:
			e.Log.Warn("a tool failed", "agent", agent, "session", id, "call", event.Call, "reason", step.Err)
		case spec.LiveDone:
			// The text of the error can repeat the caller.
			why, ok := errors.AsType[*providers.Error](step.Err)
			if !ok {
				why = &providers.Error{}
			}
			e.Log.Warn("the live LLM failed", "agent", agent, "session", id,
				"provider", why.Provider, "kind", why.Kind, "status", why.Status, "request", why.RequestID)
		}
	}
}

// failed logs why a turn failed.
func (e *Engine) failed(req *request, err error) *failure {
	e.Log.Error("a turn failed", "agent", req.model, "session", req.session, "reason", reason(err))
	return &failure{http.StatusInternalServerError, "engine_error", "", "the turn failed"}
}

func (e *Engine) seed() int64 {
	if e.Seed != 0 {
		return e.Seed
	}
	return rand.Int64()
}

// reason is an error without what the caller said: one of nlu or of a provider can quote it, so only its kind is left.
func reason(err error) error {
	if errors.Is(err, session.ErrReading) {
		kind := session.ErrReading
		for _, cause := range []error{nlu.ErrModel, context.DeadlineExceeded} {
			if errors.Is(err, cause) {
				kind = fmt.Errorf("%w: %w", kind, cause)
			}
		}
		return kind
	}
	if failed, ok := errors.AsType[*providers.Error](err); ok {
		safe := *failed
		safe.Message = ""
		return &safe
	}
	return err
}

// proof is what shows that a reply was heard: all of it but the line of a retry, as in "One moment, please.", which an app can
// say by itself while it waits.
func proof(r session.Reply) string {
	return strings.Join(says(slices.DeleteFunc(slices.Clone(r.Steps), session.Step.IsRetry)), " ")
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
