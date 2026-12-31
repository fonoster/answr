<a href="https://github.com/fonoster/answr"><img src="./assets/banner.svg" alt="Answr: Ahead-of-Time compiler and runtime for voice and chat. The work is done before the conversation begins. During it, the answers are ready." width="100%"></a>

Answr prepares your agent's replies before the conversation begins, so it answers fast, in a chat or in a call. An LLM is only asked
for what nobody planned.

> [!WARNING]
> **Answr is experimental.** Try it, but don't put it in front of real customers yet: formats and commands will change.

## Quick start

Chat with the front desk of a dental clinic, then call it. It's the same agent. No key and no account.

**You need** a Mac with Apple silicon and macOS 14 or newer ([Linux, Windows](docs/INSTALL.md#linux-and-windows)). The chat
downloads about 470 MB.

**1. Download Answr.**

```sh
curl -fLO https://github.com/fonoster/answr/releases/latest/download/answr-macos-arm64.tar.gz
tar -xzf answr-macos-arm64.tar.gz && cd answr-macos-arm64
```

**2. Set it up**, once.

```sh
./answr setup
```

**3. Chat with it**, in the terminal.

```sh
./answr run agents/dental.answr agents/dental.yaml
```

Type *"I need a checkup on Friday at nine."*

**4. Call it.** This needs [uv](https://docs.astral.sh/uv/getting-started/installation/) and a microphone. In all, that is
800 MB to download and 1.3 GB of disk. Start the server:

```sh
./answr serve agents/dental.answr
```

And the playground, from a second terminal in the same folder:

```sh
curl -fLO https://github.com/fonoster/answr/releases/latest/download/playground.py
uv run playground.py
```

Your browser opens. Allow the microphone, press **Connect**, and say the same in English.

## Full experience

Your own agent, with a live LLM for what nobody planned. It uses paid services.

**1. Set your keys.** Claude writes the conversation, Groq answers live, and Deepgram hears and speaks in calls.
[Others work too](docs/YOUR-AGENT.md#choose-the-models). For chat only, you don't need Deepgram: take `stt` and `voice` out of the
file of step 2.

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
language: en-US # what it speaks and understands
build:
  llm: anthropic/claude-opus-5-6 # writes the conversation, once
call:
  llm: groq/openai/gpt-oss-20b # answers what nobody planned
  stt: deepgram/flux-general-en-v1.5 # hears the caller. For chat only, leave out this and voice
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

**4. Talk to it**, from the second terminal. In a chat, with any client for OpenAI's API:

```sh
curl localhost:26797/v1/chat/completions -H "Content-Type: application/json" \
  -d '{"model": "my-agent", "messages": [{"role": "user", "content": "Are you open on Friday?"}]}'
```

Or in a call, from your browser:

```sh
curl -fLO https://github.com/fonoster/answr/releases/latest/download/playground-live.py
uv run playground-live.py
```

In the browser, its bookings are pretend. Answr asks for a tool and your app runs it, so [real ones](docs/YOUR-AGENT.md#run-real-tools) go in your
app.

## What you get

- **One agent for voice and chat.** The same file answers a call and a chat window. Without a voice, it is a chat agent.
- **A plain agent file.** A prompt, a first message, tools and evals in YAML. No flow charts to draw.
- **One file to ship.** The [`.answr` format](spec/answr.md) is documented.
- **A server that fits your stack**, with OpenAI-style APIs: Chat Completions for chat, and Realtime for voice.
- **Your choice of models**: the LLM that compiles, the one that answers live, and, for calls, the recognizer and the voice.
- **Evals built in.** `answr eval` plays scripted conversations and says which fail.
- **A fake for your tests.** `answr-fake` is the real engine with scripted models, so your tests are fast and free.

Not yet: simulated customers, and a judge that compares meaning.

## Give a Star! ⭐

Please give it a star if you like this project or plan to use it. Thanks 🙏

## How it works

- **The compiler** runs once, before any conversation. It turns your prompt and tools into one `.answr` file: what people may want,
  the steps of each task, and the replies, already written, and recorded when the agent has a voice.
- **The runtime** works during the conversation. A small local model works out what the person wants, and the right reply is sent as
  text or played. A live LLM steps in only when the conversation leaves the map.

```mermaid
flowchart LR
  subgraph before[Before the conversation, once]
    yaml[agent.yaml<br/>prompt, tools, evals] --> compiler[answr compile]
    compiler <-.-> models[LLM, and a voice for calls]
  end
  compiler --> bundle[(dental.answr)]
  bundle --> engine
  subgraph during[During the conversation, every turn]
    person([Chat or call]) <--> engine[answr serve]
    engine -- on the map --> clip[Prepared reply<br/>text or recording]
    engine -. off the map .-> live[Live LLM]
  end
```

## Connect your own app

- **[A chat](docs/SERVE.md#book-a-visit)**, with any client for OpenAI's Chat Completions. Your app runs the tools.
- **A call, with [Pipecat](docs/PIPECAT.md)**: speech to speech, or Answr as its LLM, with any recognizer and voice.
- **[Free speech on your computer](docs/LOCAL-SPEECH.md)**, with Whisper and Kokoro. No key and no account.
- **A call, with your own client**: [OpenAI's Realtime API](docs/SERVE.md#calls-over-audio), on your own server.
- **Your tests**: [`answr-fake`](docs/FAKES.md) is the real engine with scripted models, free and fast.

## Learn more

- **[Install](docs/INSTALL.md)**: Mac, Linux and Windows.
- **[Your own agent](docs/YOUR-AGENT.md)**: from a prompt to a chat or a call.
- **[An example](examples/dental)**: the dental clinic of the quick start.
- **[The agent file](spec/agent.md)** and **[the `.answr` format](spec/answr.md)**: every key, explained.
- **[Architecture](docs/ARCHITECTURE.md)**: how it works, and why.
- **[About](docs/ABOUT.md)**: the prototype, the family and thanks.

## Community

Questions and ideas are welcome in [issues](https://github.com/fonoster/answr/issues) and on [Discord](https://discord.gg/4QWgSz4hTC).

## License

[MIT](LICENSE), by [Fonoster Inc](https://fonoster.com).
