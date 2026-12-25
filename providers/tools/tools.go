// Package tools runs the tools of an agent over HTTP: a call effect in, a tool result out. See spec/agent.md.
package tools

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/fonoster/answr/providers/secret"
	"github.com/fonoster/answr/spec"
)

const (
	keyHeader  = "Idempotency-Key"
	typeHeader = "Content-Type"

	maxAnswer = 1 << 20
)

// Runner makes the requests of one agent's tools.
type Runner struct {
	client *http.Client
	tools  map[string]tool
}

type tool struct {
	uncallable error // why it can't be called. The rest is then empty
	method     string
	url        *url.URL
	headers    map[string]func() string // functions, so that printing a Runner shows no secret
	timeout    time.Duration
	outcomes   spec.Ordered[spec.Outcome]
}

// ErrNoHTTP is why a tool without http can't be called.
var ErrNoHTTP = errors.New("it has no http")

// New resolves every secret, so a mistake is found before the first call. A tool that Uncallable lists is no mistake here:
// whoever runs the agent decides what to do about it.
func New(g *spec.Graph, s secret.Names) (*Runner, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// On a connection that it keeps, net/http sends a call again by itself when the connection drops, so a visit could be
	// booked twice. It also prints what a service sends after its answer, which can have a caller's details.
	transport.DisableKeepAlives = true
	// Over HTTP/2 it also sends a call again when the server says that it did nothing with it, which a proxy can get wrong.
	// It takes both settings: the transport that we clone offers HTTP/2 in its TLSClientConfig.
	transport.Protocols = new(http.Protocols)
	transport.Protocols.SetHTTP1(true)
	transport.TLSClientConfig = &tls.Config{NextProtos: []string{"http/1.1"}}
	r := &Runner{
		client: &http.Client{
			Transport:     transport,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		tools: map[string]tool{},
	}
	for _, name := range slices.Sorted(maps.Keys(g.Tools)) {
		h := g.Tools[name].HTTP
		if h == nil {
			r.tools[name] = tool{uncallable: ErrNoHTTP}
			continue
		}
		u, err := parseURL(h.URL)
		if err != nil {
			return nil, fmt.Errorf("tool %q: %w", name, err)
		}
		headers, missing, err := resolveHeaders(h.Headers, s)
		if err != nil {
			return nil, fmt.Errorf("tool %q: %w", name, err)
		}
		if missing != nil {
			r.tools[name] = tool{uncallable: missing}
			continue
		}
		r.tools[name] = tool{
			method: h.Method, url: u, headers: headers,
			timeout: time.Duration(h.TimeoutMs) * time.Millisecond, outcomes: g.Tools[name].Outcomes,
		}
	}
	return r, nil
}

// Uncallable is why some tools can't be called, by name: they have no http, or no secret has the name they ask for.
func (r *Runner) Uncallable() map[string]error {
	out := map[string]error{}
	for name, t := range r.tools {
		if t.uncallable != nil {
			out[name] = t.uncallable
		}
	}
	return out
}

// parseURL has errors that don't repeat the URL, which may hold a key.
func parseURL(text string) (*url.URL, error) {
	if strings.Contains(text, secret.Scheme) {
		return nil, errors.New("a secret can't be in the url, only in a header")
	}
	u, err := url.Parse(text)
	switch {
	case err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "":
		return nil, errors.New("the url must be an absolute http or https one")
	case u.User != nil:
		return nil, errors.New("the url can't have a user or a password")
	}
	return u, nil
}

// resolveHeaders goes on after a secret that nobody defined, which is missing, because a later header can be a mistake.
func resolveHeaders(headers map[string]string, s secret.Names) (out map[string]func() string, missing, err error) {
	out = map[string]func() string{}
	for _, name := range slices.Sorted(maps.Keys(headers)) {
		if strings.EqualFold(name, keyHeader) || strings.EqualFold(name, typeHeader) {
			return nil, nil, fmt.Errorf("the header %s is set by Answr", name)
		}
		value := headers[name]
		reference, isSecret := strings.CutPrefix(value, secret.Scheme)
		if strings.Contains(reference, secret.Scheme) || isSecret && strings.ContainsAny(reference, " \t") {
			return nil, nil, fmt.Errorf("the header %s must be one whole secret://name, or have no secret", name)
		}
		if !isSecret {
			out[name] = func() string { return value }
			continue
		}
		v, err := s.Resolve(value)
		if errors.Is(err, secret.ErrNoName) {
			if missing == nil {
				missing = fmt.Errorf("the header %s: %w", name, err)
			}
			continue
		}
		if err != nil {
			return nil, nil, fmt.Errorf("the header %s: %w", name, err)
		}
		if strings.ContainsAny(v.Reveal(), "\r\n") {
			return nil, nil, fmt.Errorf("the header %s: the secret has a line break inside", name)
		}
		out[name] = v.Reveal
	}
	return out, missing, nil
}

// Run makes one request. The result always fits spec.ToolResult; err says why it is "error", for the trace.
// Many calls can run at once.
func (r *Runner) Run(ctx context.Context, session string, c spec.Call) (spec.ToolResult, error) {
	outcome, fields, err := r.run(ctx, session, c)
	if err != nil {
		return spec.ToolResult{Call: c.Call, Outcome: spec.OutcomeError}, fmt.Errorf("tool %q: %w", c.Tool, err)
	}
	return spec.ToolResult{Call: c.Call, Outcome: outcome, Fields: fields}, nil
}

func (r *Runner) run(ctx context.Context, session string, c spec.Call) (string, map[string]any, error) {
	t, ok := r.tools[c.Tool]
	if !ok {
		return "", nil, errors.New("the graph has no such tool")
	}
	if t.uncallable != nil {
		return "", nil, t.uncallable
	}
	if !ValidSession(session) {
		return "", nil, errors.New("the session id must be printable ASCII without quotes or backslashes, and not empty")
	}
	ctx, cancel := context.WithTimeout(ctx, t.timeout)
	defer cancel()
	req, err := t.request(ctx, c.Arguments)
	if err != nil {
		return "", nil, err
	}
	req.Header.Set(keyHeader, `"`+session+"/"+c.Call+`"`)
	resp, err := r.client.Do(req)
	if err != nil {
		return "", nil, errors.New(cause(err))
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return "", nil, fmt.Errorf("HTTP %d: redirects are not followed", resp.StatusCode)
	case http.StatusSwitchingProtocols: // ctx has no power over what comes after it
		return "", nil, errors.New("HTTP 101: the service wants another protocol")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		return "", nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, cause(err))
	}
	if len(body) > maxAnswer {
		return "", nil, fmt.Errorf("HTTP %d: the answer is over 1 MiB", resp.StatusCode)
	}
	outcome, fields, err := read(t.outcomes, resp.StatusCode, body)
	if err != nil {
		return "", nil, fmt.Errorf("HTTP %d: %w", resp.StatusCode, err)
	}
	return outcome, fields, nil
}

