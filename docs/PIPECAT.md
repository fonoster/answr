# Connect Pipecat

[Pipecat](https://docs.pipecat.ai) gives an agent of Answr a voice call. For a chat you don't need it: see
[`SERVE.md`](SERVE.md#book-a-visit). It can connect in two ways: speech to speech, or with Answr as its LLM.

Two scripts are ready to run, and to copy from: [`playground-live.py`](../demos/playground-live.py) for the first way, and
[`playground.py`](../demos/playground.py) for the second, with Whisper on your computer and the recordings of the dental agent.
Their tools are pretend: they answer what `evals.toolResults` in the agent file says. Below is the least that each way needs.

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

- **`LLMContext()` takes only the [tools](#tools).** Don't give it an earlier conversation. Answr refuses one: an old "yes" must not
  book anything.
- **Keep `audio_in_sample_rate=24000`.** At the 16000 that is Pipecat's default, it also runs its own voice detection, and
  Answr already decides who speaks. Pipecat says in its log that it has none, which is right.
- **So far it is tested with a scripted recognizer**, and not with Deepgram or ElevenLabs. [What Answr sends and
  takes](ARCHITECTURE.md#speech-interface).

## Answr as the LLM

Pipecat brings the microphone, the speech to text and the voice, and Answr is its `OpenAILLMService`:

```python
answr = Answr(
    api_key="unused",  # or the apiKey of answr.yaml
    base_url="http://127.0.0.1:26797/v1",
    default_headers={"Answr-Session": str(uuid.uuid4())},  # a new one for each call
    settings=Answr.Settings(model="dental"),
)
```

[Talk to an agent with free speech](LOCAL-SPEECH.md) has the whole bot, with the tools, and the few lines of `Answr` that hang up
after the goodbye. It uses Whisper and Kokoro, but **any speech service of Pipecat works**: change `stt` and `tts`.

- **`model` is the name of the agent**: its file, without `.answr`. For another agent, serve its bundle and change the name.
- **Use a new `Answr-Session` for each call.** Pipecat cuts the history when the caller speaks over the agent, and this is how Answr
  still knows the call. With an old one, Answr goes on with the old call.
- **Never use `EagerUserTurnStrategies`.** It asks for a reply before the caller is done and may throw it away, and a booking
  can't be thrown away.
- **The caller can speak over the agent.** Pipecat sends back only the sentences that played to the end. If the question
  wasn't one of them, a "yes" doesn't book anything and Answr asks again.

## Tools

**Answr never runs a tool. Your bot does**, in both ways, with Pipecat's own function calling. Write a function with the name that
the agent file gives the tool, and its parameters. It answers with one of the tool's `outcomes`:

```python
from pipecat.services.llm_service import FunctionCallParams

visits = {}  # by the id of the tool call, so that the same call never books twice


async def book_visit(params: FunctionCallParams, service: str, day: str, time: str, name: str):
    """Book a visit."""
    visits[params.tool_call_id] = (service, day, time, name)
    await params.result_callback({"outcome": "booked"})
```

Then give it to the context, in place of `LLMContext()`:

```python
LLMContext(tools=[book_visit])
```

- **Run each `params.tool_call_id` once.** Answr can ask for a tool again with the same id, as when the caller speaks while it runs and
  Pipecat stops the function. If the visit was booked, answer again and don't book again.
- **A tool that you don't offer fails at once**, and the agent says that it can't.
- **Leave `cancel_on_interruption` as it is.** With `False`, Pipecat doesn't wait for the result, and Answr has to.
