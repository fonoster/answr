<a href="https://github.com/fonoster/answr"><img src="./assets/banner.svg" alt="Answr: Ahead-of-Time compiler and runtime for Voice AI agents. The LLM and the voice do their work before the call. During it, the answers are ready." width="100%"></a>

> [!WARNING]
> **Answr is experimental.** You can [try it](#try-it) today, but don't answer real calls with it. Formats, commands and APIs
> will change fast over the next few weeks. Watch the repo to follow along.

[![Discord](https://img.shields.io/discord/1016419835455996076?color=5865F2&label=Discord&logo=discord&logoColor=white)](https://discord.gg/4QWgSz4hTC) ![License](https://img.shields.io/github/license/fonoster/answr?color=%2347b96d)

# Ahead-of-Time compiler and runtime for Voice AI agents.

Most voice agents ask an LLM what to say, and a speech service to say it, on every turn, while the caller waits. Answr does
that work **ahead of time**.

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

## Try it

Talk to a ready-made agent, the front desk of a dental clinic, in a few minutes. It needs no account and no key, and costs
nothing. Its bookings are fake.

**1. Download Answr and run `answr setup`.** It downloads the model that understands the caller, once: 265 MB on Linux, 291 MB on a
Mac, 349 MB on Windows.

On a Mac with Apple silicon and macOS 14 or newer:

```sh
curl -fLO https://github.com/fonoster/answr/releases/latest/download/answr-macos-arm64.tar.gz
tar -xzf answr-macos-arm64.tar.gz
cd answr-macos-arm64
./answr setup
```

On Linux with an Intel or AMD processor. For ARM, write `arm64` instead of `x64`:

```sh
curl -fLO https://github.com/fonoster/answr/releases/latest/download/answr-linux-x64.tar.gz
tar -xzf answr-linux-x64.tar.gz
cd answr-linux-x64
./answr setup
```

On 64-bit Windows, in PowerShell:

```powershell
curl.exe -fLO https://github.com/fonoster/answr/releases/latest/download/answr-windows-x64.zip
tar -xf answr-windows-x64.zip
cd answr-windows-x64
.\answr setup
```

**2. Talk to the agent by typing.** On Windows, start with `.\answr` instead of `./answr`:

```sh
./answr run agents/dental.answr --tools agents/dental-tools.json
```
```text
Agent: Thanks for calling Bright Smile Dental. How can I help you?
You: I want a checkup on Friday at nine
Agent: Sorry, that time is taken. The closest I have is Friday at ten thirty. Would that work?
You: yes please
Agent: What's your first and last name?
You: Ana Perez
Agent: So that's a checkup on Friday at ten thirty. The name is Ana Perez. Shall I book it?
You: yes
Agent: You're all set for Friday at ten thirty. If you're new here, please come ten minutes early to fill in a form. Is there anything else I can help you with?
You: no that's all, thanks
Agent: Thanks for calling. Have a great day!
```

Between the lines, it also prints what it heard and what it asked of the booking system.

The folder `agents/` has every ready-made agent, each with its fake tools. **They work with `answr run` and `answr-fake`, and not
with `answr serve`**, which calls real services: these agents have none.

**3. Talk to it with your voice**, in your browser: [connect Pipecat](#connect-pipecat).

If something doesn't work:

- **There is no download for a Mac with an Intel processor**, because ONNX Runtime, which runs the model, no longer has a build
  for it.
- **The programs aren't signed.** With the commands above they just run. If you download them with a browser instead, macOS says
  that it can't verify `answr`: run `xattr -dr com.apple.quarantine .` in its folder. Windows says that it protected your PC:
  choose **More info**, then **Run anyway**.
- **Linux needs glibc 2.34 or newer** and `libstdc++`, so Ubuntu 22.04 or Debian 12 work and Alpine doesn't. In a minimal container,
  install `libstdc++6` and `ca-certificates`.
- **Windows needs Microsoft's Visual C++ Redistributable**, which most computers already have. If `answr setup` ends by asking for
  it, install [this one](https://aka.ms/vs/17/release/vc_redist.x64.exe) and run it again.

Each [release](https://github.com/fonoster/answr/releases) also has the agents as single files, and `checksums.txt`.

## What the prototype showed

We tested the idea in a [prototype](https://github.com/psanders/AoTVoiceAI), with one dental agent and a small number of
simulated calls. It was much faster and cheaper. It also **completed fewer calls**.

| | Compiled | Usual pipeline |
| :--- | ---: | ---: |
| Wait before the agent is heard, median | 0.57 s | 2.12 s |
| LLM and speech cost per audio call | $0.0004 | $0.043 |
| Calls completed, text (24 each) | **75%** | **96%** |
| Calls completed, audio (8 each) | **38%** | **88%** |

Closing that gap is the main job here. We will publish the results for
[eight benchmark agents](docs/ARCHITECTURE.md#benchmark-agents), in English and Spanish.

## What you will get

- **A plain agent file.** A prompt, a first message, tools and evals in YAML. No flow charts to draw.
- **One file to ship.** The `.answr` format is [documented](spec/answr.md), so any runtime can support it.
- **A server that fits your stack.** OpenAI-style APIs: Chat Completions for text, and Realtime for speech.
- **Your choice of models.** Pick the LLM that compiles, the one that judges, the one that steps in live, and the speech
  providers.
- **Evals built in.** Test an agent with scripted calls and simulated callers, from the same command line.
- **A fake for your tests.** `answr-fake` is the real engine with scripted models, so your tests are fast and free.

## How it will look

You write an agent file:

```yaml
# agent.yaml
answr: "0.1"
name: front-desk
language: en-US
build: { llm: anthropic/claude-opus-5-6 } # writes the conversation, once
firstMessage: Thanks for calling Bright Smile Dental. How can I help you?
goodbyeMessage: Thanks for calling. Have a great day!
systemPrompt: |
  You answer the phone for a small dental clinic. We're open Monday to Friday, nine to five.
  To book a visit you need the day and the caller's full name. Repeat both back before you book.
tools:
  - name: book_visit
    description: Book a visit.
    effect: write
    parameters:
      type: object
      properties:
        day: { type: string, enum: [monday, tuesday, wednesday, thursday, friday] }
        name: { type: string }
      required: [day, name]
    outcomes:
      booked: { description: The visit is booked. }
      full: { description: Nothing is open that day. }
```

You compile it, which is when the LLM works. That costs money, never more than `--max-cost`, and needs `ANTHROPIC_API_KEY`. Then
you talk to it in your terminal, with [the answers of its tools](docs/FAKES.md#tools) in `rules.json`, and serve it to your app.
`answr eval` runs scripted calls, once the agent file has some, as [the dental agent](examples/dental/agent.yaml) does. With
`--tools rules.json`, `answr compile` plays them too, and the LLM mends what fails.

```sh
answr compile agent.yaml -o front-desk.answr --paid --max-cost 5
answr run front-desk.answr --tools rules.json
answr serve front-desk.answr
```

Your app calls it like any OpenAI-style API:

```sh
curl localhost:8080/v1/chat/completions \
  -H "Content-Type: application/json" -H "Answr-Session: call-1" \
  -d '{"model": "front-desk", "messages": [{"role": "user", "content": "Are you open on Friday?"}]}'
```

`answr serve` calls the real services of the agent, and a live LLM for what is off the map: [Serve an agent](docs/SERVE.md).
[`answr-fake`](docs/FAKES.md#run-it-as-a-server) serves it with fake ones, to test your app against. `answr retrain` makes a bundle
again from a finished graph and its phrasings, without an LLM.

## Connect Pipecat

[Pipecat](https://docs.pipecat.ai) brings the microphone, the speech to text and the voice, and Answr is its LLM. This bot lets
you talk to the dental agent in your browser. Whisper and Kokoro run on your machine, so it needs no account and costs nothing.

First serve the dental agent with fake bookings, in the folder of [the download](#try-it). Leave it running:

```sh
./answr-fake agents/dental.answr
```

In a second terminal, in the same folder, say what its tools answer:

```sh
{ printf '{"script":'; cat agents/dental-tools.json; printf '}'; } | curl -X PUT 127.0.0.1:8080/providers/tools -d @-
```

On Windows, in the first terminal and in the second one:

```powershell
.\answr-fake agents/dental.answr
```
```powershell
'{"script":' + (Get-Content -Raw agents/dental-tools.json) + '}' | Set-Content -Encoding ascii script.json
curl.exe -X PUT 127.0.0.1:8080/providers/tools -d '@script.json'
```

Then save this as `bot.py`:

```python
import uuid

from pipecat.frames.frames import EndWorkerFrame, LLMRunFrame
from pipecat.pipeline.pipeline import Pipeline
from pipecat.pipeline.worker import PipelineWorker
from pipecat.processors.aggregators.llm_context import LLMContext
from pipecat.processors.aggregators.llm_response_universal import LLMContextAggregatorPair
from pipecat.runner.utils import create_transport
from pipecat.services.kokoro.tts import KokoroTTSService
from pipecat.services.openai.llm import OpenAILLMService
from pipecat.services.whisper.stt import WhisperSTTService
from pipecat.workers.runner import WorkerRunner


class AnswrLLMService(OpenAILLMService):
    """Hangs up after the goodbye. Pipecat drops answr.status, so this reads it from the chunks."""

    async def get_chat_completions(self, context):
        async def chunks(stream):
            async with stream:
                async for chunk in stream:
                    yield chunk
                    status = getattr(chunk, "answr", {}).get("status", "open")
                    if status != "open":  # "ended", or "handoff" to a person
                        await self.push_frame(EndWorkerFrame(reason=status))

        return chunks(await super().get_chat_completions(context))


async def bot(runner_args):  # one call
    transport = await create_transport(runner_args)
    llm = AnswrLLMService(
        api_key="unused",  # or the apiKey of answr.yaml
        base_url="http://127.0.0.1:8080/v1",
        default_headers={"Answr-Session": str(uuid.uuid4())},  # a new one for each call
        settings=AnswrLLMService.Settings(model="dental"),
    )
    stt = WhisperSTTService(settings=WhisperSTTService.Settings(model="base.en"))
    tts = KokoroTTSService(settings=KokoroTTSService.Settings(voice="af_heart"))
    user, assistant = LLMContextAggregatorPair(LLMContext())
    worker = PipelineWorker(
        Pipeline([transport.input(), stt, user, llm, tts, transport.output(), assistant])
    )
    runner = WorkerRunner(handle_sigint=runner_args.handle_sigint)
    await runner.add_workers(worker)

    @worker.rtvi.event_handler("on_client_ready")
    async def greet(rtvi):
        await worker.queue_frame(LLMRunFrame())  # nobody has spoken yet, so Answr greets

    @transport.event_handler("on_client_disconnected")
    async def hang_up(transport, client):
        await runner.cancel()

    await runner.run()


if __name__ == "__main__":
    from pipecat.runner.run import main

    main()
```

Run it with [uv](https://docs.astral.sh/uv/), open `http://localhost:7860`, allow the microphone and press Connect. Wear
headphones, or the agent may hear itself:

```sh
uv run --python 3.12 --with "pipecat-ai[kokoro,mlx-whisper,runner,webrtc,whisper]==1.19.0" bot.py -t webrtc
```

Leave out `mlx-whisper` if you aren't on a Mac with Apple silicon. The first run downloads up to 1.5 GB of packages, and the first
call 500 MB of models.

- **`model` is the name of the agent**: its file, without `.answr`. For an agent whose tools have an
  `http`, start [`answr serve`](docs/SERVE.md) instead of `answr-fake`, and it calls the real services. The bot stays the same.
- **Use a new `Answr-Session` for each call.** With an old one, Answr goes on with the old call.
- **Never use `EagerUserTurnStrategies`.** It asks for a reply before the caller is done and may throw it away, and a booking
  can't be thrown away.
- **The caller can speak over the agent.** Pipecat sends back only the sentences that played to the end. If the question
  wasn't one of them, a "yes" doesn't book anything and Answr asks again.
- **Any speech service of Pipecat works.** Here most of the wait is Whisper and Kokoro, and Answr took about 15 ms of it.
  A bigger Whisper, such as `small.en`, may hear names better, and is slower.

### Speech to speech

Answr can also take the audio itself, and then Pipecat needs no speech to text and no voice. **This costs money:** set
`DEEPGRAM_API_KEY` before you start [`answr serve`](docs/SERVE.md#calls-over-audio), and `ELEVENLABS_API_KEY` too if your agent
has a voice of ElevenLabs. The tools of the agent need an `http`, as those of the dental one do with
[its clinic](docs/SERVE.md#book-a-visit). In `bot.py`, use this class, take out `stt` and `tts`, and keep the rest:

```python
from pipecat.pipeline.worker import PipelineParams
from pipecat.services.openai.realtime.llm import OpenAIRealtimeLLMService


class AnswrRealtimeLLMService(OpenAIRealtimeLLMService):
    """Hangs up when Answr closes the connection. Pipecat itself would stay in the call."""

    async def _receive_task_handler(self):
        await super()._receive_task_handler()
        self.set_audio_input_paused(True)
        await self.push_frame(EndWorkerFrame(reason="the call is over"))


# In bot(), instead of llm, stt, tts, user and worker:
    llm = AnswrRealtimeLLMService(
        api_key="unused",  # or the apiKey of answr.yaml
        base_url="ws://127.0.0.1:8080/v1/realtime",
        settings=AnswrRealtimeLLMService.Settings(model="dental"),
    )
    user, assistant = LLMContextAggregatorPair(LLMContext())
    worker = PipelineWorker(
        Pipeline([transport.input(), user, llm, transport.output(), assistant]),
        params=PipelineParams(audio_in_sample_rate=24000),
    )
```

- **Keep `audio_in_sample_rate=24000`.** Answr expects 24 kHz here, and Pipecat records 16 kHz by default. Without it the speech
  to text hears the caller too fast.
- **Keep `LLMContext()` empty**, without instructions or an earlier conversation. Answr refuses them: its behavior is in the
  bundle, and an old "yes" must not book anything.
- **It is only tested against [`answr-fake`](docs/FAKES.md)**, which is free and hears a script. [What Answr sends and
  takes](docs/ARCHITECTURE.md#speech-interface).

## Build from source

You need Go and a C compiler. This makes the same dental agent as in the download, talks to it, and runs its scripted
calls:

```sh
git clone https://github.com/fonoster/answr && cd answr
go run ./cmd/answr setup
go run ./cmd/answr retrain examples/dental -o dental.answr
go run ./cmd/answr run dental.answr --tools examples/dental/fake-tools.json
go run ./cmd/answr eval dental.answr examples/dental/agent.yaml --tools examples/dental/fake-tools.json
```

## Read more

| | |
| --- | --- |
| [Architecture](docs/ARCHITECTURE.md) | The pieces, the decisions and the milestones |
| [The agent file](spec/agent.md) | What you write |
| [The `.answr` format](spec/answr.md) | What the compiler makes, and how a runtime runs it |
| [Serve an agent](docs/SERVE.md) | Run `answr serve`, from a first booking to a server with a key |
| [The fakes](docs/FAKES.md) | Test your app against `answr-fake` |
| [An example](examples/dental) | One agent in both forms |

## The family

Answr is part of [Fonoster](https://github.com/fonoster/fonoster), and is built to be used on its own.
[Routr](https://github.com/fonoster/routr) routes the call, [Roomr](https://github.com/fonoster/roomr) carries the audio,
and Answr knows what to say.

## Thanks

Thank you to Kelsey Hightower for the inspiration. The talk
[Zero Token Architecture](https://www.youtube.com/watch?v=WtPoI8jrBLs) makes the case for inferring once and running the
result everywhere, as reliable, deterministic code. Answr applies that idea to phone calls: the LLM does its work before the
call, and a live one answers only what is off the map.

## Community

Ask questions and share ideas in [issues](https://github.com/fonoster/answr/issues) or on
[Discord](https://discord.gg/4QWgSz4hTC).

## License

[MIT](LICENSE), by [Fonoster Inc](https://fonoster.com).
