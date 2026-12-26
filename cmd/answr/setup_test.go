package main

import (
	"errors"
	"os"
	"path/filepath"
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
		{args: []string{"setup", "now"}, code: 2, err: "setup takes only flags"},
		{args: []string{"setup", "--cache"}, code: 2, err: "flag provided but not defined: -cache"},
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

// Ctrl-D is a no. In CI, where nothing can be typed, nobody is asked.
func TestSetupAtTheEndOfTheInput(t *testing.T) {
	t.Setenv("ANSWR_CACHE", t.TempDir())
	if got := runTyping(t, "", cli.OpenModel, "setup"); got.code != 1 || got.err != "answr: nothing was downloaded\n" {
		t.Errorf("after Ctrl-D: got %+v", got)
	}
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	var out strings.Builder
	if !(command{in: null, out: &out}).agrees() || out.Len() > 0 {
		t.Errorf("without a terminal: it asked %q", out.String())
	}
}

func TestSetupNoCacheAsks(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ANSWR_CACHE", dir)
	for _, name := range []string{"model_optimized.onnx", "model_optimized.onnx.part"} {
		if err := errors.Join(os.MkdirAll(filepath.Join(dir, "minilm"), 0o755),
			os.WriteFile(filepath.Join(dir, "minilm", name), []byte("old"), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	got := runTyping(t, "n\n", cli.OpenModel, "setup", "--no-cache")
	for _, want := range []string{"all of its files again. They go to " + dir, "the matching model    235 MB", "Download them? [Y/n] "} {
		if !strings.Contains(got.out, want) {
			t.Errorf("%q isn't in %q", want, got.out)
		}
	}
	left, err := os.ReadDir(filepath.Join(dir, "minilm"))
	if got.code != 1 || got.err != "answr: nothing was downloaded\n" || err != nil || len(left) != 2 {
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
