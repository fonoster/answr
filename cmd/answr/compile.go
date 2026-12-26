package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/fonoster/answr/compiler"
	"github.com/fonoster/answr/evals"
	"github.com/fonoster/answr/internal/cli"
	"github.com/fonoster/answr/internal/files"
	"github.com/fonoster/answr/nlu"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/fake"
	"github.com/fonoster/answr/session"
	"github.com/fonoster/answr/spec"
)

const compileUsage = `Usage: answr compile <agent file> -o <file> [--tools <file>] [--llm <provider/model>]
       answr compile <agent file> -o <file> --paid --max-cost <dollars> [--tools <file>] [--llm <provider/model>]
                     [--config <file>]

Makes a bundle from an agent file. An LLM writes the conversation, and how callers say each thing. Its answers are kept in
the directory recorded/ next to the agent file. While nothing they depend on changes, compiling again asks for nothing.

With --paid it asks the LLM for the answers that aren't recorded. Each one is recorded as soon as it arrives, so you don't pay
for it twice. Only when an answer and its 4 repairs are all wrong does the next --paid run ask for them again.
The key of the LLM comes from the same place as in answr serve: the providers of answr.yaml in the current directory, or
without that file ANTHROPIC_API_KEY, OPENAI_API_KEY, GEMINI_API_KEY or GROQ_API_KEY.

One phrase in five is kept for a test, which nothing else reads. The rest are also tested, each by a matcher that didn't learn
it. While fewer than 90% of those are understood right, or more than 2% wrong, the LLM writes more phrases for the weak
intents, and stops when a round doesn't help. Missing that target is only a warning.

With --tools it also plays the scripted calls in the evals.scenarios of the agent file, as answr eval does. The LLM gets those
that fail, and mends the agent, at most twice. A change is only kept when more calls pass with it. In the end it says which
calls still fail. Without --paid, that takes what is recorded.

An agent with call.stt and call.voice also gets recordings of what it says, in recorded/clips/. --paid makes the ones that
aren't there, with the key of the voice: the same file, or DEEPGRAM_API_KEY or ELEVENLABS_API_KEY.

Flags:
  -o <file>                The .answr file to write. One that is already there is replaced
  --llm <provider/model>   The LLM to ask, instead of build.llm in the agent file
  --tools <file>           What the tools answer in the scripted calls, as in docs/FAKES.md. Without it, none is played
  --paid                   Ask for the answers and the recordings that aren't there. It costs money, and needs --max-cost
  --max-cost <dollars>     The most that this run may spend, such as 5. It stops before a request that could go over it
  --config <file>          The file with the providers, instead of answr.yaml in the current directory
`

// compilerLLM finds the LLM as serve does for an agent that asks for it live.
func (c command) compilerLLM(config, agent, model string) (providers.LLM, error) {
	s := &serving{addresses: c.addresses, agents: []served{{name: agent, bundle: &spec.Bundle{Live: &spec.Live{LLM: model}}}}}
	path, file, err := readServer(config)
	if err == nil {
		s.file, s.providers = path, file.Providers
	} else if config != "" || !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err := s.connect(); err != nil {
		return nil, err
	}
	if missing := s.agents[0].missing; missing != "" {
		return nil, fmt.Errorf("%s wants %s: %s", agent, model, missing)
	}
	return s.agents[0].llm, nil
}

