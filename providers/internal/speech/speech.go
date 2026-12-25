// Package speech is what the clients of the voice providers share: one request, and the audio of its answer or a WebSocket.
// The one of Anthropic uses the request too.
package speech

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/coder/websocket"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/secret"
)

const (
	maxFailure = 64 << 10
	maxSeconds = 10 * 60
)

// Provider is a service that speaks over HTTP. Many requests can run at once.
type Provider struct {
	name string
	base *url.URL
	key  secret.Value
	http *http.Client
}

// New makes no request. Its errors don't repeat the base URL, which may hold a key by mistake.
func New(name, base string, key secret.Value) (*Provider, error) {
	u, err := url.Parse(base)
	switch {
	case err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "":
		return nil, fmt.Errorf("provider %q: the base URL must be an absolute http or https one", name)
	case u.User != nil || u.RawQuery != "":
		return nil, fmt.Errorf("provider %q: the base URL can't have a user or a query", name)
	}
	return &Provider{name: name, base: u, key: key, http: &http.Client{
		Transport:     http.DefaultTransport.(*http.Transport).Clone(),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// Request is what one provider needs to speak.
type Request struct {
	Path              string
	Query             url.Values
	Body              any
	Headers           map[string]string
	KeyHeader, Scheme string // the key goes after the scheme
	RequestIDHeader   string
	// WrongAudio says why a 200 with this Content-Type isn't the audio that was asked for, or "".
	WrongAudio func(contentType string) string
	// ReadFailure reads the body of an error.
	ReadFailure func(data []byte) (message, requestID string)
}

// Check says what is missing in s, or that its rate isn't one of rates.
func (p *Provider) Check(s providers.Speech, rates ...int) error {
	switch {
	case strings.TrimSpace(s.Text) == "":
		return p.BadRequest("the text is empty")
	case s.Voice == "":
		return p.BadRequest("the voice is missing")
	case s.Rate <= 0:
		return p.BadRequest("the rate is missing")
	case !slices.Contains(rates, s.Rate):
		return p.BadRequest(fmt.Sprintf("there is no audio at %d samples per second, only at %v", s.Rate, rates))
	}
	return nil
}

// BadRequest is the error of a request that isn't worth sending.
func (p *Provider) BadRequest(why string) error {
	return &providers.Error{Provider: p.name, Kind: providers.KindBadRequest, Message: why}
}

// Post makes one request, and never tries again. Its answer is a 200, and id is safe to show.
func (p *Provider) Post(ctx context.Context, r Request) (resp *http.Response, id string, _ error) {
	body, err := json.Marshal(r.Body, json.Deterministic(true))
	if err != nil {
		return nil, "", p.BadRequest("the text isn't valid UTF-8")
	}
	u := p.base.JoinPath(r.Path)
	u.RawQuery = r.Query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", p.name, err)
	}
	req.GetBody = nil // with it, the transport could send the request again by itself
	req.Header.Set("Content-Type", "application/json")
	for name, value := range r.Headers {
		req.Header.Set(name, value)
	}
	if key := p.key.Reveal(); key != "" {
		req.Header.Set(r.KeyHeader, r.Scheme+key)
	}
	resp, err = p.http.Do(req)
	if err != nil {
		return nil, "", p.Unanswered(ctx, err, "")
	}
	id = p.HideKey(resp.Header.Get(r.RequestIDHeader))
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxFailure))
		if err != nil && ctx.Err() != nil {
			return nil, "", p.Unanswered(ctx, err, id)
		}
		return nil, "", p.refused(resp.StatusCode, id, data, r)
	}
	return resp, id, nil
}

// Speak is Post for audio, which is read as it arrives.
func (p *Provider) Speak(ctx context.Context, rate int, r Request) (io.ReadCloser, error) {
	resp, id, err := p.Post(ctx, r)
	if err != nil {
		return nil, err
	}
	fail := &providers.Error{Provider: p.name, Kind: providers.KindBadAnswer, Status: resp.StatusCode, RequestID: id}
	if why := r.WrongAudio(resp.Header.Get("Content-Type")); why != "" {
		resp.Body.Close()
		fail.Message = why
		return nil, fail
	}
	return &audio{ctx: ctx, from: p, body: resp.Body, fail: fail, left: maxSeconds * rate * 2}, nil
}

