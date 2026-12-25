package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/fonoster/answr/internal/cli"
	"github.com/fonoster/answr/internal/limit"
	"github.com/fonoster/answr/nlu"
	"github.com/fonoster/answr/spec"
)

const retrainUsage = `Usage: answr retrain <directory> -o <file>

Trains the matcher of an agent from its phrasings, and writes a whole bundle. It uses no LLM and no network.
It reads only graph.json, nlu/examples.json and, if there is one, live.json from the directory. To change a
bundle, unzip it, edit one of them, and retrain the directory.

Flags:
  -o <file>   The .answr file to write. One that is already there is replaced
`

const (
	graphPath    = "graph.json"
	livePath     = "live.json"
	examplesPath = "nlu/examples.json"
	headPath     = "nlu/head.safetensors"
)

func (c command) retrain(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("retrain", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // run shows the error and the usage
	out := flags.String("o", "", "")
	dirs, err := cli.Parse(flags, args)
	switch {
	case err != nil:
		return cli.Misuse(err, retrainUsage)
	case len(dirs) != 1:
		return cli.Misuse(fmt.Errorf("retrain takes one directory, not %d", len(dirs)), retrainUsage)
	case *out == "":
		return cli.Misuse(errors.New("-o is needed: the file to write"), retrainUsage)
	}

	files, examples, err := readSource(dirs[0])
	if err != nil {
		return err
	}
	head, model, err := c.train(ctx, examples)
	if err != nil {
		return err
	}
	files[headPath] = head
	bundle, err := spec.WriteBundle(files, model)
	if err != nil {
		return err
	}
	written, err := spec.ReadBundle(bundle)
	if err != nil {
		return err
	}
	if err := replaceFile(*out, bundle); err != nil {
		return err
	}

	phrasings := 0
	for _, p := range examples {
		phrasings += len(p.Train) + len(p.Check)
	}
	fmt.Fprintf(c.out, "%s: %d intents, %d phrasings, %s\n", *out, len(examples), phrasings, written.Digest)
	return nil
}

// readSource reads what goes in a bundle as it is. It finds every mistake before the model loads, which takes a while.
func readSource(dir string) (map[string][]byte, nlu.Examples, error) {
	files := map[string][]byte{}
	for _, path := range []string{graphPath, examplesPath} {
		data, err := readJSON(dir, path)
		if err != nil {
			return nil, nil, err
		}
		files[path] = data
	}
	g, err := spec.ParseGraph(files[graphPath])
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", graphPath, err)
	}
	x, err := nlu.ReadExamples(files[examplesPath])
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", examplesPath, err)
	}
	for _, intent := range slices.Sorted(maps.Keys(g.Intents)) {
		if _, ok := x[intent]; !ok {
			return nil, nil, fmt.Errorf("%s: no phrasings for the intent %q", examplesPath, limit.Short(intent))
		}
	}
	for _, intent := range slices.Sorted(maps.Keys(x)) {
		if _, ok := g.Intents[intent]; !ok && intent != spec.OffMap {
			return nil, nil, fmt.Errorf("%s: the intent %q isn't in %s", examplesPath, limit.Short(intent), graphPath)
		}
	}
	switch live, err := readJSON(dir, livePath); {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, nil, err
	default:
		if _, err := spec.ParseLive(live); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", livePath, err)
		}
		files[livePath] = live
	}
	return files, x, nil
}

// readJSON reads a file with the limit it has in a bundle.
func readJSON(dir, path string) ([]byte, error) {
	f, err := os.Open(filepath.Join(dir, path))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return limit.Read(f, path, limit.JSONSize)
}

func (c command) train(ctx context.Context, x nlu.Examples) (head []byte, _ spec.MatchModel, _ error) {
	m, err := c.open()
	if err != nil {
		return nil, spec.MatchModel{}, err
	}
	defer m.Close()
	h, err := nlu.Train(ctx, m, x)
	if err != nil {
		return nil, spec.MatchModel{}, err
	}
	head, err = h.Bytes()
	return head, m.Model(), err
}

// replaceFile writes a file under another name and then renames it, so nobody ever sees half of it.
func replaceFile(path string, data []byte) (err error) {
	f, err := os.CreateTemp(filepath.Dir(path), ".answr-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.Remove(f.Name())
		}
	}()
	_, err = f.Write(data)
	// CreateTemp lets only its owner read the file.
	if err := errors.Join(err, f.Chmod(0o644), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
