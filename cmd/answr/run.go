package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fonoster/answr/internal/cli"
	"github.com/fonoster/answr/notes"
	"github.com/fonoster/answr/providers/fake"
	"github.com/fonoster/answr/providers/tools"
	"github.com/fonoster/answr/session"
	"github.com/fonoster/answr/spec"
)

const runUsage = `Usage: answr run <bundle> --tools <file>

Talks to an agent: type what the caller says, one sentence on each line. Ctrl-D ends the call. The bundle is a .answr
file, or a directory with its files. The conversation goes to stdout. What the agent understood and what its tools
answered go to stderr.

Flags:
  --tools <file>   What the tools of the agent answer, as in docs/FAKES.md. No real service is called. An agent with
                   tools needs it
`

func (c command) talk(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("run", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // run shows the error and the usage
	rulesPath := flags.String("tools", "", "")
	bundles, err := cli.Parse(flags, args)
	switch {
	case err != nil:
		return cli.Misuse(err, runUsage)
	case len(bundles) != 1:
		return cli.Misuse(fmt.Errorf("run takes one bundle, not %d", len(bundles)), runUsage)
	}

	b, err := cli.OpenBundle(bundles[0])
	if err != nil {
		return err
	}
	return c.withFakes(b, *rulesPath, func(m cli.Model, t session.Tools) error {
		agent, err := session.Load(b, m, t, nil)
		if err != nil {
			return err
		}
		return c.converse(ctx, agent)
	})
}

// withFakes does something with the matching model, and with fake tools that answer from a file of rules.
func (c command) withFakes(b *spec.Bundle, rulesPath string, do func(cli.Model, session.Tools) error) error {
	// Everything that can be wrong is found before the model loads, which takes a while.
	rules, err := readRules(rulesPath, b.Graph)
	if err != nil {
		return err
	}
	return onFakes(b.Graph, rules, func(t session.Tools) error {
		m, err := c.open()
		if err != nil {
			return err
		}
		defer m.Close()
		return do(m, t)
	})
}

// onFakes does something with fake tools that answer by rules.
func onFakes(g *spec.Graph, rules []fake.Rule, do func(session.Tools) error) error {
	fakes, err := fake.Start()
	if err != nil {
		return err
	}
	defer fakes.Close()
	fakes.Tools.Set(fake.Behavior[fake.Rule]{Script: rules})
	runner, err := tools.New(cli.OnFakes(g, fakes.Tools), nil)
	if err != nil {
		return err
	}
	return do(runner)
}

func readRules(path string, g *spec.Graph) ([]fake.Rule, error) {
	if path == "" {
		if len(g.Tools) > 0 {
			return nil, errors.New("this agent has tools. Say what they answer with --tools <file>")
		}
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	name := filepath.Base(path)
	rules, err := fake.LoadRules(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	for _, rule := range rules {
		tool, ok := g.Tools[rule.Tool]
		if !ok {
			return nil, fmt.Errorf("%s: the agent has no tool %q", name, rule.Tool)
		}
		if _, ok := tool.Outcomes.Get(rule.Outcome); !ok && rule.Outcome != "" {
			return nil, fmt.Errorf("%s: the tool %q has no outcome %q", name, rule.Tool, rule.Outcome)
		}
	}
	return rules, nil
}

// converse runs one call, until the agent ends it or the input does.
func (c command) converse(ctx context.Context, a *session.Agent) error {
	now := time.Now()
	date, err := a.Today(now)
	if err != nil {
		return err
	}
	id := make([]byte, 4)
	rand.Read(id) // never fails
	p := printer{c.out, c.err, map[string]spec.Call{}}
	s, _, err := a.Start(ctx, session.Options{
		ID:    fmt.Sprintf("run-%x", id),
		Date:  date,
		Seed:  now.UnixNano(),
		Watch: p.step,
	})
	if err != nil {
		return err
	}
	in := bufio.NewReader(c.in)
	for s.Status() == session.Open {
		fmt.Fprint(c.out, "You: ")
		line, err := in.ReadString('\n')
		text := strings.TrimSpace(line)
		switch {
		case err != nil && err != io.EOF:
			return fmt.Errorf("reading the next sentence: %w", err)
		case text != "":
			if err := c.hear(ctx, s, text); err != nil {
				return err
			}
		case err == io.EOF:
			fmt.Fprintln(c.out)
			return nil
		}
	}
	if s.Status() == session.Handoff {
		fmt.Fprintln(c.err, "  handed off to a person")
	}
	return nil
}

// hear gives a sentence to the agent. The error is one that the session doesn't survive.
func (c command) hear(ctx context.Context, s *session.Session, text string) error {
	r, err := s.Hear(ctx, notes.Words{Text: text, Final: true})
	switch {
	case s.Status() == session.Failed:
		return err
	case err != nil:
		fmt.Fprintf(c.err, "  error: %v\n", err)
	case r.Text() == "" && s.Status() == session.Open:
		fmt.Fprintln(c.err, "  no reply: it seemed meant for someone else")
	}
	return nil
}

// printer shows each step of a call as soon as it is done.
type printer struct {
	out, err io.Writer
	calls    map[string]spec.Call // by id, to show each one with its answer
}

func (p printer) step(step session.Step) {
	switch e := step.Event.(type) {
	case spec.Heard:
		fmt.Fprintf(p.err, "  heard: %s\n", understood(e.Reading))
	case spec.ToolResult:
		call := p.calls[e.Call]
		fmt.Fprintf(p.err, "  %s %s -> %s%s\n", call.Tool, asJSON(call.Arguments), e.Outcome, detail(e, step.Err))
	}
	for _, effect := range step.Effects {
		if call, ok := effect.(spec.Call); ok {
			p.calls[call.Call] = call
		}
	}
	if said := (session.Reply{Steps: []session.Step{step}}).Text(); said != "" {
		fmt.Fprintf(p.out, "Agent: %s\n", said)
	}
}

func understood(r spec.Reading) string {
	var parts []string
	for _, i := range r.Intents {
		parts = append(parts, fmt.Sprintf("%s %.2f", i.ID, i.Confidence))
	}
	for _, v := range r.Values {
		value := v.Value
		if v.Problem != nil {
			value = *v.Problem
		}
		parts = append(parts, fmt.Sprintf("%s=%v", v.Entity, value))
	}
	return strings.Join(parts, ", ")
}

// detail is what follows the outcome of a tool: its fields, or why it failed.
func detail(r spec.ToolResult, err error) string {
	switch {
	case err != nil:
		return ": " + err.Error()
	case len(r.Fields) > 0:
		return " " + asJSON(r.Fields)
	}
	return ""
}

func asJSON(v any) string {
	data, _ := json.Marshal(v, json.Deterministic(true)) // v came from JSON
	return string(data)
}
