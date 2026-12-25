package main

import (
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
