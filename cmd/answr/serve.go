package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/fonoster/answr/engine"
	"github.com/fonoster/answr/internal/cli"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/fake"
	"github.com/fonoster/answr/providers/secret"
	"github.com/fonoster/answr/providers/tools"
	"github.com/fonoster/answr/record"
	"github.com/fonoster/answr/session"
	"github.com/fonoster/answr/spec"
)

const (
	serverFile   = "answr.yaml"
	localAddress = "127.0.0.1:26797"
)

const serveUsage = `Usage: answr serve [--config <file>]
       answr serve <bundle>

Serves agents over HTTP, as OpenAI's Chat Completions, and over audio at GET /v1/realtime. See docs/SERVE.md.

With no arguments, it reads answr.yaml in the current directory: the agents, where to listen, and the key that clients
need. With a bundle it needs no file: it serves that agent on 127.0.0.1:26797, to this machine only and without a key. The
keys of its models then come from OPENAI_API_KEY, GEMINI_API_KEY, GROQ_API_KEY, DEEPGRAM_API_KEY and ELEVENLABS_API_KEY.
A bundle is a .answr file, or a directory with its files. The name of its agent is the last part of its path, without .answr.
When there is an agent-tools.json next to agent.answr, the tools are fake and answer what it says, as in docs/FAKES.md. A tool
with an http of its own is never faked: then it doesn't start. The ready-made agents have such a file.

Ctrl-C or SIGTERM stops it once the turns that are running end. A second Ctrl-C stops it at once.

Flags:
  --config <file>   Read this file and not answr.yaml
`

// serving is what to serve.
type serving struct {
	file   string // "" for a bundle without a file
	listen string
	key    secret.Value
	names  secret.Names
	agents []served

	providers map[string]spec.Provider
	keys      map[string]secret.Value // of providers
	addresses map[string]string       // of command

	records   *spec.ServerRecords // nil keeps none
	recordKey secret.Value
}

type served struct {
	name, path string
	bundle     *spec.Bundle
	tools      *tools.Runner
	rules      string          // what its fake tools answer from, or "" for the real ones
	fakes      *fake.Providers // nil for the real ones
	llm        providers.LLM   // nil for backup lines only
	missing    string          // what to do to get the live LLM that the bundle asks for
	speech     *engine.Speech  // nil for text only
	mute       string          // what to do to get the speech that the bundle asks for
}

