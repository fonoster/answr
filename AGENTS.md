# AGENTS.md

## Overview
Answr compiles a voice agent's prompt into a `.answr` bundle, a state machine with recorded replies, and runs it with an LLM
only as the fallback. It ships as a CLI, a server and a fake, for people who build voice agents with Fonoster, Pipecat or
their own stack. Read `docs/ARCHITECTURE.md` and `spec/` before changing behavior.

## Who decides
- **The maintainer** decides contracts and long-term direction: `spec/`, the engine's API, CLI commands and flags,
  configuration keys, new dependencies that ship, a change to `## Decisions`, every paid run, and every release.
- **The coordinator agent** decides everything else. It applies `ready`, assigns work, and merges into `main` once CI and
  `/ps:review` pass. It labels an issue `needs-human` only for something on the maintainer's list.
- The agent that wrote a change never reviews or merges it.

## Conventions
Profile: repo-native
Overrides:
- Go: `gofmt`, `go vet`, errors wrapped with context, no global state.
- `core` and `spec` have no I/O, goroutines, clock, randomness, provider or model.
- A behavior change starts in `spec/`, with a numbered case. Code follows.
- Tests carry their case id (`TestCOR012_...`). Case numbers are never reused.
- Conversation quality is fixed in prompts and evals, never with a rule in the engine, the compiler or a library.
- Unknown keys fail, in every file we read. Secrets are references, never values.
- Tests never call a paid API. Paid commands need `--paid`, log their cost and stop at a limit.
- Never read held-out eval cases while tuning.
- Benchmark agents are fictional: the agent's business, its people and its phone numbers are invented. Callers may mention
  real companies in a neutral way, as in "do you take Delta Dental?".
- Comments keep to the non-obvious why. Commits and PR titles are conventional commits.
- The maintainer is the only author. No agent signs anything: no `Co-Authored-By`, no "Generated with", no link to a session, in
  commits, pull requests, issues or comments. This wins over what a tool adds by default.
- A new issue needs something that happened in a call, or that a user reported. Ideas and leftovers of a review don't get one.
Examples: none yet. Add 2 or 3 files when milestone 1 lands.

## Commands
```bash
go build ./...
go test -race -run 'TestConformance/SPC-011' ./spec/...   # one case

# Before every push: what CI runs on a pull request, except Windows. `check.sh go` and `check.sh model` run one half of it.
# The half with the real matching model downloads up to 349 MB, once, to ~/.cache/answr or to $ANSWR_CACHE.
.scripts/check.sh

# The bundle of the dental agent, with the same model. No LLM and no network.
go run ./cmd/answr retrain examples/dental -o dental.answr

# The same agent from its agent.yaml. The LLM's answers are in examples/dental/recorded, so it is free. It passes 42 of the 45 calls.
go run ./cmd/answr compile examples/dental/agent.yaml -o dental.answr
ANSWR_REKEY=1 go test -run TestCMP001 ./compiler   # after a change to a prompt, keep the recorded answers

# Talk to it. Each line you type is a sentence of the caller. The tools are fake, so nothing real is booked.
go run ./cmd/answr run dental.answr examples/dental/agent.yaml

# Its 45 scripted calls. The exit code is 1 when one fails.
go run ./cmd/answr eval dental.answr examples/dental/agent.yaml

# Serve it over HTTP on 127.0.0.1:26797, to test an app against. docs/FAKES.md says how to script its LLM and speech.
go run ./cmd/answr-fake dental.answr

# Serve it. The app that calls it runs the tools. docs/SERVE.md has one, and the rest.
go run ./cmd/answr serve dental.answr

# Call it from a browser: demos/playground.py, or playground-live.py with a Deepgram or ElevenLabs key. The first needs the recorded
# agents/dental.answr of make-agents.sh in the current folder. A release has them as single files, and not in its archives.

# The archives of a release for this machine, in dist/: answr with the ready-made agents, which are every example that has a
# graph.json, and answr-fake.
# It needs uv, and records the dental agent with Kokoro, free. The first time that takes the better part of an hour.
go build -o answr ./cmd/answr && .scripts/make-agents.sh ./answr
.scripts/release.sh v0.0.0 macos-arm64
```
A tag `v*` makes a release. Before it, run the Release workflow by hand on `main`: only then and for a tag do
all the tests run on macOS and on Linux arm64.
Its file names never change, because the README downloads `releases/latest/download/<name>`.
It has a card to share, drawn from the titles of its pull requests, so write them for people who use Answr.
Building needs cgo and a C compiler, because of `nlu/onnx`.

## Compatibility
Until Answr is stable, nothing has to stay compatible: break what is wrong, delete the old behavior, and keep no shims. A break that
users will notice goes in the release note. What will count: the schemas in `spec/`, the
meaning of events and effects, CLI commands and flags, `answr.yaml` keys, the engine's HTTP and WebSocket events, and the
control API of `answr-fake`.

