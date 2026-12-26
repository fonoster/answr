# /// script
# requires-python = ">=3.11,<3.14"
# dependencies = ["pipecat-ai[runner,webrtc]==1.19.0", "faster-whisper==1.2.1", "kokoro-onnx==0.6.1"]
# ///
"""Call an agent of Answr on the swarm page. Run it in the folder that has agents/, such as the download of Answr:

    uv run <this folder>/demo.py

When Answr can hear and speak, with a Deepgram key, it does. If not, Whisper hears you here, and the recordings of the agent play,
as in examples/playground.py. Kokoro says what isn't recorded, such as the words of a live LLM. With DEEPGRAM_API_KEY set only for
this demo, and not for Answr, Flux hears you instead of Whisper."""

import asyncio
import concurrent.futures
import contextlib
import functools
import hashlib
import json
import logging
import os
import pathlib
import re
import sys
import threading
import time
import typing
import urllib.error
import urllib.request
import uuid
import webbrowser
import zipfile

if __name__ == "__main__":
    print("Starting. The first time, this can take a minute.", flush=True)

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parents[2] / "examples"))

import numpy as np
import playground  # examples/playground.py
from fastapi.responses import HTMLResponse
from kokoro_onnx import Kokoro
from pipecat.audio.vad.silero import SileroVADAnalyzer
from pipecat.audio.vad.vad_analyzer import VADParams
from pipecat.frames.frames import (
    EndWorkerFrame,
    LLMRunFrame,
    OutputTransportMessageFrame,
    OutputTransportMessageUrgentFrame,
    TTSAudioRawFrame,
)
from pipecat.observers.user_bot_latency_observer import UserBotLatencyObserver
from pipecat.pipeline.pipeline import Pipeline
from pipecat.pipeline.worker import PipelineParams, PipelineWorker
from pipecat.processors.aggregators.llm_context import LLMContext
from pipecat.processors.aggregators.llm_response_universal import LLMContextAggregatorPair, LLMUserAggregatorParams
from pipecat.runner.utils import create_transport
from pipecat.services.deepgram.flux.stt import DeepgramFluxSTTService
from pipecat.services.openai.realtime.llm import OpenAIRealtimeLLMService
from pipecat.workers.runner import WorkerRunner

ANSWR = "http://127.0.0.1:26797"
PAGE = "http://localhost:7860"
AGENTS = pathlib.Path("agents")  # in the current folder: <agent>.answr, and <agent>-tools.json for its pretend tools
SERVE = "./answr serve agents/dental.answr"


# ---- The agents that can be called


def ask(path, **options):
    """The status and the body of what Answr says."""
    try:
        with urllib.request.urlopen(urllib.request.Request(ANSWR + path, **options), timeout=5) as answer:
            return answer.status, answer.read()
    except urllib.error.HTTPError as err:
        return err.code, err.read()


def is_fake():
    """answr-fake has scripted tools, and nothing that really hears or speaks."""
    return ask("/providers/tools/requests")[0] == 200


def answr_speaks(agent):
    return b"no_speech" not in ask(f"/v1/realtime?model={agent}")[1] and not is_fake()


class Bundle(typing.NamedTuple):
    file: zipfile.ZipFile
    name: str
    language: str
    voice: str  # of the recordings
    clips: dict


@functools.lru_cache
def read(path, _changed):
    file = zipfile.ZipFile(path)
    agent = json.loads(file.read("graph.json"))["agent"]
    index = "speech/index.json"
    speech = json.loads(file.read(index)) if index in file.namelist() else {"voice": "", "clips": {}}
    return Bundle(file, agent["name"], agent["language"], speech["voice"], speech["clips"])


def bundle_of(agent):
    """None when it isn't in this folder."""
    path = AGENTS / f"{agent}.answr"
    return read(path, path.stat().st_mtime) if path.is_file() else None