func (c command) compile(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("compile", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // run shows the error and the usage
	out := flags.String("o", "", "")
	model := flags.String("llm", "", "")
	rulesPath := flags.String("tools", "", "")
	paid := flags.Bool("paid", false, "")
	maxCost := flags.Float64("max-cost", 0, "")
	config := flags.String("config", "", "")
	start := time.Now()
	paths, err := cli.Parse(flags, args)
	switch {
	case err != nil:
		return cli.Misuse(err, compileUsage)
	case len(paths) != 1:
		return cli.Misuse(fmt.Errorf("compile takes one agent file, not %d arguments", len(paths)), compileUsage)
	case *out == "":
		return cli.Misuse(errors.New("-o is needed: the file to write"), compileUsage)
	case *paid && !(*maxCost > 0 && *maxCost <= math.MaxFloat64): // NaN is neither
		return cli.Misuse(errors.New("--paid needs --max-cost: the most that it may spend, in dollars and over 0"), compileUsage)
	case !*paid && (*maxCost != 0 || *config != ""):
		return cli.Misuse(errors.New("--max-cost and --config are for --paid"), compileUsage)
	}
	data, err := os.ReadFile(paths[0])
	if err != nil {
		return err
	}
	agent, err := spec.ParseAgent(data)
	if err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(paths[0]), err)
	}
	var rules []fake.Rule
	if *rulesPath != "" {
		if err := evals.Check(agent.Evals); err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(paths[0]), err)
		}
		if rules, err = readRules(*rulesPath, compiler.ToolsOf(agent)); err != nil {
			return err
		}
	}
	llm := compiler.LLM{Model: agent.Build.LLM, Dir: filepath.Join(filepath.Dir(paths[0]), "recorded")}
	if *model != "" {
		llm.Model = *model
	}
	if llm.Model == "" {
		return fmt.Errorf("%s has no build.llm. Add it, or name an LLM with --llm", filepath.Base(paths[0]))
	}
	if *paid {
		if llm.Price, err = compiler.PriceOf(llm.Model); err != nil {
			return err
		}
		if llm.Ask, err = c.compilerLLM(*config, filepath.Base(paths[0]), llm.Model); err != nil {
			return err
		}
		llm.MaxCost = *maxCost
	}
	voice, err := c.recorder(agent, paths[0], *config, *paid)
	if err != nil {
		return err
	}

	if *paid {
		dirs := []string{llm.Dir}
		if voice != nil {
			dirs = append(dirs, voice.Dir)
		}
		for _, dir := range dirs {
			if err := files.CanWrite(dir); err != nil {
				return fmt.Errorf("what it asks for couldn't be kept, so nothing was asked: %w", err)
			}
		}
	}

	asking, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM) // so that it still says what it spent
	source, err := compiler.Write(asking, agent, &llm)
	var mended *compiler.Mended
	var improved *compiler.Improved
	var matching nlu.Embedder
	var toApprove []compiler.Approval
	if err == nil {
		toApprove = source.ToApprove
		m, openErr := c.open()
		if err = openErr; err == nil {
			defer m.Close()
			matching = nlu.Remember(m)
			if improved, err = compiler.Improve(asking, agent, &llm, source, matching); err == nil {
				source = improved.Source
			}
		}
	}
	if err == nil && *rulesPath != "" {
		if mended, err = mend(asking, agent, &llm, source, rules, matching); err == nil {
			source = mended.Source
		}
	}
	stop()
	if llm.Asked > 0 {
		fmt.Fprintf(c.err, "asked %s %d times: %d tokens in, %d out. It cost at most $%.4f\n",
			llm.Model, llm.Asked, llm.Used.InputTokens, llm.Used.OutputTokens, llm.Spent)
	}
	if errors.Is(err, compiler.ErrOverLimit) {
		return fmt.Errorf("%w. What was answered is recorded: go on with another --paid run, or a higher --max-cost", err)
	}
	if errors.Is(err, compiler.ErrStillWrong) && !*paid {
		return fmt.Errorf("%w\nOr run it with --paid and --max-cost, which asks for new ones without that", err)
	}
	if errors.Is(err, compiler.ErrNotRecorded) {
		return fmt.Errorf("%w. Asking the LLM costs money and needs --paid and --max-cost", err)
	} else if err != nil {
		return err
	}
	for _, a := range toApprove {
		fmt.Fprintf(c.err, "to approve: %s\n  why: %s\n  until the prompt says it, the agent says: %q\n", a.Fact, a.Why, a.Reply)
	}
	c.stopped("the LLM can write more phrases for the weak intents", improved.Stopped, *paid)
	if mended != nil {
		c.reportMended(mended, *paid)
	}
	if err := c.record(ctx, voice, source, llm.MaxCost-llm.Spent); err != nil {
		return err
	}
	return c.pack(ctx, source, matching, *out, built{start: start, improved: improved, mended: mended, llm: &llm})
}

// stopped says why the LLM did no more, when it wasn't because there was nothing left to do.
func (c command) stopped(can string, why error, paid bool) {
	switch {
	case why == nil:
	case errors.Is(why, compiler.ErrNotRecorded) && !paid:
		fmt.Fprintf(c.err, "%s with --paid and --max-cost\n", can)
	default:
		fmt.Fprintf(c.err, "%s, and it stopped: %v\n", can, why)
	}
}

// callsOn is the day of the scripted calls while compiling. With the date of today, a call that fails could go another way
// tomorrow, and what the LLM answered to it would be asked again. It is a Monday.
const callsOn = "2026-01-05"

func mend(ctx context.Context, a *spec.Agent, l *compiler.LLM, s *compiler.Source, rules []fake.Rule, m nlu.Embedder) (*compiler.Mended, error) {
	return compiler.Mend(ctx, a, l, s, func(ctx context.Context, s *compiler.Source) (results []evals.Result, err error) {
		data, err := s.Pack(ctx, m)
		if err != nil {
			return nil, err
		}
		b, err := spec.ReadBundle(data)
		if err != nil {
			return nil, err
		}
		err = onFakes(b.Graph, rules, func(t session.Tools) error {
			results, err = evals.Scenarios(ctx, b, m, t, a.Evals, callsOn)
			return err
		})
		return results, err
	})
}

func (c command) reportMended(m *compiler.Mended, paid bool) {
	for _, r := range m.Results {
		if r.Failure != nil {
			c.failed(r)
		}
	}
	c.stopped("the LLM can mend the scripted calls that fail", m.Stopped, paid)
}
