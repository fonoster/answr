package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/fonoster/answr/compiler"
	"github.com/fonoster/answr/evals"
	"github.com/fonoster/answr/internal/cli"
	"github.com/fonoster/answr/session"
	"github.com/fonoster/answr/spec"
)

const evalUsage = `Usage: answr eval <bundle> <agent file> --tools <file>

Runs the scripted calls in the evals.scenarios of an agent file, and says which ones pass. It uses no LLM and no network.
The bundle is a .answr file, or a directory with its files. The exit code is 1 when a call fails.

Flags:
  --tools <file>   What the tools of the agent answer, as in docs/FAKES.md. No real service is called. An agent with
                   tools needs it
`

func (c command) eval(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("eval", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // run shows the error and the usage
	rulesPath := flags.String("tools", "", "")
	paths, err := cli.Parse(flags, args)
	switch {
	case err != nil:
		return cli.Misuse(err, evalUsage)
	case len(paths) != 2:
		return cli.Misuse(fmt.Errorf("eval takes one bundle and one agent file, not %d arguments", len(paths)), evalUsage)
	}
	b, err := cli.OpenBundle(paths[0])
	if err != nil {
		return err
	}
	source, err := os.ReadFile(paths[1])
	if err != nil {
		return err
	}
	agent, err := spec.ParseAgent(source)
	if err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(paths[1]), err)
	}
	if agent.Name != b.Graph.Agent.Name {
		return fmt.Errorf("%s is for the agent %q, and the bundle has %q", filepath.Base(paths[1]), agent.Name, b.Graph.Agent.Name)
	}
	today, err := session.New(b.Graph, nil, nil).Today(time.Now())
	if err != nil {
		return err
	}

	var results []evals.Result
	err = c.withFakes(b, *rulesPath, func(m cli.Model, t session.Tools) error {
		results, err = evals.Scenarios(ctx, b, m, t, agent.Evals, today)
		return err
	})
	if err != nil {
		return err
	}
	if n := len(agent.Evals.Simulations); n > 0 {
		fmt.Fprintf(c.err, "evals.simulations is not supported yet: %d weren't run\n", n)
	}
	return c.report(results)
}

func (c command) failed(r evals.Result) {
	fmt.Fprintf(c.out, "FAIL  %s\n      heard     %s\n      expected  %s\n      got       %s\n",
		r.Ref, r.Failure.Heard, r.Failure.Expected, r.Failure.Got)
}

func (c command) report(results []evals.Result) error {
	for _, r := range results {
		if r.Failure == nil {
			fmt.Fprintf(c.out, "ok    %s\n", r.Ref)
			continue
		}
		c.failed(r)
	}
	passed := compiler.Passed(results)
	fmt.Fprintf(c.out, "%d of %d passed\n", passed, len(results))
	if passed < len(results) {
		return errSaid
	}
	return nil
}
