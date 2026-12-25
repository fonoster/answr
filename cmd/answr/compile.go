package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/fonoster/answr/compiler"
	"github.com/fonoster/answr/internal/cli"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/spec"
)

const compileUsage = `Usage: answr compile <agent file> -o <file> [--llm <provider/model>] [--paid]

Makes a bundle from an agent file. An LLM writes the conversation, and how callers say each thing. Its answers are kept in
the directory recorded/ next to the agent file. While nothing they depend on changes, compiling again asks for nothing.

Flags:
  -o <file>                The .answr file to write. One that is already there is replaced
  --llm <provider/model>   The LLM to ask, instead of build.llm in the agent file
  --paid                   Ask the LLM for the answers that aren't recorded. It costs money. Not supported yet
`

func noLLM(string) (providers.LLM, error) {
	return nil, errors.New("--paid isn't supported yet: compile only works with the answers in recorded/")
}

func (c command) compile(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("compile", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // run shows the error and the usage
	out := flags.String("o", "", "")
	model := flags.String("llm", "", "")
	paid := flags.Bool("paid", false, "")
	paths, err := cli.Parse(flags, args)
	switch {
	case err != nil:
		return cli.Misuse(err, compileUsage)
	case len(paths) != 1:
		return cli.Misuse(fmt.Errorf("compile takes one agent file, not %d arguments", len(paths)), compileUsage)
	case *out == "":
		return cli.Misuse(errors.New("-o is needed: the file to write"), compileUsage)
	}
	data, err := os.ReadFile(paths[0])
	if err != nil {
		return err
	}
	agent, err := spec.ParseAgent(data)
	if err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(paths[0]), err)
	}
	llm := compiler.LLM{Model: agent.Build.LLM, Dir: filepath.Join(filepath.Dir(paths[0]), "recorded")}
	if *model != "" {
		llm.Model = *model
	}
	if llm.Model == "" {
		return fmt.Errorf("%s has no build.llm. Add it, or name an LLM with --llm", filepath.Base(paths[0]))
	}
	if *paid {
		if llm.Ask, err = c.llm(llm.Model); err != nil {
			return err
		}
	}

	source, err := compiler.Write(ctx, agent, &llm)
	if llm.Asked > 0 {
		fmt.Fprintf(c.err, "asked %s %d times: %d tokens in, %d out\n", llm.Model, llm.Asked, llm.Used.InputTokens, llm.Used.OutputTokens)
	}
	if errors.Is(err, compiler.ErrNotRecorded) {
		return fmt.Errorf("%w. Asking the LLM costs money and needs --paid", err)
	} else if err != nil {
		return err
	}
	return c.pack(ctx, source, *out)
}
