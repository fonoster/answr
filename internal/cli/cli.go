// Package cli has what the commands share.
package cli

import (
	"flag"
	"fmt"
	"maps"
	"os"

	"github.com/fonoster/answr/providers/fake"
	"github.com/fonoster/answr/spec"
)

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