func (c command) serve(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // run shows the error and the usage
	config := flags.String("config", "", "")
	bundles, err := cli.Parse(flags, args)
	switch {
	case err != nil:
		return cli.Misuse(err, serveUsage)
	case len(bundles) > 1:
		return cli.Misuse(errors.New("serve takes one bundle. To serve more, write them in answr.yaml"), serveUsage)
	case len(bundles) == 1 && *config != "":
		return cli.Misuse(errors.New("serve takes a bundle or --config, not both"), serveUsage)
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	log := slog.New(slog.NewTextHandler(c.err, nil))

	// Everything that can be wrong is found before the model loads, which takes a while.
	var s *serving
	if len(bundles) == 1 {
		s, err = withoutFile(bundles[0])
	} else {
		s, err = readServing(*config)
	}
	if err != nil {
		return err
	}
	network, address, err := s.address(ctx)
	if err != nil {
		return err
	}
	for i := range s.agents {
		a := &s.agents[i]
		if err := s.prepare(a, log); err != nil {
			return err
		}
		if a.fakes != nil {
			defer a.fakes.Close()
		}
	}
	s.addresses = c.addresses
	if err := s.connect(); err != nil {
		return err
	}
	// The port is only tried here. It opens when the server is ready, so whoever waits for it can send a request.
	listener, err := c.listenOn(network, address)
	if err != nil {
		return err
	}
	listener.Close()

	m, err := c.open()
	if err != nil {
		return err
	}
	if ctx.Err() != nil { // stopped while it loaded
		m.Close()
		return nil
	}
	var sender *record.Sender
	if s.records != nil {
		sender = record.NewSender(s.records.URL, s.recordKey, log)
	}
	e, err := s.engine(m, log, sender)
	if err != nil {
		m.Close()
		return err
	}
	if listener, err = c.listenOn(network, address); err != nil {
		m.Close()
		return err
	}
	var handler http.Handler = e
	if s.key.Reveal() == "" {
		handler = engine.LocalOnly(e)
	}
	server := &http.Server{
		Handler: handler,
		// There is no limit for the answer, since a tool can be slow.
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute,
		ErrorLog: slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	failed := make(chan error, 1)
	go func() { failed <- server.Serve(listener) }()
	start := s.started(listener.Addr().String())
	if sender != nil {
		where, _ := url.Parse(s.records.URL) // the spec read it
		start += fmt.Sprintf("records: sent to %s\n", where.Host)
	}
	io.WriteString(c.out, start)
	if sender != nil {
		go func() { // or a call that nobody came back to would wait for the next request
			for tick := time.Tick(time.Minute); ; {
				select {
				case <-ctx.Done():
					return
				case <-tick:
					e.Calls()
				}
			}
		}()
	}
	select {
	case err = <-failed:
	case <-ctx.Done():
	}
	stop() // so a second Ctrl-C ends the process

	patient, cancel := context.WithTimeout(context.Background(), c.patience)
	defer cancel()
	server.Shutdown(patient)        // a turn goes on when its client leaves, and this waits for it too
	audio, cut := e.HangUp(patient) // Shutdown doesn't know them
	open, running := e.Calls()
	open, running = open+audio, running+cut
	if sender != nil {
		e.Close()
		if patient.Err() != nil { // a turn used up the time, and the records of the other calls would be lost with it
			patient, cancel = context.WithTimeout(context.Background(), c.patience/4)
			defer cancel()
		}
		sender.Stop(patient)
	}
	log.Info(fmt.Sprintf("stopped with %s", count(open, "open call")))
	if running > 0 {
		// The model stays open, since a turn may be using it. The process ends now.
		return errors.Join(err, fmt.Errorf("cut %s that didn't end in %s", count(running, "turn"), c.patience))
	}
	m.Close()
	return err
}

func count(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return fmt.Sprintf("%d %s", n, what)
}

func withoutFile(path string) (*serving, error) {
	name, err := cli.AgentName(path)
	if err != nil {
		return nil, err
	}
	a := served{name: name, path: path}
	rules := strings.TrimSuffix(filepath.Clean(path), ".answr") + "-tools.json"
	if _, err := os.Stat(rules); err == nil {
		a.rules = rules
	}
	return &serving{listen: localAddress, agents: []served{a}}, nil
}

// readServing reads the file and its secrets. "" is answr.yaml in the current directory.
func readServing(config string) (*serving, error) {
	path, file, err := readServer(config)
	if config == "" && errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("there is no answr.yaml here. Write one, name another with --config, or serve one agent with: %s serve <bundle>", cli.Command())
	} else if err != nil {
		return nil, err
	}

	s := &serving{file: path, listen: file.Listen, names: file.Secrets, providers: file.Providers}
	if file.APIKey != "" {
		if s.key, err = resolveKey(file.APIKey); err != nil {
			return nil, fmt.Errorf("%s: /apiKey: %w", path, err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(file.Secrets)) {
		if _, err := secret.Resolve(file.Secrets[name]); err != nil {
			return nil, fmt.Errorf("%s: /secrets/%s: %w", path, name, err)
		}
	}
	if s.records = file.Records; s.records != nil && s.records.Key != "" {
		if s.recordKey, err = resolveKey(s.records.Key); err != nil {
			return nil, fmt.Errorf("%s: /records/key: %w", path, err)
		}
	}
	if !file.LLM.Enabled {
		return nil, fmt.Errorf("%s: /llm: no mode is on. Set llm.enabled to true", path)
	}
	for _, a := range file.Agents {
		bundle := a.Value
		if !filepath.IsAbs(bundle) {
			bundle = filepath.Join(filepath.Dir(path), bundle)
		}
		s.agents = append(s.agents, served{name: a.Name, path: bundle})
	}
	return s, nil
}

// readServer reads the file of --config, or answr.yaml in the current directory.
func readServer(config string) (path string, file *spec.Server, _ error) {
	path = cmp.Or(config, serverFile)
	data, err := os.ReadFile(path)
	if err != nil {
		return "", nil, err
	}
	file, err = spec.ParseServer(data, os.LookupEnv)
	if problems, ok := errors.AsType[spec.Problems](err); ok {
		var each []error
		for _, p := range problems {
			each = append(each, fmt.Errorf("%s: %w", path, spec.Problems{p}))
		}
		return "", nil, errors.Join(each...)
	} else if err != nil {
		return "", nil, fmt.Errorf("%s: %w", path, err)
	}
	return path, file, nil
}

// address is where to listen: an IP, so that a name isn't looked up again and can't change after the check. Without a key it
// has to be this machine.
func (s *serving) address(ctx context.Context) (network, address string, err error) {
	host, port, err := net.SplitHostPort(s.listen)
	if err != nil {
		return "", "", err
	}
	var ips []netip.Addr
	if ip, literal := netip.ParseAddr(host); literal == nil {
		ips = []netip.Addr{ip.Unmap()}
	} else {
		ips, err = net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		for i := range ips {
			ips[i] = ips[i].Unmap()
		}
	}
	if err != nil {
		return "", "", fmt.Errorf("listening on %s: %w", s.listen, err)
	}
	isRemote := func(ip netip.Addr) bool { return !ip.IsLoopback() }
	if s.key.Reveal() == "" && (len(ips) == 0 || slices.ContainsFunc(ips, isRemote)) {
		return "", "", fmt.Errorf("%s: /listen: other machines can reach %s, so clients need a key. Add apiKey, or listen on 127.0.0.1:%s",
			s.file, s.listen, port)
	}
	// As net.Listen does, IPv4 when there is one. With "tcp", Go would also listen on IPv6 for 0.0.0.0.
	if i := slices.IndexFunc(ips, netip.Addr.Is4); i >= 0 {
		return "tcp4", net.JoinHostPort(ips[i].String(), port), nil
	}
	return "tcp", net.JoinHostPort(ips[0].String(), port), nil
}

func (c command) listenOn(network, address string) (net.Listener, error) {
	l, err := c.listen(network, address)
	if cause, ok := errors.AsType[syscall.Errno](err); ok {
		err = cause // the rest of it has the address again

		if windows := syscall.Errno(10048); cause == syscall.EADDRINUSE || cause == windows {
			_, port, _ := net.SplitHostPort(address)
			err = fmt.Errorf("another program uses port %s. Stop it first", port)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("listening on %s: %w", address, err)
	}
	return l, nil
}

// prepare reads the bundle of an agent and checks it, and logs the tools that can't be called.
func (s *serving) prepare(a *served, log *slog.Logger) error {
	fail := func(err error) error { return fmt.Errorf("agent %q: %w", a.name, err) }
	if _, err := os.Stat(a.path); err != nil && s.file != "" {
		// The path isn't shown: when apiKey is under agents by mistake, it is the key.
		return fail(fmt.Errorf("there is no bundle at the path that %s gives it", s.file))
	}
	var err error
	if a.bundle, err = cli.OpenBundle(a.path); err != nil {
		return fail(err)
	}
	graph := a.bundle.Graph
	if a.rules != "" {
		for _, name := range slices.Sorted(maps.Keys(graph.Tools)) {
			if graph.Tools[name].HTTP != nil { // or it would say that it booked, and book nothing
				return fail(fmt.Errorf("the tool %q has its own http, and %s would answer for it. Take the file away to call the real service, or the http out to pretend",
					name, a.rules))
			}
		}
		rules, err := readRules(a.rules, graph)
		if err != nil {
			return fail(err)
		}
		if a.fakes, err = fake.Start(); err != nil {
			return fail(err)
		}
		a.fakes.Tools.Set(fake.Behavior[fake.Rule]{Script: rules})
		graph = cli.OnFakes(graph, a.fakes.Tools)
	}
	if a.tools, err = tools.New(graph, s.names); err == nil {
		err = cli.Check(a.bundle, a.tools)
	}
	if err != nil {
		return fail(fmt.Errorf("%s: %w", a.path, err))
	}
	uncallable := a.tools.Uncallable()
	for _, name := range slices.Sorted(maps.Keys(uncallable)) {
		reason := fmt.Errorf("tool %q: %w", name, uncallable[name])
		if s.file != "" && !errors.Is(reason, tools.ErrNoHTTP) {
			return fail(reason)
		}
		log.Warn("a tool can't be called", "agent", a.name, "reason", reason)
	}
	return nil
}

func (s *serving) engine(m cli.Model, log *slog.Logger, sender *record.Sender) (*engine.Engine, error) {
	var agents []engine.Agent
	for _, a := range s.agents {
		agent, err := session.Load(a.bundle, m, a.tools, a.llm)
		if err != nil {
			return nil, fmt.Errorf("agent %q: %s: %w", a.name, a.path, err)
		}
		agents = append(agents, engine.Agent{Name: a.name, Agent: agent, Speech: a.speech, Bundle: a.bundle})
	}
	var send func(record.VCon)
	if sender != nil {
		send = sender.Send
	}
	return engine.New(agents, engine.Options{
		Record: send,
		Seed:   time.Now().UnixNano(), Log: log, Key: s.key,
		// Calls are forgotten in a restart, and a client can use their keys again. Without this, a service would take a new
		// booking for one that it already did.
		CallID: func(key string) string {
			id := make([]byte, 4)
			rand.Read(id) // never fails
			return fmt.Sprintf("%s-%x", key, id)
		},
	})
}

func (s *serving) agentNames() []string {
	var names []string
	for _, a := range s.agents {
		names = append(names, a.name)
	}
	return names
}
