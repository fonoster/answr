// Command answr makes and runs .answr bundles.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	_ "time/tzdata" // a machine may have no time zones

	"github.com/fonoster/answr/nlu"
	"github.com/fonoster/answr/nlu/onnx"
)

const usage = `Usage: answr <command>

Commands:
  run       Talk to an agent in the terminal
  eval      Run the scripted calls of an agent
  retrain   Train the matcher of an agent from its phrasings, and write a bundle

Run "answr <command> -h" for the flags of one.
`

func main() {
	c := command{in: os.Stdin, out: os.Stdout, err: os.Stderr, open: openModel}
	os.Exit(c.run(context.Background(), os.Args[1:]))
}

// command is what a run of answr has around it, so tests can replace all of it.
type command struct {
	in       io.Reader
	out, err io.Writer
	open     func() (model, error) // the matching model
}

type model interface {
	nlu.Embedder
	Close() error
}

func openModel() (model, error) {
	files, err := onnx.Cached()
	if err != nil {
		return nil, err
	}
	return onnx.Open(files)
}

// misuse is a mistake in the arguments, or a call for help. Both show the usage.
type misuse struct {
	error
	usage string
}

// errSaid ends with exit code 1 when the output already says what went wrong.
var errSaid = errors.New("the output says it")

// run gives the exit code.
func (c command) run(ctx context.Context, args []string) int {
	err := c.dispatch(ctx, args)
	switch err {
	case nil:
		return 0
	case errSaid:
		return 1
	}
	wrong, ok := errors.AsType[misuse](err)
	switch {
	case !ok:
		fmt.Fprintf(c.err, "answr: %v\n", err)
		return 1
	case wrong.error == flag.ErrHelp:
		fmt.Fprint(c.out, wrong.usage)
		return 0
	}
	fmt.Fprintf(c.err, "%v\n\n%s", err, wrong.usage)
	return 2
}

func (c command) dispatch(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return misuse{errors.New("a command is needed"), usage}
	}
	switch args[0] {
	case "run":
		return c.talk(ctx, args[1:])
	case "eval":
		return c.eval(ctx, args[1:])
	case "retrain":
		return c.retrain(ctx, args[1:])
	case "-h", "-help", "--help":
		return misuse{flag.ErrHelp, usage}
	}
	return misuse{fmt.Errorf("unknown command %q", args[0]), usage}
}
