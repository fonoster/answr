package main

import (
	"os"
	"strings"
	"testing"

	"github.com/fonoster/answr/internal/cli"
)

func TestSetupAndVersion(t *testing.T) {
	for _, c := range []struct {
		args []string
		code int
		out  string
		err  string
	}{
		{args: []string{"--version"}, out: "answr built from source\n"},
		{args: []string{"setup", "-h"}, out: setupUsage},
		{args: []string{"setup", "now"}, code: 2, err: "setup takes no arguments"},
	} {
		t.Run(strings.Join(c.args, " "), func(t *testing.T) {
			got := run(t, cli.OpenModel, c.args...)
			if got.code != c.code || got.out != c.out || !strings.HasPrefix(got.err, c.err) {
				t.Errorf("got %+v", got)
			}
		})
	}
}

func TestSetupAsks(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ANSWR_CACHE", dir)
	got := runTyping(t, "n\n", cli.OpenModel, "setup")
	for _, want := range []string{"They go to " + dir, "the matching model    235 MB", "in all", "Download them? [Y/n] "} {
		if !strings.Contains(got.out, want) {
			t.Errorf("%q isn't in %q", want, got.out)
		}
	}
	if left, err := os.ReadDir(dir); got.code != 1 || got.err != "answr: nothing was downloaded\n" || err != nil || len(left) != 0 {
		t.Errorf("after a no: got %+v, and %v is there", got, left)
	}
}

func TestModelSetupAgain(t *testing.T) {
	if os.Getenv("ANSWR_MODEL_TESTS") != "1" {
		t.Skip("set ANSWR_MODEL_TESTS=1 to run it with the real model")
	}
	if got := run(t, cli.OpenModel, "setup"); got.code != 0 || got.out != "Answr is ready\n" {
		t.Errorf("got %+v", got)
	}
}
