package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/fonoster/answr/internal/cli"
	"github.com/fonoster/answr/nlu/onnx"
)

const setupUsage = `Usage: answr setup

Downloads what every agent needs, once: the matching model, from Hugging Face, and ONNX Runtime, which runs it, from
GitHub. That is 265 MB on Linux, 291 MB on a Mac and 349 MB on Windows. It checks each file, and downloads only what is
missing or wrong. Everything goes to .cache/answr in your home folder, or to $ANSWR_CACHE. No other command downloads
anything. In a terminal it asks before it starts.
`

func (c command) setup(ctx context.Context, args []string) error {
	if len(args) > 0 {
		if args[0] == "-h" || args[0] == "-help" || args[0] == "--help" {
			return cli.Misuse(flag.ErrHelp, setupUsage)
		}
		return cli.Misuse(errors.New("setup takes no arguments"), setupUsage)
	}
	missing, err := onnx.Missing()
	if err != nil {
		return err
	}
	if list := missing.String(); list == "" {
		fmt.Fprintf(c.out, "Everything is already in %s\n", missing.Dir)
	} else {
		fmt.Fprintf(c.out, "Answr needs these files, once. They go to %s\n%s", missing.Dir, list)
		if !c.agrees() {
			return errors.New("nothing was downloaded")
		}
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM) // so that it still deletes what it has of a file
	defer stop()
	if err := missing.Get(ctx, c.out); errors.Is(err, onnx.ErrStopped) {
		return fmt.Errorf("%w. To go on, run: %s setup", err, cli.Command())
	} else if err != nil {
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

// agrees asks to go on. Where nobody can answer, as in CI, it is yes.
func (c command) agrees() bool {
	if f, ok := c.in.(*os.File); ok {
		if info, err := f.Stat(); err != nil || info.Mode()&os.ModeCharDevice == 0 {
			return true
		}
	}
	fmt.Fprint(c.out, "Download them? [Y/n] ")
	answer, err := bufio.NewReader(c.in).ReadString('\n')
	if err != nil { // such as from /dev/null, which looks like a terminal
		fmt.Fprintln(c.out)
		return true
	}
	answer = strings.ToLower(strings.TrimSpace(answer))
	return answer == "" || answer == "y" || answer == "yes"
}