def describe(agent):
    """What the page shows of an agent. A reason says why it can't be called."""
    bundle = bundle_of(agent)
    about = {"id": agent, "name": bundle.name if bundle else agent, "reason": ""}
    if answr_speaks(agent):
        return about
    if not bundle:
        about["reason"] = f"{AGENTS}/{agent}.answr isn't in this folder, so its recordings can't play."
    elif not bundle.clips:
        about["reason"] = "It has no recordings to play."
    elif not bundle.language.startswith("en"):
        about["reason"] = "Whisper only understands English here, and this agent doesn't speak it."
    elif not hasattr(playground, "whisper") and not os.environ.get("DEEPGRAM_API_KEY"):
        about["reason"] = "Whisper didn't start, because Answr could hear by itself. Start this demo again."
    return about


def agents():
    try:
        models = json.loads(ask("/v1/models")[1])["data"]
    except (OSError, ValueError, KeyError):
        return {"error": "Answr isn't running. Start it in another terminal, in this folder:", "command": SERVE}
    return {"agents": [describe(model["id"]) for model in models]}


# ---- What the page is told. Each message queues behind the sound before it, so it is on time.


def message(stage, **more):
    return OutputTransportMessageFrame({"stage": stage, **more})


class Turns:
    """Counts the caller's turns, and how long Answr takes from the caller's words to its own."""

    turn, asked, took, measured = 0, None, None, 0

    def heard(self, text):
        self.turn, self.asked, self.took = self.turn + 1, time.monotonic(), None
        return message("Turn", id=self.turn, text=text)

    def playing(self, text, bundle, speaks=True):
        """Without a recording, the line is live if Answr speaks. If not, nobody can hear it."""
        took, self.asked = self.asked and round((time.monotonic() - self.asked) * 1000), None
        self.took = took if took is not None else self.took
        length = recording(text, bundle) if bundle else None
        kind = "unknown" if not bundle else "recorded" if length else "live" if speaks else "unheard"
        return message("Playing", turn=self.turn, text=text, kind=kind, secs=length, took=took)


def recording(text, bundle):
    """How long the recording of a line is, or None without one. Answr plays a recording whenever there is one, but over
    /v1/realtime it says so only at the end of the reply. So this looks in the bundle, by the same name."""
    name = hashlib.sha256(f"{bundle.voice}\n{text}".encode()).hexdigest()
    if name in bundle.clips:
        return (
            bundle.file.getinfo(f"speech/clips/{name}.wav").file_size - 58
        ) / 24000  # a header, then a byte for each sample


# ---- One way to call: Answr hears and speaks


class Speech(OpenAIRealtimeLLMService):
    def __init__(self, turns, bundle, **options):
        super().__init__(**options)
        self.turns, self.bundle = turns, bundle

    async def handle_evt_input_audio_transcription_completed(self, evt):
        await self.push_frame(self.turns.heard(evt.transcript))
        self.turns.asked = None  # Answr has the reply by now, so its own time can't be measured here
        await super().handle_evt_input_audio_transcription_completed(evt)

    async def _handle_evt_audio_transcript_delta(self, evt):  # one whole line
        await self.push_frame(self.turns.playing(evt.delta.strip(), self.bundle))
        await super()._handle_evt_audio_transcript_delta(evt)

    async def _receive_task_handler(self):
        await super()._receive_task_handler()  # until Answr ends the call
        self.set_audio_input_paused(True)
        await self.push_frame(EndWorkerFrame())


def answr_speech(agent, turns):
    speech = Speech(
        turns,
        bundle_of(agent),
        api_key="unused",
        base_url=ANSWR.replace("http", "ws") + "/v1/realtime",
        settings=Speech.Settings(model=agent),
    )
    return [], speech, [], PipelineParams(audio_in_sample_rate=24000)


# ---- The other: Whisper hears, the recordings play, and Kokoro says the rest. The parts are those of examples/playground.py.


VOICE = playground.WHISPER.parent / "kokoro"
VOICE_FROM = "https://github.com/thewh1teagle/kokoro-onnx/releases/download/model-files-v1.0/"
VOICE_FILES = {
    "kokoro-v1.0.onnx": "7d5df8ecf7d4b1878015a32686053fd0eebe2bc377234608764cc0ef3636a6c5",
    "voices-v1.0.bin": "bca610b8308e8d99f32e6fe4197e7ec01679264efed0cac9140fe9c29f1fbf7d",
}
kokoro = None
mouth = concurrent.futures.ThreadPoolExecutor(1)  # one thread for Kokoro, which takes a second to start on each new one


