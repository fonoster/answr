package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/fonoster/answr/internal/cli"
	"github.com/fonoster/answr/nlu/onnx"
)

const setupUsage = `Usage: answr setup [--no-cache]

Downloads what every agent needs, once: the matching model, from Hugging Face, and ONNX Runtime, which runs it, from
GitHub. That is 265 MB on Linux, 291 MB on a Mac and 349 MB on Windows. It checks each file, and downloads only what is
missing or wrong. A download that stopped goes on from where it was. Everything goes to .cache/answr in your home folder, or
to $ANSWR_CACHE. No other command downloads anything. In a terminal it asks before it starts.

Flags:
  --no-cache   Download all of it again. Each file is replaced once its new copy is complete and right
`

func (c command) setup(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("setup", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // cli.Exit shows the error and the usage
	again := flags.Bool("no-cache", false, "")
	others, err := cli.Parse(flags, args)
	if err == nil && len(others) > 0 {
		err = errors.New("setup takes only flags")
	}
	if err != nil {
		return cli.Misuse(err, setupUsage)
	}
	list, say, next := onnx.Missing, "Answr needs these files, once. They", "To go on, run: %s setup"
	if *again {
		list, say, next = onnx.All, "Answr will download all of its files again. They", "To start over, run: %s setup --no-cache"
	}
	needed, err := list()
	if err != nil {
		return err
	}
	if files := needed.String(); files != "" {
		fmt.Fprintf(c.out, "%s go to %s\n%s", say, needed.Dir, files)
		if !c.agrees() {
			return errors.New("nothing was downloaded")
		}
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM) // so that it says how to go on
	defer stop()
	if err := needed.Get(ctx, c.out); errors.Is(err, onnx.ErrStopped) {
		return fmt.Errorf("%w. "+next, err, cli.Command())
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
		info, err := f.Stat()
		if err != nil || info.Mode()&os.ModeCharDevice == 0 {
			return true
		}
		if null, err := os.Stat(os.DevNull); err == nil && os.SameFile(info, null) { // it looks like a terminal
			return true
		}
	}
	fmt.Fprint(c.out, "Download them? [Y/n] ")
	answer, err := bufio.NewReader(c.in).ReadString('\n')
	if err != nil { // Ctrl-D
		fmt.Fprintln(c.out)
		return false
	}
	answer = strings.ToLower(strings.TrimSpace(answer))
	return answer == "" || answer == "y" || answer == "yes"
}
