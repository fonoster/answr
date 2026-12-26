package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/fonoster/answr/compiler"
	"github.com/fonoster/answr/evals"
	"github.com/fonoster/answr/internal/cli"
	"github.com/fonoster/answr/session"
)

const evalUsage = `Usage: answr eval <bundle> <agent file>

Runs the scripted calls in the evals.scenarios of an agent file, and says which ones pass. It uses no LLM and no network.
The bundle is a .answr file, or a directory with its files. The exit code is 1 when a call fails.

No tool runs: each answers what evals.toolResults in the agent file says, or the result that a turn of the call gives it.
`

func (c command) eval(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("eval", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // run shows the error and the usage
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
	agent, err := agentOf(b, paths[1])
	if err != nil {
		return err
	}
	today, err := session.New(b.Graph, nil).Today(time.Now())
	if err != nil {
		return err
	}
	// Everything that can be wrong is found before the model loads, which takes a while.
	if err := evals.Check(agent.Evals); err != nil {
		return err
	}
	if _, err := evals.Pretend(b.Graph, agent.Evals.ToolResults); err != nil {
		return err
	}
	m, err := c.open()
	if err != nil {
		return err
	}
	defer m.Close()
	results, err := evals.Scenarios(ctx, b, m, agent.Evals, today)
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
