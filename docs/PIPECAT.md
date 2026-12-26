# Connect Pipecat

[Pipecat](https://docs.pipecat.ai) can connect to Answr in two ways: speech to speech, or with Answr as its LLM.

Two scripts are ready to run, and to copy from: [`playground-live.py`](../examples/playground-live.py) for the first way, and
[`playground.py`](../examples/playground.py) for the second, with Whisper on your computer and the recordings of the dental agent. Below is the least that each way needs.

## Speech to speech

Answr takes the audio itself, so Pipecat needs no speech to text and no
voice. **Answr hears with Deepgram or ElevenLabs, which costs money:** set `DEEPGRAM_API_KEY`, `ELEVENLABS_API_KEY` or both before you start
[`answr serve`](SERVE.md#calls-over-audio), as `call.stt` and `call.voice` of your agent ask. With an
`answr.yaml` that has an `apiKey`, give it to the bot as `api_key`.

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
        base_url="ws://127.0.0.1:26797/v1/realtime",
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

Save it as `bot.py`, set `model` to your agent, and run it:

```sh
uv run --python 3.12 --with "pipecat-ai[runner,webrtc]==1.19.0" bot.py -t webrtc
```

- **Keep `LLMContext()` empty**, without instructions or an earlier conversation. Answr refuses them: its behavior is in the
  bundle, and an old "yes" must not book anything.
- **Keep `audio_in_sample_rate=24000`.** At the 16000 that is Pipecat's default, it also runs its own voice detection, and
  Answr already decides who speaks. Pipecat says in its log that it has none, which is right.
- **So far it is tested with a scripted recognizer**, and not with Deepgram or ElevenLabs. [What Answr sends and
  takes](ARCHITECTURE.md#speech-interface).

## Answr as the LLM

Pipecat brings the microphone, the speech to text and the voice, and Answr is its LLM. This bot lets
you talk to the dental agent in your browser. Whisper and Kokoro run on your machine, so it needs no account and costs nothing.

First [download Answr](INSTALL.md) and serve the dental agent, with its pretend bookings. Leave it running:

```sh
./answr serve agents/dental.answr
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
        base_url="http://127.0.0.1:26797/v1",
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

- **`model` is the name of the agent**: its file, without `.answr`.
  For another agent, serve its bundle and change the name.
- **Use a new `Answr-Session` for each call.** With an old one, Answr goes on with the old call.
- **Never use `EagerUserTurnStrategies`.** It asks for a reply before the caller is done and may throw it away, and a booking
  can't be thrown away.
- **The caller can speak over the agent.** Pipecat sends back only the sentences that played to the end. If the question
  wasn't one of them, a "yes" doesn't book anything and Answr asks again.
- **Any speech service of Pipecat works.** Here most of the wait is Whisper and Kokoro, and Answr took about 15 ms of it.
  A bigger Whisper, such as `small.en`, may hear names better, and is slower.
