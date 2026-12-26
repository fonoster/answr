# /// script
# requires-python = ">=3.11,<3.14"
# dependencies = ["pipecat-ai[runner,webrtc]==1.19.0"]
# ///
"""Talk to your own agent in your browser, speech to speech: Answr hears and speaks, and Pipecat only brings the page and the
microphone. Run it with `uv run playground-live.py`, while `./answr serve <your agent>.answr` runs in another terminal."""

import contextlib
import json
import logging
import os
import socket
import sys
import threading
import time
import urllib.error
import urllib.request
import webbrowser

ANSWR = "http://127.0.0.1:26797/v1"
PAGE = "http://localhost:7860"
SERVE = "    ./answr serve my-agent.answr"


# ---- Before the big imports: what else it needs


def check_port():
    try:
        socket.create_connection(("localhost", int(PAGE.rpartition(":")[2])), timeout=1).close()
    except OSError:
        return  # free
    sys.exit(f"Another program is using {PAGE}, where the page of this one goes. Stop it, and run this again.")


def check_speech():
    try:
        urllib.request.urlopen(f"{ANSWR}/realtime?model={agent}")
    except urllib.error.HTTPError as err:  # always, because this isn't a WebSocket
        if b"no_speech" in err.read():
            sys.exit(
                f"{agent} can't hear or speak yet: Answr needs a Deepgram key for that. Stop Answr, set the key in its terminal, "
                "start it again, and run this again:\n\n    export DEEPGRAM_API_KEY=...\n"
            )


def find_agent():
    """The first agent that Answr serves."""
    try:
        return json.load(urllib.request.urlopen(f"{ANSWR}/models"))["data"][0]["id"]
    except (OSError, ValueError):
        sys.exit(f"Answr isn't running yet. Start it in another terminal, in this folder, and run this again:\n\n{SERVE}\n")


if __name__ == "__main__":
    check_port()
    agent = find_agent()
    check_speech()
    print("Starting. The first time, this can take a minute.", flush=True)  # what it imports next is big

os.environ["LOGURU_LEVEL"] = "ERROR"  # before Pipecat starts to log

from loguru import logger
from pipecat.frames.frames import EndWorkerFrame, LLMRunFrame
from pipecat.pipeline.pipeline import Pipeline
from pipecat.pipeline.worker import PipelineParams, PipelineWorker
from pipecat.processors.aggregators.llm_context import LLMContext
from pipecat.processors.aggregators.llm_response_universal import LLMContextAggregatorPair
from pipecat.runner.utils import create_transport
from pipecat.services.openai.realtime.llm import OpenAIRealtimeLLMService
from pipecat.workers.runner import WorkerRunner


def tell(line):
    print(line, file=sys.__stdout__, flush=True)


class Answr(OpenAIRealtimeLLMService):
    async def _receive_task_handler(self):
        await super()._receive_task_handler()  # until Answr ends the call
        self.set_audio_input_paused(True)
        await self.push_frame(EndWorkerFrame())


async def bot(runner_args):
    logger.remove()
    logger.add(sys.stderr, level="ERROR")
    transport = await create_transport(runner_args)
    answr = Answr(
        api_key="unused",  # or the apiKey of answr.yaml
        base_url=ANSWR.replace("http", "ws") + "/realtime",
        settings=Answr.Settings(model=agent),
    )
    user, assistant = LLMContextAggregatorPair(LLMContext())
    worker = PipelineWorker(
        Pipeline([transport.input(), user, answr, transport.output(), assistant]),
        params=PipelineParams(audio_in_sample_rate=24000),  # so Answr decides who speaks, and not Pipecat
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


def open_page():
    while True:
        time.sleep(0.5)
        try:
            urllib.request.urlopen(PAGE)
        except OSError:
            continue  # not yet
        opens = "Your browser opens." if webbrowser.open(PAGE) else f"Open {PAGE} in your browser."
        tell(f"\n{opens} Allow the microphone, press Connect, and talk.\n")
        return


if __name__ == "__main__":
    from pipecat.runner.run import main

    tell(f"You are about to call your agent {agent}. Speak the language that it was made for.")
    threading.Thread(target=open_page, daemon=True).start()
    sys.argv += ["-t", "webrtc"]
    logging.disable(logging.WARNING)
    logger.disable("pipecat.runner")
    logger.disable("pipecat.transports")
    with open(os.devnull, "w") as nowhere, contextlib.redirect_stdout(nowhere):  # Pipecat's own start lines
        main()
