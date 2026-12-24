package fake

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fonoster/answr/providers"
)

// Behavior is how a fake answers. The zero value is the default: at once, with nothing scripted.
type Behavior[E any] struct {
	DelayMs   int            `json:"delayMs,omitzero"`   // before each answer
	FailNext  providers.Kind `json:"failNext,omitzero"`  // the next request only. "" for none. Never KindAuth: see RejectKey
	RejectKey bool           `json:"rejectKey,omitzero"` // every request fails as with a wrong key. Wins over FailNext
	Script    []E            `json:"script,omitzero"`
}

// Request is something a fake was asked. A voice and a recognizer have only At and Body.
type Request struct {
	At      int64          // unix ms
	Method  string         // of the LLM and the tools, as are Path and Headers
	Path    string         // with its query
	Headers http.Header    // as they came, keys included
	Body    jsontext.Value // nil for none. A body that isn't JSON is a JSON string
}

// scripted is what every fake has: a behavior and the requests so far.
type scripted[E any] struct {
	mu       sync.Mutex
	behavior Behavior[E]
	requests []Request
}

// Set replaces the whole behavior. It panics on one that the control API would refuse.
func (s *scripted[E]) Set(b Behavior[E]) {
	// Through JSON, so a script means the same from Go and from the control API, and shares no memory with the caller.
	data, err := json.Marshal(b)
	if err == nil {
		err = s.put(data)
	}
	if err != nil {
		panic(fmt.Sprintf("fake: %v", err))
	}
}

// Requests lists what the fake was asked, oldest first, failed requests too.
func (s *scripted[E]) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.requests)
}

func (s *scripted[E]) put(data []byte) error {
	var b Behavior[E]
	if err := decode(data, &b); err != nil {
		return err
	}
	if b.DelayMs < 0 {
		return fmt.Errorf("delayMs can't be %d", b.DelayMs)
	}
	switch b.FailNext {
	case "", providers.KindUnavailable, providers.KindTimeout, providers.KindBadRequest:
	default:
		return fmt.Errorf("failNext can't be %q", b.FailNext)
	}
	if err := checkAll(b.Script); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.behavior = b
	return nil
}

func (s *scripted[E]) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.behavior, s.requests = Behavior[E]{}, nil
}

// arrive records a request. It returns the behavior for it, with FailNext as the way this request fails, if it does.
func (s *scripted[E]) arrive(r Request) Behavior[E] {
	r.At = time.Now().UnixMilli()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, r)
	b := s.behavior
	if b.RejectKey {
		b.FailNext = providers.KindAuth
	} else {
		s.behavior.FailNext = ""
	}
	return b
}

// arriveHTTP is arrive for a server, with the delay and the failures. When ok is false the request is over.
func (s *scripted[E]) arriveHTTP(w http.ResponseWriter, r *http.Request, fail func(status int, code, message string)) (body []byte, ok bool) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		panic(http.ErrAbortHandler) // the client left
	}
	b := s.arrive(Request{Method: r.Method, Path: r.URL.RequestURI(), Headers: r.Header, Body: asJSON(body)})
	if err := b.wait(r.Context()); err != nil {
		panic(http.ErrAbortHandler)
	}
	switch b.FailNext {
	case "":
		return body, true
	case providers.KindAuth:
		key := r.Header.Get("X-Api-Key")
		if key == "" {
			key = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		}
		fail(http.StatusUnauthorized, codeInvalidKey, "Incorrect API key provided: "+key)
	case providers.KindUnavailable:
		fail(http.StatusServiceUnavailable, string(b.FailNext), scriptedFailure)
	case providers.KindBadRequest:
		fail(http.StatusBadRequest, string(b.FailNext), scriptedFailure)
	}
	return nil, false
}

// arriveLocal is arrive for a fake inside the process, with the delay when it fails.
func (s *scripted[E]) arriveLocal(ctx context.Context, provider string, body any) (Behavior[E], error) {
	data, err := json.Marshal(body)
	if err != nil {
		return Behavior[E]{}, fmt.Errorf("%s: %w", provider, err)
	}
	b := s.arrive(Request{Body: data})
	switch b.FailNext {
	case "", providers.KindTimeout:
		return b, nil
	}
	if err := b.wait(ctx); err != nil {
		return b, ended(ctx, provider)
	}
	e := &providers.Error{Provider: provider, Kind: b.FailNext}
	if e.Kind != providers.KindAuth {
		e.Message = scriptedFailure
	}
	return b, e
}

// wait is the delay before an answer. One that times out never comes.
func (b Behavior[E]) wait(ctx context.Context) error {
	if b.FailNext == providers.KindTimeout {
		<-ctx.Done()
		return ctx.Err()
	}
	return sleep(ctx, time.Duration(b.DelayMs)*time.Millisecond)
}

func sleep(ctx context.Context, d time.Duration) error {
	if d > 0 {
		timer := time.NewTimer(d)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
		}
	}
	return ctx.Err()
}

const (
	codeInvalidKey  = "invalid_api_key"
	scriptedFailure = "scripted failure"
)

// checkAll checks the entries of a script that have rules beyond their keys.
func checkAll[E any](script []E) error {
	for i, entry := range script {
		if entry, ok := any(entry).(interface{ check() error }); ok {
			if err := entry.check(); err != nil {
				return fmt.Errorf("script entry %d: %w", i+1, err)
			}
		}
	}
	return nil
}

// decode reads JSON and refuses unknown keys, with a message for the person who wrote it.
func decode(data []byte, v any) error {
	err := json.Unmarshal(data, v, json.RejectUnknownMembers(true))
	place, ok := errors.AsType[*json.SemanticError](err)
	if !ok || !errors.Is(err, json.ErrUnknownName) {
		return err
	}
	message := fmt.Sprintf("unknown key %q", place.JSONPointer.LastToken())
	if parent := place.JSONPointer.Parent(); parent != "" {
		message += " in " + string(parent)
	}
	return errors.New(message)
}

func asJSON(body []byte) jsontext.Value {
	if len(body) == 0 {
		return nil
	}
	if v := jsontext.Value(body); v.IsValid() {
		return bytes.TrimSpace(v)
	}
	text, _ := jsontext.AppendQuote(nil, strings.ToValidUTF8(string(body), "\uFFFD"))
	return text
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	data, err := json.Marshal(body, json.Deterministic(true))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(data)
}

type object = map[string]any
