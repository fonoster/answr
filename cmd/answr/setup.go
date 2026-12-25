package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/fonoster/answr/internal/cli"
	"github.com/fonoster/answr/nlu/onnx"
)

const setupUsage = `Usage: answr setup

Downloads what every agent needs, once: the matching model, from Hugging Face, and ONNX Runtime, which runs it, from
GitHub. That is 265 MB on Linux, 291 MB on a Mac and 349 MB on Windows. It checks each file, and downloads only what is
missing or wrong. Everything goes to .cache/answr in your home folder, or to $ANSWR_CACHE. No other command downloads
anything.
`

func (c command) setup(ctx context.Context, args []string) error {
	if len(args) > 0 {
		if args[0] == "-h" || args[0] == "-help" || args[0] == "--help" {
			return cli.Misuse(flag.ErrHelp, setupUsage)
		}
		return cli.Misuse(errors.New("setup takes no arguments"), setupUsage)
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM) // so that it still deletes what it has of a file
	defer stop()
	if err := onnx.Setup(ctx, c.out); err != nil {
		return err
	}
	// A library of the system may be missing, and here is the best place to hear of it.
	m, err := c.open()
	if err != nil {
		return err
	}
	fmt.Fprintln(c.out, "Answr is ready")
	return m.Close()
}