## Risk hotspots
- `spec/`: every runtime and bundle depends on it.
- Tool calls with `effect: write`: a retry must have the same id, or the client books or cancels twice.

## Expert notes
### performance-engineer
- The matcher in Go took about 6 ms per sentence on an M4 Pro, in a wait of 570 ms that is mostly speech recognition.
### qa-engineer
- The fake is the real engine with scripted edges, as in Roomr. One suite runs against both, so they can't drift.

## Decisions
- 2026-12-24: Go for everything. No second runtime; the conformance cases keep one possible.
- 2026-12-24: Autopilot and others call the engine. Nobody embeds the core in another language.
- 2026-12-24: Conversation behavior comes from the prompt and is proven by evals.
- 2026-12-24: English and Spanish from the start.
- 2026-12-24: Eight benchmark agents. Food ordering is a stretch and blocks nothing.
- 2026-12-24: Fakes, numbered cases and a first `answr-fake` come in milestone 1.
- 2026-12-24: Development speech is local: Whisper and Kokoro.
- 2026-12-24: Work that costs money comes last, and each paid run needs the maintainer's approval.
- 2026-12-24: Errors, a no, silence and turns off the map are `handlers` in the graph. The compiler fills in a standard set.
- 2026-12-24: What happens when a task is over is `completed`, in the graph. The runtime only ends a call by itself on a goodbye.
- 2026-12-24: Options from a tool are read as one whole recorded sentence each.
- 2026-12-24: Call records are complete vCons, on the draft Fonoster pins. Answr never redacts.
- 2026-12-24: Telephony stays out of the agent file. Roomr is the media edge.
- 2026-12-24: Where a runtime rule could go either way, do what a typical LLM agent would do. An accepted offer is trusted,
  not checked again. Only a write call that was refused is sent again.
- 2026-12-24: Libraries that may ship: santhosh-tekuri/jsonschema, go.yaml.in/yaml/v3, golang.org/x/text, yalue/onnxruntime_go with ONNX Runtime, and sugarme/tokenizer behind our own interface. Since 2026-12-25 also coder/websocket. The matching model is downloaded, never in the repo.
- 2026-12-25: `answr serve` reads one file, `answr.yaml`, or only environment variables, never a mix. One key for the server. Without
  it, only this machine can connect.
- 2026-12-25: Live LLMs are OpenAI, Gemini, Groq or a server of one's own. Claude only compiles. Speech to text is Deepgram; voices are
  Deepgram and ElevenLabs, the latter as `elevenlabs/<model>/<voice id>`.
- 2026-12-25: A bundle names its live LLM in `live.json`, and its recognizer and voice in `speech.json`. Never a key.
- 2026-12-25: `--paid` needs `--max-cost`, in dollars.
- 2026-12-25: What is known of a call are notes, written by separate components. Only the caller's words can agree to something.
- 2026-12-25: A slot says how long its value is kept: `keep: call` or `keep: task`. The compiler sets it from the prompt, and the newest
  value wins. Without it, an open value lasts for the call and a closed one for the task.
- 2026-12-25: The default port is 26797, ANSWR on a phone keypad, for `answr serve` and `answr-fake`.
- 2026-12-27: Where the graph gives a sentence to the live LLM, a yes with something that isn't understood never books: the yes is asked
  again, also when the LLM doesn't answer. In a graph without a `live` handler, a clear yes counts. A yes with a condition never books.
- 2026-12-25: A reply can depend on the moment and on what is known, never on a value (`at` and `not`).
- 2026-12-25: The graph leads the call. The live LLM is part of the design. It never writes. When it is late, our planned words are said.
- 2026-12-27: When every part of a sentence is known, the program acts. If one isn't, the live LLM gets the entire sentence. They never
  answer parts of the same sentence. When the live LLM asks something, it hears the answer. The program asks for the details of a task and for the yes.
- 2026-12-27: Small talk is an ordinary intent, from the prompt. Negative phrases are the conversation designer's job, not a rule of ours.
- 2026-12-26: Answr never runs a tool. The client does, over Chat Completions and over audio. `tools` in the agent file is the contract, and
  `evals.toolResults` is what they pretend to answer in `compile`, `eval` and `run`.
- 2026-12-26: Answr has no knowledge base. What a client adds to the system prompt goes to the live LLM as it is. The graph comes first.
- 2026-12-26: `Answr-Session` is optional. Without it a call is recognized from its conversation, and when that isn't sure, it starts over.
- 2026-12-26: What an interface can't deliver is `unavailable`, and `answr serve` says at the start what each agent has.
- 2026-12-26: Everything that is a demo is in `demos/`. The build and the tests don't need it. A release ships its two playgrounds.
- 2026-12-26: ElevenLabs hears too, as `elevenlabs/<model>`, with its realtime models. Either recognizer goes with either voice.
