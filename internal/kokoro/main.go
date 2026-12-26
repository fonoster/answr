// Command kokoro copies an agent, with everything that it says recorded by Kokoro. It is for the ready-made agents of a release:
// go run ./internal/kokoro <directory of the agent> <new directory> <directory that keeps the recordings>
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/fonoster/answr/compiler"
	"github.com/fonoster/answr/core"
	"github.com/fonoster/answr/internal/jsonpatch"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/spec"
)

const (
	voice    = "kokoro/af_heart"
	maxTexts = 1000 // as for the compiler: a line with more isn't recorded
	maxWays  = 80   // recordings for the other wordings of one line: one more for each day and time
)

// varied are the lines with values that keep more than one wording, as nearly every call hears them. Each wording is a recording
// for every day and time, up to 10 MB, and the agent is part of a download. Lines without values keep all of theirs.
var varied = []string{"book_visit.do_book_visit.booked", "book_visit.check_availability.open", "book_visit.check_availability.full"}

func main() {
	if len(os.Args) != 4 {
		fmt.Fprintln(os.Stderr, "usage: kokoro <agent> <new directory> <directory of the recordings>")
		os.Exit(2)
	}
	if err := copyAgent(os.Args[1], os.Args[2], os.Args[3]); err != nil {
		fmt.Fprintln(os.Stderr, "kokoro:", err)
		os.Exit(1)
	}
}

func copyAgent(from, to, clips string) error {
	s := &compiler.Source{Files: map[string][]byte{}}
	for _, path := range []string{compiler.GraphPath, compiler.ExamplesPath, compiler.LivePath, compiler.SpeechPath} {
		data, err := os.ReadFile(filepath.Join(from, path))
		if err != nil {
			return err
		}
		s.Files[path] = data
	}
	// The ready-made agent has no service to call. With an http, its tools couldn't be fake.
	graph, err := spec.ParseGraph(s.Files[compiler.GraphPath])
	if err != nil {
		return err
	}
	lines, err := silent(graph)
	if err != nil {
		return err
	}
	if len(lines) > 0 {
		return fmt.Errorf("these lines can't be recorded, and a caller would hear nothing: %s", strings.Join(lines, ", "))
	}
	var changes []jsonpatch.Patch
	for name, tool := range graph.Tools {
		if tool.HTTP != nil {
			changes = append(changes, jsonpatch.Patch{Op: "remove", Path: jsontext.Pointer("/tools").AppendToken(name).AppendToken("http")})
		}
	}
	for id, line := range graph.Lines {
		if !strings.Contains(line.Text, "{") || slices.Contains(varied, id) {
			continue
		}
		for key, ways := range map[string][]spec.Way{"ways": line.Ways, "closing": line.Closing} {
			if len(ways) > 0 {
				changes = append(changes, jsonpatch.Patch{Op: "remove", Path: jsontext.Pointer("/lines").AppendToken(id).AppendToken(key)})
			}
		}
	}
	if s.Files[compiler.GraphPath], err = jsonpatch.Apply(s.Files[compiler.GraphPath], changes...); err != nil {
		return err
	}
	speech, err := spec.ParseSpeech(s.Files[compiler.SpeechPath])
	if err != nil {
		return err
	}
	speech.Voice = voice // recordings have to be in the voice of the agent
	if s.Files[compiler.SpeechPath], err = json.Marshal(speech); err != nil {
		return err
	}
	k, err := start(clips)
	if err != nil {
		return err
	}
	v := &compiler.Voice{Name: voice, TTS: k, Dir: clips, Ways: maxWays}
	if err := errors.Join(v.Record(context.Background(), s), k.stop()); err != nil {
		return err
	}
	if v.Recorded < v.Texts {
		return fmt.Errorf("only %d of %d texts fit in the bundle", v.Recorded, v.Texts)
	}
	fmt.Printf("%d recordings, %d of them new\n", v.Recorded, v.Asked)
	for path, data := range s.Files {
		path = filepath.Join(to, path)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, data, 0o644)); err != nil {
			return err
		}
	}
	return nil
}

// silent are the lines that can't be recorded, because they have a value that can be anything, such as a name, or too many of them.
// One that is only a case of other lines is fine: a voice with only recordings leaves it out, as in core.OnlyRecorded.
func silent(g *spec.Graph) ([]string, error) {
	bare := *g
	bare.Lines = maps.Clone(g.Lines)
	cases := map[string]bool{}
	for id, line := range g.Lines {
		for _, c := range line.Cases {
			cases[c.Line] = true
		}
		line.Cases = nil
		bare.Lines[id] = line
	}
	uses, err := json.Marshal(bare)
	if err != nil {
		return nil, err
	}
	var lines []string
	for _, id := range slices.Sorted(maps.Keys(g.Lines)) {
		onlyCase := cases[id] && !bytes.Contains(uses, []byte(`:"`+id+`"`))
		if core.Texts(g, id, maxTexts) == nil && !onlyCase {
			lines = append(lines, id)
		}
	}
	return lines, nil
}

// kokoro is kokoro.py: a text goes in as a line of JSON, and its sound comes out as PCM after its size.
type kokoro struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
}

func start(clips string) (*kokoro, error) {
	cmd := exec.Command("uv", "run", "internal/kokoro/kokoro.py", clips)
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	return &kokoro{cmd, in, bufio.NewReader(out)}, cmd.Start()
}

func (k *kokoro) stop() error {
	k.in.Close()
	return k.cmd.Wait()
}

func (k *kokoro) Speak(_ context.Context, s providers.Speech) (io.ReadCloser, error) {
	line, err := json.Marshal(s.Text)
	if err != nil {
		return nil, err
	}
	if _, err := k.in.Write(append(line, '\n')); err != nil {
		return nil, err
	}
	var size uint32
	if err := binary.Read(k.out, binary.LittleEndian, &size); err != nil {
		return nil, err
	}
	pcm := make([]byte, size)
	_, err = io.ReadFull(k.out, pcm)
	return io.NopCloser(bytes.NewReader(pcm)), err
}
