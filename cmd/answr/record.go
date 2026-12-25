package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/fonoster/answr/compiler"
	"github.com/fonoster/answr/spec"
)

// recorder is what records an agent, or nil when it is text only. It finds the voice as serve does.
func (c command) recorder(a *spec.Agent, path, config string, paid bool) (*compiler.Voice, error) {
	name := filepath.Base(path)
	if a.Call.STT == "" || a.Call.Voice == "" {
		if a.Call.STT != a.Call.Voice {
			fmt.Fprintf(c.err, "%s has only one of call.stt and call.voice, so the agent is text only\n", name)
		}
		return nil, nil
	}
	v := &compiler.Voice{Name: a.Call.Voice, Language: a.Language, Dir: filepath.Join(filepath.Dir(path), "recorded", "clips")}
	if !paid {
		return v, nil
	}
	var err error
	if v.Price, err = compiler.VoicePriceOf(v.Name); err != nil {
		return nil, err
	}
	s := &serving{agents: []served{{name: name, bundle: &spec.Bundle{}}}, addresses: c.addresses}
	file, server, err := readServer(config)
	if err == nil {
		s.file, s.providers = file, server.Providers
	} else if config != "" || !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if s.file != "" {
		if s.keys, err = s.fileKeys(); err != nil {
			return nil, err
		}
	}
	voice, missing, err := s.voice(&s.agents[0], v.Name)
	if err != nil {
		return nil, err
	} else if missing != "" {
		return nil, fmt.Errorf("%s wants %s: %s", name, v.Name, missing)
	}
	v.TTS, v.Speaker = voice.TTS, voice.Speaker
	return v, nil
}

// record adds the recordings to a bundle. left is what the voice may spend.
func (c command) record(ctx context.Context, v *compiler.Voice, s *compiler.Source, left float64) error {
	if v == nil {
		return nil
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	v.MaxCost = left
	err := v.Record(ctx, s)
	if v.Asked > 0 {
		fmt.Fprintf(c.err, "recorded %d texts with %s: %d characters. It cost at most $%.4f\n", v.Asked, v.Name, v.Characters, v.Spent)
	}
	if errors.Is(err, compiler.ErrOverLimit) {
		return fmt.Errorf("%w. What was recorded is kept: go on with another --paid run, or a higher --max-cost", err)
	}
	return err
}
