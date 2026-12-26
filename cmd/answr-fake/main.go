// Command answr-fake serves agents with fake providers, to test an app against. See docs/FAKES.md.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/fonoster/answr/engine"
	"github.com/fonoster/answr/internal/cli"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/fake"
	"github.com/fonoster/answr/providers/openai"
	"github.com/fonoster/answr/providers/tools"
	"github.com/fonoster/answr/session"
	"github.com/fonoster/answr/spec"
	"github.com/fonoster/answr/speech"
)

const usage = `Usage: answr-fake <bundle>... [--listen <address>]

Serves agents over HTTP to test an app against, with the control API of docs/FAKES.md on the same address. It calls no
real service. A bundle is a .answr file, or a directory with its files. The name of an agent is the last part of its path,
without .answr.

Flags:
  --listen <address>   Where to serve. With port 0, any free one. Default 127.0.0.1:26797
`

func main() {
	c := command{out: os.Stdout, err: os.Stderr, open: cli.OpenModel}
	os.Exit(c.run(context.Background(), os.Args[1:]))
}

// command is what a run of answr-fake has around it, so tests can replace all of it.
type command struct {
	out, err io.Writer
	open     func() (cli.Model, error) // the matching model
}

// run gives the exit code. It serves until ctx is done, or until Ctrl-C or SIGTERM.
func (c command) run(ctx context.Context, args []string) int {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	return cli.Exit("answr-fake", c.serve(ctx, args), c.out, c.err)
}

// source is a bundle that has what an agent needs, except the model.
type source struct {
	name   string
	bundle *spec.Bundle
	tools  *tools.Runner
}

func (c command) serve(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("answr-fake", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // Exit shows the error and the usage
	address := flags.String("listen", "127.0.0.1:26797", "")
	paths, err := cli.Parse(flags, args)
	if err != nil {
		return cli.Misuse(err, usage)
	}
	names, err := namesOf(paths)
	if err != nil {
		return err
	}

	fakes, err := fake.Start()
	if err != nil {
		return err
	}
	defer fakes.Close()
	fakes.LLM.NoEcho = true // the caller gets the backup line
	// Everything that can be wrong is found before the model loads, which takes a while.
	var sources []source
	for i, path := range paths {
		s, err := prepare(path, fakes.Tools)
		if err != nil {
			return err
		}
		s.name = names[i]
		sources = append(sources, s)
	}
	listener, err := net.Listen("tcp", *address)
	if err != nil {
		return err
	}
	defer listener.Close()

	m, err := c.open()
	if err != nil {
		return err
	}
	defer m.Close()
	var agents []engine.Agent
	for _, s := range sources {
		llm, err := liveLLM(s.bundle, fakes.LLM)
		if err != nil {
			return fmt.Errorf("%s: %w", s.name, err)
		}
		agent, err := session.Load(s.bundle, m, s.tools, llm)
		if err != nil {
			return fmt.Errorf("%s: %w", s.name, err)
		}
		voice := speech.Voice{TTS: fakes.TTS, Clips: speech.Recordings(s.bundle.Clips)}
		if s.bundle.Speech != nil {
			voice.Name = s.bundle.Speech.Voice
		}
		agents = append(agents, engine.Agent{
			Name: s.name, Agent: agent, Speech: &engine.Speech{STT: fakes.STT, Voice: voice},
		})
	}
	e, err := engine.New(agents, engine.Options{Seed: 1, Log: slog.New(slog.NewTextHandler(c.err, nil))})
	if err != nil {
		return err
	}

	server := &http.Server{Handler: handler(e, fakes.Control())}
	stopped := make(chan error, 1)
	go func() { stopped <- server.Serve(listener) }()
	fmt.Fprintf(c.out, "answr-fake listening on %s\nagents: %s\n", listener.Addr(), strings.Join(names, ", "))
	select {
	case err = <-stopped:
	case <-ctx.Done():
	}
	server.Close()
	// A turn goes on when its client leaves. It has to end before the model closes, and without its tools it does soon.
	fakes.Close()
	e.Reset()
	return err
}

// namesOf is the name of the agent at each path.
func namesOf(paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, cli.Misuse(errors.New("at least one bundle is needed"), usage)
	}
	var names []string
	for _, path := range paths {
		name, err := cli.AgentName(path)
		if err != nil {
			return nil, err
		}
		if slices.Contains(names, name) {
			return nil, cli.Misuse(fmt.Errorf("two agents have the name %q", name), usage)
		}
		names = append(names, name)
	}
	return names, nil
}

// prepare reads a bundle and checks it.
func prepare(path string, t *fake.Tools) (source, error) {
	b, err := cli.OpenBundle(path)
	if err != nil {
		return source{}, err
	}
	runner, err := tools.New(cli.OnFakes(b.Graph, t), nil)
	if err != nil {
		return source{}, fmt.Errorf("%s: %w", path, err)
	}
	if err := cli.Check(b, runner); err != nil {
		return source{}, fmt.Errorf("%s: %w", path, err)
	}
	return source{bundle: b, tools: runner}, nil
}

// liveLLM asks the fake what the bundle would ask its provider. It is nil for a bundle with backup lines only.
func liveLLM(b *spec.Bundle, f *fake.LLM) (providers.LLM, error) {
	if b.Live == nil {
		return nil, nil
	}
	_, model, _ := strings.Cut(b.Live.LLM, "/")
	return openai.New(openai.Config{Provider: "fake", Model: model, BaseURL: f.URL() + "/v1"})
}

// handler serves the engine and the control API on one address.
func handler(e *engine.Engine, control http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/v1/", e)
	mux.Handle("/providers/", control)
	mux.HandleFunc("POST /reset", func(w http.ResponseWriter, r *http.Request) {
		e.Reset()
		control.ServeHTTP(w, r)
	})
	return mux
}
