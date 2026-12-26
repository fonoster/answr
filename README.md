<a href="https://github.com/fonoster/answr"><img src="./assets/banner.svg" alt="Answr: Ahead-of-Time compiler and runtime for Voice AI agents. The LLM and the voice do their work before the call. During it, the answers are ready." width="100%"></a>

Answr prepares your voice agent's replies before the call, so it answers fast. An LLM is only asked for what nobody planned.

> [!WARNING]
> **Answr is experimental.** Try it, but don't answer real calls with it yet: formats and commands will change.

## Quick start

Call the front desk of a dental clinic, from your browser. No key and no account.

**You need** a Mac with Apple silicon and macOS 14 or newer ([Linux, Windows](docs/INSTALL.md#linux-and-windows)),
[uv](https://docs.astral.sh/uv/getting-started/installation/), a microphone, and 1.3 GB of disk for a download of 800 MB.

**1. Download Answr.**

```sh
curl -fLO https://github.com/fonoster/answr/releases/latest/download/answr-macos-arm64.tar.gz
tar -xzf answr-macos-arm64.tar.gz && cd answr-macos-arm64
```

**2. Set it up**, once.

```sh
./answr setup
```

**3. Start it.**

```sh
./answr serve agents/dental.answr
```

**4. Call it**, from a second terminal in the same folder.

```sh
curl -fLO https://github.com/fonoster/answr/releases/latest/download/playground.py
uv run playground.py
```

Your browser opens. Allow the microphone, press **Connect**, and say in English: *"I need a checkup on Friday at nine."*

## Full experience

Your own agent, with a live LLM for what nobody planned. It uses paid services.

**1. Set your keys.** Claude writes the conversation, Groq answers live, and Deepgram hears and speaks.
[Others work too](docs/YOUR-AGENT.md#choose-the-models).

```sh
export ANTHROPIC_API_KEY=... GROQ_API_KEY=... DEEPGRAM_API_KEY=...
```

**2. Get an example to start from**, in the same folder:

```sh
curl -fLO https://github.com/fonoster/answr/releases/latest/download/my-agent.yaml
```

Edit it as you like. This is its start:

```yaml
# my-agent.yaml
answr: "0.1"
name: my-agent
language: en-US # what it speaks and hears
build:
  llm: anthropic/claude-opus-5-6 # writes the conversation, once
call:
  llm: groq/openai/gpt-oss-20b # answers what nobody planned
  stt: deepgram/flux-general-en-v1.5 # hears the caller
  voice: deepgram/aura-2-thalia-en # speaks, in the recordings and live
firstMessage: Thanks for calling Bright Smile Dental. How can I help you?
goodbyeMessage: Thanks for calling. Have a great day!
systemPrompt: |
  You answer the phone for a small dental clinic. We're open Monday to Friday, nine to five.
  To book a visit you need the day and the caller's full name. Repeat both back before you book.
# ... and its tools
```

Then compile it. This spends 5 dollars at most.

```sh
./answr compile my-agent.yaml -o my-agent.answr --paid --max-cost 5
```

**3. Start it**, in place of the clinic.

```sh
./answr serve my-agent.answr
```

**4. Call it**, from the second terminal.

```sh
curl -fLO https://github.com/fonoster/answr/releases/latest/download/playground-live.py
uv run playground-live.py
```

Its bookings are pretend. Answr asks for a tool and your app runs it, so [real ones](docs/YOUR-AGENT.md#run-real-tools) go in your
app.

## What you get

- **A plain agent file.** A prompt, a first message, tools and evals in YAML. No flow charts to draw.
- **One file to ship.** The [`.answr` format](spec/answr.md) is documented.
- **A server that fits your stack**, with OpenAI-style APIs: Chat Completions for text, and Realtime for speech.
- **Your choice of models**: the LLM that compiles, the one that answers live, and the voice.
- **Evals built in.** `answr eval` plays scripted calls and says which fail.
- **A fake for your tests.** `answr-fake` is the real engine with scripted models, so your tests are fast and free.

Not yet: simulated callers, and a judge that compares meaning.

## Give a Star! ⭐

Please give it a star if you like this project or plan to use it. Thanks 🙏

## How it works

- **The compiler** runs once, before the call. It turns your prompt and tools into one `.answr` file: what callers may want,
  the steps of each task, and the replies, already recorded.
- **The runtime** works during the call. A small local model works out what the caller wants, and the right recording plays. A
  live LLM steps in only when the conversation leaves the map.

```mermaid
flowchart LR
  subgraph before[Before the call, once]
    yaml[agent.yaml<br/>prompt, tools, evals] --> compiler[answr compile]
    compiler <-.-> models[LLM and voice]
  end
  compiler --> bundle[(dental.answr)]
  bundle --> engine
  subgraph during[During the call, every turn]
    caller([Caller]) <--> engine[answr serve]
    engine -- on the map --> clip[Recorded reply]
    engine -. off the map .-> live[Live LLM and voice]
  end
```

## Connect your own app

- **[Pipecat](docs/PIPECAT.md)**: speech to speech, or Answr as its LLM, with any recognizer and voice.
- **[Free speech on your computer](docs/LOCAL-SPEECH.md)**, with Whisper and Kokoro. No key and no account.
- **Anything that speaks OpenAI's API**: [Chat Completions and Realtime](docs/SERVE.md), on your own server. Your app runs the tools.
- **Your tests**: [`answr-fake`](docs/FAKES.md) is the real engine with scripted models, free and fast.

## Learn more

- **[Install](docs/INSTALL.md)**: Mac, Linux and Windows.
- **[Your own agent](docs/YOUR-AGENT.md)**: from a prompt to a call.
- **[An example](examples/dental)**: the dental clinic of the quick start.
- **[The agent file](spec/agent.md)** and **[the `.answr` format](spec/answr.md)**: every key, explained.
- **[Architecture](docs/ARCHITECTURE.md)**: how it works, and why.
- **[About](docs/ABOUT.md)**: the prototype, the family and thanks.

## Community

Questions and ideas are welcome in [issues](https://github.com/fonoster/answr/issues) and on [Discord](https://discord.gg/4QWgSz4hTC).

## License

[MIT](LICENSE), by [Fonoster Inc](https://fonoster.com).