// Dial opens a WebSocket. It uses the path, the query, the headers and ReadFailure of r. ctx may end the connection too.
func (p *Provider) Dial(ctx context.Context, r Request) (*websocket.Conn, error) {
	u := p.base.JoinPath(r.Path)
	u.RawQuery = r.Query.Encode()
	header := http.Header{}
	if key := p.key.Reveal(); key != "" {
		header.Set(r.KeyHeader, r.Scheme+key)
	}
	conn, resp, err := websocket.Dial(ctx, u.String(), &websocket.DialOptions{HTTPClient: p.http, HTTPHeader: header})
	switch {
	case err == nil:
		return conn, nil
	case ctx.Err() != nil || !errors.Is(err, websocket.ErrBadStatus):
		return nil, p.Unanswered(ctx, err, "")
	}
	data, _ := io.ReadAll(resp.Body) // the library kept 1 KiB of it, in memory
	return nil, p.refused(resp.StatusCode, p.HideKey(resp.Header.Get(r.RequestIDHeader)), data, r)
}

// audio is the body of an answer, whose errors are those of a provider.
type audio struct {
	ctx  context.Context
	from *Provider
	body io.ReadCloser
	fail *providers.Error
	read int
	left int
	err  error
}

func (a *audio) Read(b []byte) (int, error) {
	if a.err != nil {
		return 0, a.err
	}
	n, err := a.body.Read(b)
	if n > a.left {
		n, err = a.left, a.bad(fmt.Sprintf("the audio is over %d seconds", maxSeconds))
	}
	a.read += n
	a.left -= n
	if _, ours := err.(*providers.Error); err == nil || ours {
		a.err = err
		return n, err
	}
	switch {
	case err != io.EOF:
		a.err = a.from.Unanswered(a.ctx, err, a.fail.RequestID)
	case a.read == 0:
		a.err = a.bad("the answer has no audio")
	case a.read%2 != 0:
		a.err = a.bad("the audio ends in the middle of a sample")
	default:
		a.err = io.EOF
	}
	return n, a.err
}

func (a *audio) Close() error { return a.body.Close() }

func (a *audio) bad(why string) error {
	a.fail.Message = why
	return a.fail
}

// Unanswered is the error of a request with no whole answer.
func (p *Provider) Unanswered(ctx context.Context, err error, id string) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return ctx.Err()
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	kind := providers.KindUnavailable
	if e, ok := errors.AsType[net.Error](err); ok && e.Timeout() {
		kind = providers.KindTimeout
	}
	if e, ok := errors.AsType[*url.Error](err); ok {
		err = e.Err // the rest is the address
	}
	return &providers.Error{Provider: p.name, Kind: kind, RequestID: id, Message: p.HideKey(err.Error())}
}

// refused is the error of an answer whose status isn't a success.
func (p *Provider) refused(status int, id string, data []byte, r Request) error {
	message, bodyID := r.ReadFailure(data)
	kind := kindOf(status)
	switch kind {
	case providers.KindAuth:
		message = ""
	case providers.KindBadAnswer:
		message = "a status that the API doesn't have"
	}
	return &providers.Error{Provider: p.name, Kind: kind, Status: status, RequestID: cmp.Or(id, p.HideKey(bodyID)), Message: p.HideKey(message)}
}

func kindOf(status int) providers.Kind {
	switch {
	case status == http.StatusUnauthorized, status == http.StatusForbidden:
		return providers.KindAuth
	case status == http.StatusRequestTimeout, status == http.StatusGatewayTimeout:
		return providers.KindTimeout
	case status == http.StatusTooManyRequests, status >= 500:
		return providers.KindUnavailable
	case status >= 400:
		return providers.KindBadRequest
	}
	return providers.KindBadAnswer
}

// HideKey takes the key out of a text that came from outside.
func (p *Provider) HideKey(text string) string {
	if key := p.key.Reveal(); key != "" {
		return strings.ReplaceAll(text, key, fmt.Sprint(p.key))
	}
	return text
}
