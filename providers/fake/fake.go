// Package fake has an LLM, tools, a voice and a recognizer that answer what a test scripts, can be slow and can fail.
// They prove mechanics, never quality. See docs/FAKES.md.
package fake

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"

	"github.com/fonoster/answr/providers"
)

// Providers are one of each fake. Two of them share nothing.
type Providers struct {
	LLM   *LLM
	Tools *Tools
	TTS   *TTS
	STT   *STT

	servers []*http.Server
	stop    context.CancelCauseFunc
}

// Start runs the fakes. The LLM and the tools are servers on 127.0.0.1, each on a free port.
func Start() (*Providers, error) {
	running, stop := context.WithCancelCause(context.Background())
	p := &Providers{LLM: &LLM{}, Tools: &Tools{}, TTS: &TTS{running: running}, STT: &STT{running: running}, stop: stop}
	var err error
	if p.LLM.url, err = p.serve(p.LLM); err == nil {
		p.Tools.url, err = p.serve(p.Tools)
	}
	if err != nil {
		p.Close()
		return nil, fmt.Errorf("start the fake providers: %w", err)
	}
	return p, nil
}

func (p *Providers) serve(h http.Handler) (url string, err error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	server := &http.Server{Handler: h}
	p.servers = append(p.servers, server)
	go server.Serve(listener)
	return "http://" + listener.Addr().String(), nil
}

// Reset gives every fake its default behavior and empties every request list.
func (p *Providers) Reset() {
	p.LLM.reset()
	p.Tools.reset()
	p.TTS.reset()
	p.STT.reset()
}

// Close stops the fakes. It ends the requests that are held open and doesn't wait for them.
func (p *Providers) Close() error {
	p.stop(errStopped)
	var errs []error
	for _, server := range p.servers {
		errs = append(errs, server.Close())
	}
	return errors.Join(errs...)
}

var errStopped = errors.New("the fake was closed")

// whileRunning is ctx, which also ends when the fakes close.
func whileRunning(ctx, running context.Context) (context.Context, context.CancelCauseFunc) {
	ctx, cancel := context.WithCancelCause(ctx)
	unhook := context.AfterFunc(running, func() { cancel(context.Cause(running)) })
	return ctx, func(cause error) {
		unhook()
		cancel(cause)
	}
}

// ended is the error of a provider whose context is done.
func ended(ctx context.Context, provider string) error {
	switch cause := context.Cause(ctx); {
	case errors.Is(cause, errStopped):
		return &providers.Error{Provider: provider, Kind: providers.KindUnavailable, Message: cause.Error()}
	case errors.Is(cause, context.DeadlineExceeded):
		return &providers.Error{Provider: provider, Kind: providers.KindTimeout, Message: cause.Error()}
	default:
		return cause
	}
}
