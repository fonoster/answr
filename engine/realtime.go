package engine

import (
	"context"
	"crypto/rand"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/fonoster/answr/internal/limit"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/record"
	"github.com/fonoster/answr/session"
	"github.com/fonoster/answr/spec"
	"github.com/fonoster/answr/speech"
)

const (
	maxRealtimes = 1000 // calls over audio at once
	maxRealtime  = time.Hour
	clientTool   = 30 * time.Second // for the client to give a result
	writeLimit   = 10 * time.Second // for the client to take an event
	pingEvery    = 20 * time.Second
	defaultRate  = 24000
)

// Speech is how an agent hears and speaks.
type Speech struct {
	STT   providers.STT
	Model string       // of the recognizer
	Voice speech.Voice // its Rate comes from the client, and its Language from the agent
}

// realtime is one call over GET /v1/realtime.
type realtime struct {
	engine *Engine
	agent  Agent
	id     string // for the client
	tag    string // of its tool calls
	conn   *websocket.Conn
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}

	// These are only for the goroutine that reads.
	in, out audioFormat
	context spec.Values
	call    *speech.Call // nil until the first audio or response.create
	asked   bool         // the client sent a response.create, so the agent has the word
	session *session.Session
	record  *record.Call // nil when none is kept
	typed   []string     // what waits for a response.create
	told    string       // session.instructions
	systems []string     // the messages of the system

	mu       sync.Mutex // for what follows
	events   int
	items    int
	lastItem string
	outputs  map[string]chan string // of the tools that run, by the id that the client got
	tools    map[string]bool        // that the client can run
	noTools  bool                   // tool_choice is none

	// These are only for the loop of the call.
	userItem string
	turn     speech.Turn
	sentence int    // the last one with a transcript event, -1 for none
	said     string // the sentences sent so far
	recorded bool   // all of them
	answered bool   // the response of turn is over
}

type event = map[string]any

func (e *Engine) realtime(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("model")
	i := slices.IndexFunc(e.agents, func(a Agent) bool { return a.Name == name })
	switch {
	case r.Header.Get(sessionHeader) != "":
		writeFailure(w, invalid("unsupported_parameter", sessionHeader, "a connection is one call, and it gets its own id"))
		return
	case i < 0:
		writeFailure(w, &failure{http.StatusNotFound, "model_not_found", "model", "write the name of an agent as ?model="})
		return
	case e.agents[i].Speech == nil:
		writeFailure(w, unavailable("model", "this agent has no speech to speech on this server: it needs a recognizer and a voice"))
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), maxRealtime)
	defer cancel()
	tag := strings.ToLower(rand.Text())
	c := &realtime{
		engine: e, agent: e.agents[i], id: "rt-" + tag, tag: tag, ctx: ctx, cancel: cancel, done: make(chan struct{}),
		in: audioFormat{formatPCM, defaultRate}, out: audioFormat{formatPCM, defaultRate}, outputs: map[string]chan string{},
	}
	defer close(c.done)
	if !e.add(c) {
		writeFailure(w, &failure{http.StatusServiceUnavailable, "too_many_sessions", "", "there are too many open calls to start another one"})
		return
	}
	defer e.drop(c)

	var err error
	if c.conn, err = websocket.Accept(w, r, nil); err != nil {
		return // it answered already
	}
	defer c.conn.CloseNow()
	c.conn.SetReadLimit(maxBody)
	c.send("session.created", event{"session": c.describe()})
	go c.ping()
	c.read()
	c.cancel()
	if c.call != nil {
		c.call.Wait() // a booking that went out still gets its answer
		if c.record != nil {
			e.Record(c.record.VCon(c.session))
		}
	}
}

func (e *Engine) add(c *realtime) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.realtimes) >= maxRealtimes {
		return false
	}
	e.realtimes[c] = true
	return true
}

func (e *Engine) drop(c *realtime) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.realtimes, c)
}

// HangUp ends every call over audio, and waits for the turns that run until ctx is done. It gives how many calls it ended, and
// in how many a turn still runs.
func (e *Engine) HangUp(ctx context.Context) (ended, running int) {
	e.mu.Lock()
	var all []*realtime
	for c := range e.realtimes {
		all = append(all, c)
	}
	e.mu.Unlock()
	for _, c := range all {
		c.cancel()
	}
	for _, c := range all {
		select {
		case <-c.done:
			continue
		default:
		}
		select {
		case <-c.done:
		case <-ctx.Done():
			running++
		}
	}
	return len(all), running
}

