// Package cli has what the commands share.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"
	_ "time/tzdata" // a machine may have no time zones

	"github.com/fonoster/answr/nlu"
	"github.com/fonoster/answr/nlu/onnx"
	"github.com/fonoster/answr/providers/fake"
	"github.com/fonoster/answr/session"
	"github.com/fonoster/answr/spec"
)

type misuse struct {
	error
	usage string
}

// Misuse is a mistake in the arguments, or flag.ErrHelp. Exit shows the usage for both.
func Misuse(err error, usage string) error { return misuse{err, usage} }

// Exit shows how a command ended, and gives its exit code: 0, 1 for an error, or 2 for misuse.
func Exit(name string, err error, out, errOut io.Writer) int {
	wrong, misused := errors.AsType[misuse](err)
	switch {
	case err == nil:
		return 0
	case !misused:
		fmt.Fprintf(errOut, "%s: %v\n", name, err)
		return 1
	case wrong.error == flag.ErrHelp:
		fmt.Fprint(out, wrong.usage)
		return 0
	}
	fmt.Fprintf(errOut, "%v\n\n%s", err, wrong.usage)
	return 2
}

// Model is the matching model.
type Model interface {
	nlu.Embedder
	Close() error
}

// OpenModel opens the model that answr setup downloaded.
func OpenModel() (Model, error) {
	files, err := onnx.Cached()
	if errors.Is(err, onnx.ErrMissing) {
		return nil, fmt.Errorf("%w. To download it, once, run: %s setup", err, Command())
	} else if err != nil {
		return nil, err
	}
	return onnx.Open(files)
}

// Parse parses flags wherever they are among the arguments, and gives the other arguments. The flag package alone stops
// at the first one that isn't a flag.
func Parse(flags *flag.FlagSet, args []string) ([]string, error) {
	var others []string
	for {
		if err := flags.Parse(args); err != nil {
			return nil, err
		}
		if flags.NArg() == 0 {
			return others, nil
		}
		others = append(others, flags.Arg(0))
		args = flags.Args()[1:]
	}
}

// OpenBundle reads a bundle from a .answr file or from a directory with its files.
func OpenBundle(path string) (*spec.Bundle, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	var b *spec.Bundle
	if info.IsDir() {
		b, err = spec.ReadBundleDir(os.DirFS(path))
	} else {
		var data []byte
		if data, err = os.ReadFile(path); err != nil {
			return nil, err
		}
		b, err = spec.ReadBundle(data)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return b, nil
}

// AgentName is the name of the agent at a path: its last part, without .answr.
func AgentName(path string) (string, error) {
	whole, err := filepath.Abs(path) // "." has no name
	return strings.TrimSuffix(filepath.Base(whole), ".answr"), err
}

// Check finds what is wrong in a bundle before the model loads, all but one thing: that it was made for that model.
func Check(b *spec.Bundle, t session.Tools) error {
	agent, err := session.Load(b, claimed(b.Manifest.NLU.Model), t, nil)
	if err == nil {
		_, err = agent.Today(time.Now())
	}
	return err
}

// claimed stands in for the model that a bundle names.
type claimed spec.MatchModel

func (c claimed) Model() spec.MatchModel { return spec.MatchModel(c) }

func (claimed) Embed(context.Context, string) ([]float32, error) {
	return nil, errors.New("the matching model isn't loaded")
}

// OnFakes is a copy of a graph where the fakes answer every tool, also one with an http of its own.
func OnFakes(g *spec.Graph, t *fake.Tools) *spec.Graph {
	out := *g
	out.Tools = maps.Clone(g.Tools)
	for name, tool := range out.Tools {
		tool.HTTP = t.HTTP(name)
		out.Tools[name] = tool
	}
	return &out
}
