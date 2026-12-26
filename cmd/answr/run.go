package main

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fonoster/answr/evals"
	"github.com/fonoster/answr/internal/cli"
	"github.com/fonoster/answr/notes"
	"github.com/fonoster/answr/session"
	"github.com/fonoster/answr/spec"
)

const runUsage = `Usage: answr run <bundle> [<agent file>]

Talks to an agent: type what the caller says, one sentence on each line. Ctrl-D ends the call. The bundle is a .answr
file, or a directory with its files. The conversation goes to stdout. What the agent understood and what its tools
answered go to stderr.

An agent with tools needs its agent file too. No tool runs: each answers what evals.toolResults in that file says.
`

func (c command) talk(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("run", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // run shows the error and the usage
	paths, err := cli.Parse(flags, args)
	switch {
	case err != nil:
		return cli.Misuse(err, runUsage)
	case len(paths) == 0 || len(paths) > 2:
		return cli.Misuse(fmt.Errorf("run takes one bundle and its agent file, not %d arguments", len(paths)), runUsage)
	}

	b, err := cli.OpenBundle(paths[0])
	if err != nil {
		return err
	}
	tools, err := pretendTools(b, strings.Join(paths[1:], ""))
	if err != nil {
		return err
	}
	m, err := c.open()
	if err != nil {
		return err
	}
	defer m.Close()
	agent, err := session.Load(b, m, nil)
	if err != nil {
		return err
	}
	return c.converse(ctx, agent, tools)
}

// pretendTools gives the tools of a bundle that answer from evals.toolResults of its agent file. path can be "" when it has no tools.
func pretendTools(b *spec.Bundle, path string) (evals.Tools, error) {
	if path == "" {
		if len(b.Graph.Tools) > 0 {
			return nil, errors.New("this agent has tools. Name its agent file too: what they answer is in its evals.toolResults")
		}
		return evals.Pretend(b.Graph, nil)
	}
	agent, err := agentOf(b, path)
	if err != nil {
		return nil, err
	}
	tools, err := evals.Pretend(b.Graph, agent.Evals.ToolResults)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return tools, nil
}

// agentOf reads the agent file of a bundle.
func agentOf(b *spec.Bundle, path string) (*spec.Agent, error) {
	source, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	agent, err := spec.ParseAgent(source)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	if agent.Name != b.Graph.Agent.Name {
		return nil, fmt.Errorf("%s is for the agent %q, and the bundle has %q", filepath.Base(path), agent.Name, b.Graph.Agent.Name)
	}
	return agent, nil
}

// converse runs one call, until the agent ends it or the input does.
func (c command) converse(ctx context.Context, a *session.Agent, tools evals.Tools) error {
	now := time.Now()
	date, err := a.Today(now)
	if err != nil {
		return err
	}
	p := printer{c.out, c.err, map[string]spec.Call{}}
	s, _, err := a.Start(ctx, session.Options{
		Date:  date,
		Seed:  now.UnixNano(),
		Tools: tools,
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
