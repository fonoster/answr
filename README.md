<a href="https://github.com/fonoster/answr"><img src="./assets/banner.svg" alt="Answr: Ahead-of-Time compiler and runtime for Voice AI agents. The LLM and the voice do their work before the call. During it, the answers are ready." width="100%"></a>

Answr prepares your voice agent's replies before the call, so it answers fast. An LLM is only asked for what nobody planned.

> [!WARNING]
> **Answr is experimental.** Try it, but don't answer real calls with it yet: formats and commands will change.

## Quick start

Talk to the front desk of a dental clinic in your browser. Everything it says is recorded, and its bookings are pretend.
**English only.**

<!-- TODO before this merges: today Answr hears only with Deepgram, so this isn't free of keys yet. The maintainer decides how it
hears without one. Then this line goes, and so does the export below. -->
> **Draft: it still needs a [Deepgram](https://console.deepgram.com) key to hear you.** No other key.

You need a Mac with Apple silicon and [uv](https://docs.astral.sh/uv/getting-started/installation/). For Linux and Windows,
[only the download is different](docs/INSTALL.md#linux-and-windows).

**1. Start Answr.**

```sh
curl -fLO https://github.com/fonoster/answr/releases/latest/download/answr-macos-arm64.tar.gz
tar -xzf answr-macos-arm64.tar.gz && cd answr-macos-arm64
./answr setup
export DEEPGRAM_API_KEY=...
./answr serve agents/dental.answr
```

**2. Connect [Pipecat](https://docs.pipecat.ai)**, which brings the microphone and the page. Save this as `bot.py`:

```python
from pipecat.frames.frames import EndWorkerFrame, LLMRunFrame
from pipecat.pipeline.pipeline import Pipeline
from pipecat.pipeline.worker import PipelineParams, PipelineWorker
from pipecat.processors.aggregators.llm_context import LLMContext
from pipecat.processors.aggregators.llm_response_universal import LLMContextAggregatorPair
from pipecat.runner.utils import create_transport
from pipecat.services.openai.realtime.llm import OpenAIRealtimeLLMService
from pipecat.workers.runner import WorkerRunner


class Answr(OpenAIRealtimeLLMService):
    async def _receive_task_handler(self):
        await super()._receive_task_handler()  # until Answr ends the call
        self.set_audio_input_paused(True)
        await self.push_frame(EndWorkerFrame())


async def bot(runner_args):
    transport = await create_transport(runner_args)
    answr = Answr(
        api_key="unused",
        base_url="ws://127.0.0.1:8080/v1/realtime",
        settings=Answr.Settings(model="dental"),
    )
    user, assistant = LLMContextAggregatorPair(LLMContext())
    worker = PipelineWorker(
        Pipeline([transport.input(), user, answr, transport.output(), assistant]),
        params=PipelineParams(audio_in_sample_rate=24000),  # what Answr hears
    )

    @worker.rtvi.event_handler("on_client_ready")
    async def greet(rtvi):
        await worker.queue_frame(LLMRunFrame())

    @transport.event_handler("on_client_disconnected")
    async def hang_up(transport, client):
        await worker.cancel()

    runner = WorkerRunner(handle_sigint=runner_args.handle_sigint)
    await runner.add_workers(worker)
    await runner.run()


if __name__ == "__main__":
    from pipecat.runner.run import main

    main()
```

Run it in a second terminal:

```sh
uv run --python 3.12 --with "pipecat-ai[runner,webrtc]==1.19.0" bot.py -t webrtc
```

**3. Open http://localhost:7860**, press **Connect**, allow the microphone, and say: **"I want a checkup on Friday at nine."**
Wear headphones, or the agent may hear itself.

This example doesn't read your name back before it books. A real agent should.

## Full experience

Your own agent, with a live LLM for what nobody planned.

**1. Set your keys.** Claude writes the conversation, once. Groq answers live. Deepgram hears and speaks.

```sh
export ANTHROPIC_API_KEY=...
export GROQ_API_KEY=...
export DEEPGRAM_API_KEY=...
```

**2. Choose the LLM and the voice** in your `agent.yaml`. [Start from this one](docs/YOUR-AGENT.md).

```yaml
build: { llm: anthropic/claude-opus-5-6 } # writes the conversation, before any call
call:
  llm: groq/openai/gpt-oss-20b # or one of openai/ or gemini/
  stt: deepgram/flux-general-en-v1.5
  voice: deepgram/aura-2-thalia-en # or elevenlabs/<model>/<voice id>
```

**3. Compile it and serve it.** Compiling costs money, and `--max-cost` is the most it may spend, in dollars.

```sh
./answr compile agent.yaml -o my-agent.answr --paid --max-cost 5
./answr serve my-agent.answr
```

Talk to it with the same `bot.py`: change `model` to `my-agent`.

## What you get

- **A plain agent file.** A prompt, a first message, tools and evals in YAML. No flow charts to draw.
- **One file to ship.** The [`.answr` format](spec/answr.md) is documented.
- **A server that fits your stack**, with OpenAI-style APIs: Chat Completions for text, and Realtime for speech.
- **Your choice of models**: the LLM that compiles, the one that answers live, and the voice.
- **Evals built in.** `answr eval` plays scripted calls and says which fail.
- **A fake for your tests.** `answr-fake` is the real engine with scripted models, so your tests are fast and free.

Not yet: simulated callers, and a judge that compares meaning.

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

In [our prototype](docs/ABOUT.md#what-the-prototype-showed) the caller waited 0.57 s instead of 2.12 s, but fewer calls were
completed. Closing that gap is the main job here.

## Connect your own app

- **[Pipecat](docs/PIPECAT.md)**: speech to speech as above, or Answr as its LLM, with any recognizer and voice.
- **Anything that speaks OpenAI's API**: [Chat Completions and Realtime](docs/SERVE.md), on your own server.
- **Your tests**: [`answr-fake`](docs/FAKES.md) is the real engine with scripted models, free and fast.

## Learn more

[Install](docs/INSTALL.md) · [Your own agent](docs/YOUR-AGENT.md) · [Architecture](docs/ARCHITECTURE.md) · [The agent file](spec/agent.md) ·
[The `.answr` format](spec/answr.md) · [An example](examples/dental) · [About Answr](docs/ABOUT.md)

Questions and ideas are welcome in [issues](https://github.com/fonoster/answr/issues) and on [Discord](https://discord.gg/4QWgSz4hTC).

[MIT](LICENSE), by [Fonoster Inc](https://fonoster.com).