// ping finds a client that is gone without a word.
func (c *realtime) ping() {
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-time.After(pingEvery):
		}
		ctx, cancel := context.WithTimeout(c.ctx, writeLimit)
		err := c.conn.Ping(ctx)
		cancel()
		if err != nil {
			c.cancel()
			return
		}
	}
}

func (c *realtime) send(kind string, e event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events++
	e["type"], e["event_id"] = kind, "event_"+strconv.Itoa(c.events)
	data, err := json.Marshal(e, json.Deterministic(true))
	if err == nil {
		ctx, cancel := context.WithTimeout(c.ctx, writeLimit)
		defer cancel()
		err = c.conn.Write(ctx, websocket.MessageText, data)
	}
	if err != nil {
		c.cancel() // the client left
	}
}

func (c *realtime) fail(f *failure, eventID string) {
	e := event{"type": "invalid_request_error", "code": f.code, "message": f.message, "param": nil, "event_id": nil}
	if f.status >= http.StatusInternalServerError {
		e["type"] = "server_error"
	}
	if f.param != "" {
		e["param"] = f.param
	}
	if eventID != "" {
		e["event_id"] = eventID
	}
	c.send("error", event{"error": e})
}

func (c *realtime) read() {
	for {
		_, data, err := c.conn.Read(c.ctx)
		if err != nil {
			return
		}
		var head clientEvent
		if json.Unmarshal(data, &head) != nil {
			c.fail(badRequest("an event must be a JSON object with a type"), "")
			continue
		}
		if f := c.handle(head.Type, data); f != nil {
			c.fail(f, head.EventID)
		}
	}
}

// clientEvent is what every event of the client has, and all that some have.
type clientEvent struct {
	Type       string `json:"type"`
	EventID    string `json:"event_id"`
	ResponseID string `json:"response_id"` // of response.cancel. Only one can be active
}

type sessionUpdate struct {
	Type    string `json:"type"`
	EventID string `json:"event_id"`
	Session struct {
		Type         string         `json:"type"`
		Model        string         `json:"model"`
		Modalities   []string       `json:"output_modalities"`
		Instructions *string        `json:"instructions"`
		Tools        jsontext.Value `json:"tools"`
		ToolChoice   jsontext.Value `json:"tool_choice"`
		Audio        struct {
			Input  audioSide `json:"input"`
			Output audioSide `json:"output"`
		} `json:"audio"`
		Answr struct {
			Context spec.Values `json:"context"`
		} `json:"answr"`
	} `json:"session"`
}

type audioSide struct {
	Format *audioFormat `json:"format"`
}

type responseCreate struct {
	Type     string `json:"type"`
	EventID  string `json:"event_id"`
	Response struct {
		Modalities   []string       `json:"output_modalities"`
		Conversation jsontext.Value `json:"conversation"`
		Input        jsontext.Value `json:"input"`
	} `json:"response"`
}

type audioAppend struct {
	Type    string `json:"type"`
	EventID string `json:"event_id"`
	Audio   []byte `json:"audio"`
}