// ValidSession says if a session id can go inside a quoted string of a header.
func ValidSession(session string) bool {
	return session != "" && !strings.ContainsFunc(session, func(r rune) bool {
		return r < ' ' || r > '~' || r == '"' || r == '\\'
	})
}

func (t tool) request(ctx context.Context, arguments spec.Values) (*http.Request, error) {
	u := *t.url
	var body io.Reader
	inQuery := t.method == http.MethodGet || t.method == http.MethodDelete
	if inQuery {
		query := u.Query()
		for name, value := range arguments {
			text, ok := value.(string)
			if !ok {
				data, err := json.Marshal(value)
				if err != nil {
					return nil, errUnsendable
				}
				text = string(data)
			}
			query.Set(name, text)
		}
		u.RawQuery = query.Encode()
	} else {
		data, err := json.Marshal(arguments, json.Deterministic(true)) // nil is {}
		if err != nil {
			return nil, errUnsendable
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, t.method, u.String(), body)
	if err != nil {
		return nil, errors.New("the request can't be made") // err may have the URL
	}
	for name, value := range t.headers {
		req.Header.Set(name, value())
	}
	if !inQuery {
		req.Header.Set(typeHeader, "application/json")
	}
	return req, nil
}

var errUnsendable = errors.New("an argument can't be written as JSON")

// How a service that only speaks HTTP/2 looks to net/http, which has no error of its own for either.
const (
	noProtocol = "tls: no application protocol"
	http2Frame = `malformed HTTP response "\x00\x00`
)

// cause says why a request failed. An error of net/http may quote the URL or the answer, so only known ones are shown.
func cause(err error) string {
	if text := err.Error(); strings.Contains(text, noProtocol) || strings.Contains(text, http2Frame) {
		return "the service doesn't take HTTP/1.1"
	}
	if e, ok := errors.AsType[net.Error](err); ok && e.Timeout() {
		return "no answer in time"
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	if e, ok := errors.AsType[*net.OpError](err); ok {
		return e.Error()
	}
	if e, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
		return e.Error()
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return "the connection closed before the end of the answer"
	}
	return "the request failed"
}