def get_voice():
    """Without it, a line that isn't recorded is only shown."""
    missing = [name for name in VOICE_FILES if not (VOICE / name).exists()]
    if missing:
        question = "\nTo say what isn't recorded, it needs a voice, Kokoro, which runs on this computer. Download its 354 MB? [y/N] "
        if not sys.stdin.isatty() or input(question).strip().lower() not in ("y", "yes"):
            return None
        VOICE.mkdir(parents=True, exist_ok=True)
    for name in missing:
        part = VOICE / f"{name}.part"  # so that half a download isn't taken for a whole one
        try:
            playground.download(VOICE_FROM + name, part)
        except playground.httpx.HTTPError as err:
            sys.exit(
                f"\nThe download stopped. Check your connection, and run this again.\n({err or type(err).__name__})"
            )
        if playground.sha256(part) != VOICE_FILES[name]:
            part.unlink()
            sys.exit("The download is damaged, so I deleted it. Run this again.")
        part.rename(VOICE / name)
    return Kokoro(*(str(VOICE / name) for name in VOICE_FILES))


def speak(sentence, voice):
    """16-bit samples, without the silence that Kokoro begins with."""
    try:
        samples, _ = kokoro.create(sentence, voice=voice, lang="en-us")
    except ValueError:  # nothing in it can be spoken, such as "-"
        return b""
    loud = np.nonzero(np.abs(samples) > 0.01)[0]
    if not len(loud):
        return b""
    samples = samples[max(0, loud[0] - playground.RATE // 50) : loud[-1] + playground.RATE // 8]
    return (samples * 32767).astype(np.int16).tobytes()


class Text(playground.Answr):
    def __init__(self, turns, **options):
        super().__init__(**options)
        self.turns = turns

    async def get_chat_completions(self, context):
        said = [m["content"] for m in context.get_messages() if m["role"] == "user"]
        if said:  # and nothing yet when it greets
            if not hasattr(playground, "whisper"):  # which tells it by itself
                playground.tell(f"You:   {said[-1]}")
            await self.push_frame(self.turns.heard(said[-1]))
        return await super().get_chat_completions(context)


class Recordings(playground.Recordings):
    def __init__(self, turns, bundle):
        super().__init__()
        self.turns, self.bundle = turns, bundle

    async def run_tts(self, text, context_id):
        yield self.turns.playing(text, self.bundle, speaks=kokoro is not None)
        if kokoro is None or recording(text, self.bundle):
            async for frame in super().run_tts(text, context_id):
                yield frame
            return
        playground.tell(f"Agent: {text}")
        maker, _, voice = self.bundle.voice.partition("/")
        for sentence in re.split(r"(?<=[.!?]) +", text):  # so that the first one doesn't wait for the others
            voice = voice if maker == "kokoro" else "af_heart"
            sound = await asyncio.get_running_loop().run_in_executor(mouth, speak, sentence, voice)
            await self.stop_ttfb_metrics()
            for i in range(0, len(sound), playground.RATE // 5):  # 100 ms
                yield TTSAudioRawFrame(sound[i : i + playground.RATE // 5], playground.RATE, 1, context_id=context_id)


def ears(bundle):
    """Flux also says when the caller is done. Its eager mode stays off, so that Answr doesn't act on half a sentence.
    A connection lost in the middle of one still ends it there."""
    if key := os.environ.get("DEEPGRAM_API_KEY"):
        wants = json.loads(bundle.file.read("speech.json"))["stt"]  # a bundle with recordings always has it
        return DeepgramFluxSTTService(
            api_key=key, settings=DeepgramFluxSTTService.Settings(model=wants.partition("/")[2])
        )
    return playground.Whisper()


def whisper_and_recordings(agent, turns):
    bundle = bundle_of(agent)
    playground.bundle, playground.clips = bundle.file, {"voice": bundle.voice, "clips": bundle.clips}
    pretend = AGENTS / f"{agent}-tools.json"
    if pretend.is_file() and is_fake():  # answr serve reads that file by itself
        script = json.dumps({"script": json.loads(pretend.read_text())}).encode()
        ask("/providers/tools", data=script, method="PUT")
    text = Text(
        turns,
        api_key="unused",
        base_url=ANSWR + "/v1",
        default_headers={"Answr-Session": str(uuid.uuid4())},  # a new one for each call
        settings=Text.Settings(model=agent),
    )
    return [ears(bundle)], text, [Recordings(turns, bundle)], PipelineParams()


async def bot(runner_args):  # one call
    playground.logger.remove()
    playground.logger.add(sys.stderr, level="ERROR")
    agent, turns = runner_args.body["agent"], Turns()
    way = answr_speech if await asyncio.to_thread(answr_speaks, agent) else whisper_and_recordings
    ears, answr, voice, params = way(agent, turns)
    transport = await create_transport(runner_args)
    hears = None
    if any(
        isinstance(part, DeepgramFluxSTTService) for part in ears
    ):  # Flux ends the turns. This is only for the meter.
        hears = LLMUserAggregatorParams(
            vad_analyzer=SileroVADAnalyzer(params=VADParams(stop_secs=0.1)),
            user_turn_stop_timeout=30,  # it starts with that detector, and Flux can take more than the usual 5 seconds
        )
    user, assistant = LLMContextAggregatorPair(LLMContext(), user_params=hears)
    meter = UserBotLatencyObserver()  # from the last sound of the caller until the agent starts to speak, on this side
    worker = PipelineWorker(
        Pipeline([transport.input(), *ears, user, answr, *voice, transport.output(), assistant]),
        params=params,
        observers=[meter],
        enable_rtvi=False,  # the messages of Pipecat's own page
    )

    @meter.event_handler("on_latency_measured")
    async def measured(_, secs):
        if turns.turn == turns.measured:  # a second line after a pause can fire it again
            return
        turns.measured = turns.turn
        frame = OutputTransportMessageUrgentFrame(  # it doesn't wait for the sound
            {"stage": "Latency", "turn": turns.turn, "ms": round(secs * 1000), "took": turns.took}
        )
        await worker.queue_frame(frame)

    @transport.event_handler("on_client_connected")
    async def greet(transport, client):
        await worker.queue_frame(LLMRunFrame())

    @transport.event_handler("on_client_disconnected")
    async def hang_up(transport, client):
        await worker.cancel()

    runner = WorkerRunner(handle_sigint=runner_args.handle_sigint)
    await runner.add_workers(worker)
    await runner.run()


# ---- The page


def open_page():
    while True:
        time.sleep(0.5)
        try:
            urllib.request.urlopen(PAGE)
        except OSError:
            continue  # not yet
        playground.tell("Your browser opens." if webbrowser.open(PAGE) else f"Open {PAGE} in your browser.")
        return


if __name__ == "__main__":
    from pipecat.runner.run import app, main

    def needs_whisper():
        try:
            return not any(answr_speaks(model["id"]) for model in json.loads(ask("/v1/models")[1])["data"])
        except (OSError, ValueError, KeyError):
            return True  # it isn't running yet

    if needs_whisper():
        if not os.environ.get("DEEPGRAM_API_KEY"):
            playground.whisper = playground.WhisperModel(str(playground.get_whisper()), compute_type="int8")
            playground.hear(np.zeros(16000, np.float32))  # the first time is slow
        try:
            kokoro = get_voice()
        except (KeyboardInterrupt, EOFError):
            sys.exit("\nStopped.")
        if kokoro:
            mouth.submit(speak, "Hello.", "af_heart").result()
    page = pathlib.Path(__file__).with_name("swarm.html").read_text()

    @app.get("/", include_in_schema=False)
    async def swarm():
        return HTMLResponse(page, headers={"Cache-Control": "no-store"})

    @app.get("/agents", include_in_schema=False)
    def listed():
        return agents()

    threading.Thread(target=open_page, daemon=True).start()
    sys.argv += ["-t", "webrtc"]
    logging.disable(logging.WARNING)
    playground.logger.disable("pipecat.runner")
    playground.logger.disable("pipecat.transports")
    with open(os.devnull, "w") as nowhere, contextlib.redirect_stdout(nowhere):  # Pipecat's own start lines
        main()