type itemCreate struct {
	Type    string `json:"type"`
	EventID string `json:"event_id"`
	// OpenAI's clients send these three. An item always goes at the end.
	After string `json:"previous_item_id"`
	Item  struct {
		Object  string `json:"object"`
		Status  string `json:"status"`
		ID      string `json:"id"`
		Type    string `json:"type"`
		Role    string `json:"role"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		CallID string `json:"call_id"`
		Output string `json:"output"`
	} `json:"item"`
}

type itemTruncate struct {
	Type         string `json:"type"`
	EventID      string `json:"event_id"`
	ItemID       string `json:"item_id"`
	ContentIndex int    `json:"content_index"`
	AudioEndMs   int64  `json:"audio_end_ms"`
}

// handle does what an event of the client asks for.
func (c *realtime) handle(kind string, data []byte) *failure {
	var plain clientEvent
	switch kind {
	case "session.update":
		if f := c.ignore(data, "session", settings); f != nil {
			return f
		}
		return readLoosely(data, c.update)
	case "input_audio_buffer.append":
		return read(data, c.append)
	case "conversation.item.create":
		return read(data, c.create)
	case "conversation.item.truncate":
		return read(data, c.truncate)
	case "response.create":
		if f := c.ignore(data, "response", []string{"response.output_modalities", "response.conversation", "response.input"}); f != nil {
			return f
		}
		return readLoosely(data, c.respond)
	case "input_audio_buffer.commit", "response.cancel":
		if f := decodeEvent(data, &plain); f != nil {
			return f
		}
	case "input_audio_buffer.clear":
		return invalid("nothing_to_clear", "type", "the recognizer gets the audio at once, so there is none to clear")
	default:
		return invalid("unsupported_event", "type", "Answr doesn't know this event")
	}
	switch {
	case kind == "response.cancel" && c.call == nil:
		return invalid("response_cancel_not_active", "type", "the agent isn't saying anything")
	case kind == "response.cancel":
		c.call.Stop()
	case c.call == nil:
		return invalid("input_audio_buffer_commit_empty", "type", "there is no audio yet")
	default:
		c.call.Finalize() // when it fails the recognizer has stopped, and the call says so
	}
	return nil
}

// respond greets the caller, or answers what was typed. To what was spoken the agent answers by itself.
func (c *realtime) respond(e responseCreate) *failure {
	if f := onlyAudio("response", e.Response.Modalities); f != nil {
		return f
	}
	if r := e.Response; len(r.Input) > 0 || string(r.Conversation) == `"none"` {
		return invalid("unsupported_parameter", "response", "a response is always the next one of this call, without an input of its own")
	}
	if !c.start() {
		return nil
	}
	c.asked = true
	if len(c.typed) == 0 {
		c.call.Greet()
		return nil
	}
	c.call.Type(strings.Join(c.typed, " "))
	c.typed = nil
	return nil
}

func onlyAudio(where string, modalities []string) *failure {
	if len(modalities) > 0 && !slices.Equal(modalities, []string{"audio"}) {
		return invalid("unsupported_parameter", where+".output_modalities", `it must be ["audio"], which has the text too`)
	}
	return nil
}

// settings are what session.update can set. A client can send any other of OpenAI's, which means nothing here: the agent already
// has its voice, its recognizer and its way to take turns.
var settings = []string{
	"session.type", "session.model", "session.output_modalities", "session.instructions", "session.tools", "session.tool_choice",
	"session.audio.input.format", "session.audio.output.format", "session.answr.context",
}

// ignore logs the settings of an event that aren't known.
func (c *realtime) ignore(data []byte, name string, known []string) *failure {
	var e map[string]any
	if json.Unmarshal(data, &e) != nil {
		return badRequest("the event isn't valid JSON")
	}
	var ignored []string
	var walk func(string, any)
	walk = func(at string, v any) {
		inside, isObject := v.(map[string]any)
		switch {
		case v == nil || slices.Contains(known, at):
		case isObject && slices.ContainsFunc(known, func(k string) bool { return strings.HasPrefix(k, at+".") }):
			for name, v := range inside {
				walk(at+"."+name, v)
			}
		default:
			ignored = append(ignored, at)
		}
	}
	walk(name, e[name])
	slices.Sort(ignored)
	c.engine.logIgnored(c.agent.Name, ignored)
	return nil
}

func readLoosely[E any](data []byte, do func(E) *failure) *failure {
	var e E
	if f := decode(data, &e); f != nil {
		return f
	}
	return do(e)
}

func read[E any](data []byte, do func(E) *failure) *failure {
	var e E
	if f := decodeEvent(data, &e); f != nil {
		return f
	}
	return do(e)
}

// decodeEvent refuses the fields that Answr doesn't know. Its errors never repeat a value.
func decodeEvent(data []byte, into any) *failure {
	return decode(data, into, json.RejectUnknownMembers(true))
}

func decode(data []byte, into any, o ...json.Options) *failure {
	err := json.Unmarshal(data, into, o...)
	if err == nil {
		return nil
	}
	place, ok := errors.AsType[*json.SemanticError](err)
	if !ok {
		return badRequest("the event isn't valid JSON")
	}
	name := limit.Short(strings.ReplaceAll(strings.TrimPrefix(string(place.JSONPointer), "/"), "/", "."))
	if errors.Is(err, json.ErrUnknownName) {
		return invalid("unsupported_parameter", name, "Answr doesn't support "+name)
	}
	return badField(name, "has the wrong type")
}

func (c *realtime) update(e sessionUpdate) *failure {
	s := e.Session
	if s.Type != "" && s.Type != "realtime" {
		return badField("session.type", "must be realtime")
	}
	if s.Model != "" && s.Model != c.agent.Name {
		return invalid("unsupported_parameter", "session.model", "it must be the agent in ?model=, which can't change")
	}
	tools, ok := offered(s.Tools)
	if !ok {
		return badField("session.tools", "must be a list of tools")
	}
	if choice := string(s.ToolChoice); !slices.Contains([]string{"", "null", `"auto"`, `"none"`}, choice) {
		return invalid("unsupported_parameter", "session.tool_choice", "the agent decides when it needs a tool, so none can be required")
	}
	if f := onlyAudio("session", s.Modalities); f != nil {
		return f
	}
	in, out := c.in, c.out
	for _, side := range []struct {
		name string
		sent *audioFormat
		is   *audioFormat
	}{{"input", s.Audio.Input.Format, &in}, {"output", s.Audio.Output.Format, &out}} {
		if side.sent == nil {
			continue
		}
		f := *side.sent
		switch {
		case f.Type == formatPCM && f.Rate == 0:
			f.Rate = defaultRate
		case f.Type == formatPCM && slices.Contains([]int{8000, 16000, 24000, 48000}, f.Rate):
		case (f.Type == formatPCMU || f.Type == formatPCMA) && (f.Rate == 0 || f.Rate == 8000):
			f.Rate = 8000
		default:
			return badField("session.audio."+side.name+".format", "must be audio/pcm at 8000, 16000, 24000 or 48000, audio/pcmu or audio/pcma")
		}
		*side.is = f
	}
	if c.call != nil && (in != c.in || out != c.out || s.Answr.Context != nil) {
		return invalid("session_started", "session", "the audio formats and the context can only change before the call starts")
	}
	if c.call == nil { // later, the call reads them
		c.in, c.out = in, out
		if s.Answr.Context != nil {
			c.context = s.Answr.Context
		}
	}
	c.mu.Lock()
	if choice := string(s.ToolChoice); choice != "" {
		c.noTools = choice == `"none"`
	}
	if len(s.Tools) > 0 {
		c.tools = tools
	}
	c.mu.Unlock()
	if s.Instructions != nil {
		c.told = *s.Instructions
		c.tell()
	}
	c.send("session.updated", event{"session": c.describe()})
	return nil
}

// tell gives the live LLM the instructions and the messages of the system.
func (c *realtime) tell() {
	text := strings.TrimSpace(strings.Join(append([]string{c.told}, c.systems...), "\n\n"))
	if text != "" && !c.agent.Agent.HasLive() {
		c.engine.logIgnored(c.agent.Name, []string{noLive})
	}
	if c.session != nil {
		c.session.SetContext(text)
	}
}

func (c *realtime) describe() event {
	return event{
		"id": c.id, "object": "realtime.session", "type": "realtime", "model": c.agent.Name, "output_modalities": []string{"audio"},
		"instructions": c.told,
		"audio":        event{"input": event{"format": c.in}, "output": event{"format": c.out}},
	}
}

func (c *realtime) append(e audioAppend) *failure {
	if c.in.Type == formatPCM && len(e.Audio)%2 != 0 {
		return badField("audio", "must have whole samples of 2 bytes")
	}
	if c.start() {
		c.call.Write(c.in.decode(e.Audio)) // when it fails the recognizer has stopped, and the call says so
	}
	return nil
}

func (c *realtime) truncate(e itemTruncate) *failure {
	number, ok := strings.CutPrefix(e.ItemID, replyItem)
	reply, err := strconv.Atoi(number)
	if c.call == nil || !ok || err != nil || e.ContentIndex != 0 || e.AudioEndMs < 0 {
		return badField("item_id", "must name something the agent said, with content_index 0 and an audio_end_ms of 0 or more")
	}
	c.call.Played(reply, e.AudioEndMs)
	c.send("conversation.item.truncated", event{"item_id": e.ItemID, "content_index": 0, "audio_end_ms": e.AudioEndMs})
	return nil
}

// create takes what the client typed, what the live LLM should know, or the result of a tool.
func (c *realtime) create(e itemCreate) *failure {
	item := e.Item
	switch item.Type {
	case "message":
		if item.Role == "system" {
			return c.system(e)
		}
		if !c.asked { // a client that brings an earlier conversation does it now, and a yes in it isn't for this call
			return invalid("history_not_supported", "item", "the call begins with the agent's greeting, and not with a message or an "+
				"earlier conversation: start with an empty one, and send response.create")
		}
		text := c.typed
		var parts []string
		for _, part := range item.Content {
			if part.Type != "input_text" {
				return badField("item.content", "must have parts of the type input_text")
			}
			parts = append(parts, part.Text)
		}
		said := strings.TrimSpace(strings.Join(parts, " "))
		if item.Role != user || said == "" || item.CallID != "" || item.Output != "" {
			return badField("item", "must be a message of the user with a text")
		}
		if len([]rune(strings.Join(append(text, said), " "))) > maxSentence {
			return badField("item.content", fmt.Sprintf("must have at most %d characters until the next response.create", maxSentence))
		}
		c.typed = append(text, said)
		c.item(item.ID, event{"type": "message", "role": user, "content": []event{{"type": "input_text", "text": said}}})
		return nil
	case "function_call_output":
		c.mu.Lock()
		waiting := c.outputs[item.CallID]
		delete(c.outputs, item.CallID)
		c.mu.Unlock()
		if waiting == nil {
			return badField("item.call_id", "names no tool call that waits for a result")
		}
		c.item(item.ID, event{"type": "function_call_output", "call_id": item.CallID, "output": item.Output})
		waiting <- item.Output
		return nil
	}
	return badField("item.type", "must be message or function_call_output")
}

// system adds a text to what the live LLM knows.
func (c *realtime) system(e itemCreate) *failure {
	var parts []string
	for _, part := range e.Item.Content {
		if part.Type != "input_text" {
			return badField("item.content", "must have parts of the type input_text")
		}
		parts = append(parts, part.Text)
	}
	text := strings.Join(parts, " ")
	c.systems = append(c.systems, text)
	c.tell()
	c.item(e.Item.ID, event{"type": "message", "role": "system", "content": []event{{"type": "input_text", "text": text}}})
	return nil
}

// start begins the call, if it hasn't yet. It says no when the call can't begin, and has told the client.
func (c *realtime) start() bool {
	if c.call != nil {
		return true
	}
	call, err := c.begin()
	if err != nil {
		c.log("a call over audio didn't start", err)
		c.fail(brokenBy(err, "the call can't start"), "")
		c.cancel()
		return false
	}
	c.call = call
	go c.end()
	return true
}

// brokenBy is what ended a call: a provider that isn't there, or something else.
func brokenBy(err error, message string) *failure {
	if _, ok := errors.AsType[*providers.Error](err); ok {
		return unavailable("", message+": the recognizer or the voice isn't available")
	}
	return &failure{http.StatusInternalServerError, "engine_error", "", message}
}

func (c *realtime) begin() (*speech.Call, error) {
	date, err := c.agent.Agent.Today(c.engine.Now())
	if err != nil {
		return nil, err
	}
	c.record = c.engine.newRecord(c.agent, c.id)
	s, greeting, err := c.agent.Agent.Start(c.ctx, session.Options{
		Date: date, Seed: c.engine.seed(), Context: c.context, Tools: c.askClient, Watch: watch(c.record),
	})
	if err != nil {
		return nil, err
	}
	c.session = s
	c.tell()
	voice := c.agent.Speech.Voice
	voice.Rate, voice.Language = c.out.Rate, c.agent.Agent.Language()
	return speech.Start(c.ctx, speech.Options{
		Session: s, Greeting: greeting, STT: c.agent.Speech.STT, Voice: voice, Out: c.happened,
		Sorry:  c.agent.Agent.Wordings("common.tool_error"),
		Listen: providers.Listen{Model: c.agent.Speech.Model, Language: voice.Language, Rate: c.in.Rate},
	})
}

// end closes the connection once the call is over.
func (c *realtime) end() {
	err := c.call.Wait()
	switch {
	case err == nil:
		c.conn.Close(websocket.StatusNormalClosure, "the call is over")
	case c.ctx.Err() == nil:
		c.log("a call over audio failed", err)
		c.fail(brokenBy(err, "the call failed"), "")
		c.conn.Close(websocket.StatusInternalError, "the call failed")
	}
	c.cancel()
}

func (c *realtime) log(message string, err error) {
	c.engine.Log.Error(message, "agent", c.agent.Name, "session", c.id, "reason", reason(err))
}

// item tells the client about a whole item of the conversation. "" takes a new id.
func (c *realtime) item(id string, item event) {
	if id == "" {
		id = c.newItem()
	}
	item["id"], item["object"], item["status"] = id, "realtime.item", "completed"
	c.added(id, item)
	c.send("conversation.item.done", event{"item": item})
}

func (c *realtime) newItem() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items++
	return "item_" + strconv.Itoa(c.items)
}

func (c *realtime) added(id string, item event) {
	c.mu.Lock()
	var previous any
	if c.lastItem != "" {
		previous = c.lastItem
	}
	c.lastItem = id
	c.mu.Unlock()
	c.send("conversation.item.added", event{"previous_item_id": previous, "item": item})
}

// askClient has the client run a tool.
func (c *realtime) askClient(_ context.Context, call spec.Call) (spec.ToolResult, error) {
	arguments, err := argumentsOf(call)
	if err != nil {
		return session.NoResult(call, err)
	}
	output, callID := make(chan string, 1), toolID(c.tag, call)
	c.mu.Lock()
	can := c.tools[call.Tool] && !c.noTools
	if can {
		c.outputs[callID] = output
	}
	c.mu.Unlock()
	if !can {
		return session.NoResult(call, errNotOffered)
	}
	id := c.newItem()
	response := event{"id": "resp_" + id, "object": "realtime.response", "status": "in_progress", "output": []event{}}
	item := event{"id": id, "object": "realtime.item", "type": "function_call", "status": "completed", "call_id": callID,
		"name": call.Tool, "arguments": arguments}
	c.send("response.created", event{"response": response})
	c.added(id, item)
	c.send("response.function_call_arguments.done", event{"response_id": response["id"], "item_id": id, "output_index": 0,
		"call_id": callID, "name": call.Tool, "arguments": arguments})
	c.send("conversation.item.done", event{"item": item})
	response["status"], response["output"] = "completed", []event{item}
	c.send("response.done", event{"response": response})

	var why error
	select {
	case result := <-output:
		return c.agent.Agent.ReadResult(call, result)
	case <-time.After(clientTool):
		why = errors.New("the client gave no result in time")
	case <-c.ctx.Done():
		why = errors.New("the client left")
	}
	c.mu.Lock()
	delete(c.outputs, callID)
	c.mu.Unlock()
	return session.NoResult(call, why)
}

const (
	replyItem     = "item_reply_"
	replyResponse = "resp_reply_"
)

// happened tells the client what happens in the call.
func (c *realtime) happened(e speech.Event) {
	switch e := e.(type) {
	case speech.SpeechStarted:
		c.userItem = c.newItem()
		c.send("input_audio_buffer.speech_started", event{"audio_start_ms": e.AtMs, "item_id": c.userItem})
	case speech.Turn:
		c.engine.logFailures(c.agent.Name, c.id, e.Steps)
		c.took(e)
	case speech.TurnGoesOn:
		c.engine.logFailures(c.agent.Name, c.id, e.Steps[len(c.turn.Steps):])
		c.turn = e.Turn
	case speech.Audio:
		if e.Sentence > c.sentence {
			c.sentence = e.Sentence
			text := says(c.turn.Steps)[e.Sentence]
			if c.said != "" {
				text = " " + text
			}
			c.said += text
			c.recorded = c.recorded && e.Recorded
			c.send("response.output_audio_transcript.delta", c.part(event{"delta": text}))
		}
		c.send("response.output_audio.delta", c.part(event{"delta": c.out.encode(e.PCM)}))
	case speech.Said:
		c.answer("completed", c.said)
	case speech.Interrupted:
		if e.Err != nil { // not for the client: Pipecat leaves a call at any error
			c.log("the voice failed in a call over audio", e.Err)
		}
		if c.record != nil {
			c.record.Interrupted(e.Heard)
		}
		if e.Reply > 0 && !c.answered {
			c.answer("cancelled", e.Heard)
		}
	case speech.Late:
		c.engine.Log.Warn("the caller's words come late", "agent", c.agent.Name, "session", c.id, "late", e.By)
	case speech.Failed:
		c.log("something failed in a call over audio", e.Err)
		c.fail(&failure{http.StatusInternalServerError, "engine_error", "", "something failed, and the call goes on"}, "")
	}
}

// took tells the client about a turn of the caller, and begins the response.
func (c *realtime) took(t speech.Turn) {
	if t.Spare && c.record != nil {
		c.record.Said(says(t.Steps)[0])
	}
	if t.Text != "" && !t.Typed {
		c.send("input_audio_buffer.speech_stopped", event{"audio_end_ms": t.AtMs, "item_id": c.userItem})
		c.send("input_audio_buffer.committed", event{"item_id": c.userItem})
		c.item(c.userItem, event{"type": "message", "role": user, "content": []event{{"type": "input_audio", "transcript": t.Text}}})
		c.send("conversation.item.input_audio_transcription.completed",
			event{"item_id": c.userItem, "content_index": 0, "transcript": t.Text})
	}
	c.turn, c.sentence, c.said, c.recorded, c.answered = t, -1, "", true, t.Reply == 0
	if t.Reply == 0 {
		c.sayTurn(nil)
		return
	}
	item, response := c.replyItem("in_progress", ""), c.response("in_progress")
	c.send("response.created", event{"response": response})
	c.send("response.output_item.added", event{"response_id": response["id"], "output_index": 0, "item": item})
	c.added(item["id"].(string), item)
	c.send("response.content_part.added", c.part(event{"part": event{"type": "audio", "transcript": ""}}))
}

// answer ends the response. text is what the caller heard of it, or will.
func (c *realtime) answer(status, text string) {
	c.answered = true
	c.send("response.output_audio.done", c.part(event{}))
	c.send("response.output_audio_transcript.done", c.part(event{"transcript": text}))
	c.send("response.content_part.done", c.part(event{"part": event{"type": "audio", "transcript": text}}))
	item := c.replyItem("completed", text)
	if status != "completed" {
		item["status"] = "incomplete"
	}
	response := c.response(status, item)
	c.send("response.output_item.done", event{"response_id": response["id"], "output_index": 0, "item": item})
	c.send("conversation.item.done", event{"item": item})
	c.sayTurn(response["id"])
	c.send("response.done", event{"response": response})
}

// sayTurn sends Answr's own event: how the turn was read, and whether all of the reply was recorded.
func (c *realtime) sayTurn(response any) {
	intents := []spec.IntentReading{}
	if len(c.turn.Steps) > 0 {
		if heard, ok := c.turn.Steps[0].Event.(spec.Heard); ok {
			intents = append(intents, heard.Reading.Intents...)
		}
	}
	c.send("answr.turn", event{
		"response_id": response, "intents": intents, "recorded": c.recorded && c.said != "", "status": c.turn.Status,
	})
}

func (c *realtime) response(status string, output ...event) event {
	return event{"id": replyResponse + strconv.Itoa(c.turn.Reply), "object": "realtime.response", "status": status,
		"output": append([]event{}, output...)}
}

func (c *realtime) replyItem(status, text string) event {
	content := []event{}
	if text != "" {
		content = append(content, event{"type": "output_audio", "transcript": text})
	}
	return event{"id": replyItem + strconv.Itoa(c.turn.Reply), "object": "realtime.item", "type": "message", "role": assistant,
		"status": status, "content": content}
}

func (c *realtime) part(e event) event {
	number := strconv.Itoa(c.turn.Reply)
	e["response_id"], e["item_id"], e["output_index"], e["content_index"] = replyResponse+number, replyItem+number, 0, 0
	return e
}
