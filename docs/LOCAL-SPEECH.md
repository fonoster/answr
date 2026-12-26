# Talk to an agent with free speech, on your computer

Hear and speak with two open models that run on your own computer. It costs nothing and needs no account, and your voice never
leaves the computer. [Pipecat](https://docs.pipecat.ai) joins them to Answr:

| | What it does | Size | Where it comes from |
| :--- | :--- | ---: | :--- |
| [Whisper](https://github.com/openai/whisper) `base.en` | Turns what you say into text. English only | 148 MB | [Hugging Face](https://huggingface.co/Systran/faster-whisper-base.en) |
| Answr | Decides what to say, and which tool to call | | [Install it](INSTALL.md) |
| [Kokoro](https://huggingface.co/hexgrad/Kokoro-82M) | Turns text into a voice | 354 MB | [kokoro-onnx](https://github.com/thewh1teagle/kokoro-onnx/releases/tag/model-files-v1.0) |

**You don't download the two models by hand.** Pipecat does it at the first call, and keeps them in `.cache/huggingface` and
`.cache/pipecat` in your home folder. Delete those to remove them.

You need [uv](https://docs.astral.sh/uv/getting-started/installation/), a microphone, and headphones, or the agent may hear itself.

## 1. Start an agent

In the folder of Answr. Leave it running:

```sh
./answr serve agents/dental.answr
```

It says that a live LLM and speech to speech are off. This needs neither.

## 2. Save the bot

As `bot.py`:

```python
# /// script
# requires-python = ">=3.11,<3.14"
# dependencies = [
#   "pipecat-ai[kokoro,runner,webrtc,whisper]==1.19.0",
#   "pipecat-ai[mlx-whisper]==1.19.0; sys_platform == 'darwin' and platform_machine == 'arm64'",
# ]
# ///
import uuid

from pipecat.frames.frames import EndWorkerFrame, LLMRunFrame
from pipecat.pipeline.pipeline import Pipeline
from pipecat.pipeline.worker import PipelineWorker
from pipecat.processors.aggregators.llm_context import LLMContext
from pipecat.processors.aggregators.llm_response_universal import LLMContextAggregatorPair
from pipecat.runner.utils import create_transport
from pipecat.services.kokoro.tts import KokoroTTSService
from pipecat.services.llm_service import FunctionCallParams
from pipecat.services.openai.llm import OpenAILLMService
from pipecat.services.whisper.stt import WhisperSTTService
from pipecat.workers.runner import WorkerRunner

visits = {}  # by the id of the tool call, so that the same call never books twice


async def check_availability(params: FunctionCallParams, day: str, time: str):
    """Check whether a day and time are open."""
    taken = {"outcome": "taken", "fields": {"offer_day": day, "offer_time": "10:30"}}
    await params.result_callback(taken if time == "09:00" else {"outcome": "open"})


async def book_visit(params: FunctionCallParams, service: str, day: str, time: str, name: str):
    """Book a visit."""
    visits[params.tool_call_id] = (service, day, time, name)
    print("Booked:", list(visits.values()))
    await params.result_callback({"outcome": "booked"})


class Answr(OpenAILLMService):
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
    stt = WhisperSTTService(settings=WhisperSTTService.Settings(model="base.en"))
    answr = Answr(
        api_key="unused",  # or the apiKey of answr.yaml
        base_url="http://127.0.0.1:26797/v1",
        default_headers={"Answr-Session": str(uuid.uuid4())},  # a new one for each call
        settings=Answr.Settings(model="dental"),  # the file of the agent, without .answr
    )
    tts = KokoroTTSService(settings=KokoroTTSService.Settings(voice="af_heart"))
    user, assistant = LLMContextAggregatorPair(LLMContext(tools=[check_availability, book_visit]))
    worker = PipelineWorker(Pipeline([transport.input(), stt, user, answr, tts, transport.output(), assistant]))

    @worker.rtvi.event_handler("on_client_ready")
    async def greet(rtvi):
        await worker.queue_frame(LLMRunFrame())  # nobody has spoken yet, so Answr greets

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

## 3. Call it

In a second terminal:

```sh
uv run bot.py -t webrtc
```

Open `http://localhost:7860`, allow the microphone and press **Connect**. Say *"I want a checkup on Friday at nine"*, and go on until it
books. The terminal shows `Booked:` and your visit.

The first start downloads up to 1.5 GB of Python packages and can take some minutes. The first call downloads the two models, so
the greeting takes a while too.

## Make it yours

- **Your bot runs the tools**, and Answr only asks for them. This one has two, and they pretend. Put your calendar in their place, or add
  the other tools of [the agent file](../examples/dental/agent.yaml). One that isn't in `tools` fails, and the agent says that it can't.
  [More about tools](PIPECAT.md#tools).
- **Whisper hears names badly?** Try a bigger one: `small.en` is 486 MB and `medium.en` 1.5 GB. Both are slower.
- **Another voice:** Kokoro has [many](https://huggingface.co/hexgrad/Kokoro-82M/blob/main/VOICES.md), such as `am_michael` or `bf_emma`.
- **Another language:** use a Whisper without `.en`, such as `small`, and set `language` in the settings of both. The agent has to
  speak it too.
- **The wait is mostly Whisper and Kokoro**, and Answr is a small part of it. The dental agent of a download has its lines recorded, so
  [`playground.py`](../README.md#quick-start) plays them and needs no Kokoro.
- **For real calls**, use [speech from a provider](PIPECAT.md#speech-to-speech).
