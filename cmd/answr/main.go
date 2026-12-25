// Command answr makes and runs .answr bundles.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"time"

	"github.com/fonoster/answr/internal/cli"
)

const usage = `Usage: answr <command>

Commands:
  setup     Download the matching model, once, before anything else
  compile   Make a bundle from an agent file
  run       Talk to an agent in the terminal
  eval      Run the scripted calls of an agent
  retrain   Train the matcher of an agent from its phrasings, and write a bundle
  serve     Serve agents over HTTP, as OpenAI's Chat Completions

Run "answr <command> -h" for the flags of one, and "answr --version" for the version.
`

// version is the tag of a release. .scripts/release.sh sets it.
var version = "built from source"

func main() {
	c := command{in: os.Stdin, out: os.Stdout, err: os.Stderr, open: cli.OpenModel, listen: net.Listen, patience: 20 * time.Second}
	os.Exit(c.run(context.Background(), os.Args[1:]))
}

// command is what a run of answr has around it, so tests can replace all of it.
type command struct {
	in       io.Reader
	out, err io.Writer
	open     func() (cli.Model, error) // the matching model

	// For serve.
	listen   func(network, address string) (net.Listener, error)
	patience time.Duration // with the turns that run when it is stopped
	// addresses are where to reach the providers that Answr knows, by name. Without one it is their own.
	addresses map[string]string
}

// errSaid ends with exit code 1 when the output already says what went wrong.
var errSaid = errors.New("the output says it")

// run gives the exit code.
func (c command) run(ctx context.Context, args []string) int {
	err := c.dispatch(ctx, args)
	if err == errSaid {
		return 1
	}
	return cli.Exit("answr", err, c.out, c.err)
}

func (c command) dispatch(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return cli.Misuse(errors.New("a command is needed"), usage)
	}
	switch args[0] {
	case "setup":
		return c.setup(ctx, args[1:])
	case "compile":
		return c.compile(ctx, args[1:])
	case "run":
		return c.talk(ctx, args[1:])
	case "eval":
		return c.eval(ctx, args[1:])
	case "retrain":
		return c.retrain(ctx, args[1:])
	case "serve":
		return c.serve(ctx, args[1:])
	case "-version", "--version":
		fmt.Fprintf(c.out, "answr %s\n", version)
		return nil
	case "-h", "-help", "--help":
		return cli.Misuse(flag.ErrHelp, usage)
	}
	return cli.Misuse(fmt.Errorf("unknown command %q", args[0]), usage)
}
