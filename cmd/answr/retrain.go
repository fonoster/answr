package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/fonoster/answr/compiler"
	"github.com/fonoster/answr/internal/cli"
	"github.com/fonoster/answr/internal/limit"
	"github.com/fonoster/answr/spec"
)

const retrainUsage = `Usage: answr retrain <directory> -o <file>

Trains the matcher of an agent from its phrasings, and writes a whole bundle. It uses no LLM and no network.
It reads only graph.json, nlu/examples.json and, if they are there, live.json, speech.json and speech/ from the directory.
To change a bundle, unzip it, edit one of them, and retrain the directory.

Flags:
  -o <file>   The .answr file to write. One that is already there is replaced
`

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

	source, err := readSource(dirs[0])
	if err != nil {
		return err
	}
	return c.pack(ctx, source, *out)
}

// pack trains the classifier, writes the bundle and says what is in it.
func (c command) pack(ctx context.Context, s *compiler.Source, path string) error {
	m, err := c.open()
	if err != nil {
		return err
	}
	defer m.Close()
	data, err := s.Pack(ctx, m)
	if err != nil {
		return err
	}
	written, err := spec.ReadBundle(data)
	if err != nil {
		return err
	}
	if err := replaceFile(path, data); err != nil {
		return err
	}
	phrasings := 0
	for _, p := range s.Examples {
		phrasings += len(p.Train) + len(p.Check)
	}
	fmt.Fprintf(c.out, "%s: %d intents, %d phrasings, %s\n", path, len(s.Examples), phrasings, written.Digest)
	return nil
}

func readSource(dir string) (*compiler.Source, error) {
	files := map[string][]byte{}
	for _, path := range []string{compiler.GraphPath, compiler.ExamplesPath, compiler.LivePath, compiler.SpeechPath} {
		data, err := readJSON(dir, path)
		if (path == compiler.LivePath || path == compiler.SpeechPath) && errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, err
		}
		files[path] = data
	}
	if err := readClips(dir, files); err != nil {
		return nil, err
	}
	return compiler.Read(files)
}

// readClips adds the recordings that speech/index.json names, when there is one.
func readClips(dir string, files map[string][]byte) error {
	index, err := readJSON(dir, compiler.ClipsPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	r, err := spec.ParseRecordings(index)
	if err != nil {
		return fmt.Errorf("%s: %w", compiler.ClipsPath, err)
	}
	files[compiler.ClipsPath] = index
	for id := range r.Clips {
		if files[spec.ClipPath(id)], err = readPart(dir, spec.ClipPath(id), limit.ClipSize); err != nil {
			return err
		}
	}
	return nil
}

// readJSON reads a file with the limit it has in a bundle.
func readJSON(dir, path string) ([]byte, error) { return readPart(dir, path, limit.JSONSize) }

func readPart(dir, path string, most int) ([]byte, error) {
	f, err := os.Open(filepath.Join(dir, path))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return limit.Read(f, path, most)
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
