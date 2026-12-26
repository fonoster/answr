# /// script
# requires-python = ">=3.11,<3.14"
# dependencies = ["pipecat-ai[runner,webrtc]==1.19.0", "faster-whisper==1.2.1", "ruamel.yaml==0.19.1"]
# ///
"""Talk to the dental agent of Answr in your browser. English only.

Pipecat brings the page and the microphone. Whisper hears you, on this computer. Answr decides what to say, and its recordings
play. The bookings are pretend. Run it with `uv run playground.py`, while `./answr serve agents/dental.answr` runs in another
terminal."""

import asyncio
import contextlib
import hashlib
import json
import logging
import os
import pathlib
import shutil
import socket
import sys
import threading
import time
import urllib.request
import uuid
import webbrowser
import zipfile

ANSWR = "http://127.0.0.1:26797/v1"
PAGE = "http://localhost:7860"
AGENT = pathlib.Path("agents/dental.answr")  # in the current folder, with its agent file, dental.yaml
SERVE = "    ./answr serve agents/dental.answr"


# ---- Before the big imports: what else it needs


def check_port():
    try:
        socket.create_connection(("localhost", int(PAGE.rpartition(":")[2])), timeout=1).close()
    except OSError:
        return  # free
    sys.exit(f"Another program is using {PAGE}, where the page of this one goes. Stop it, and run this again.")


def check_answr():
    for path in AGENT, AGENT.with_suffix(".yaml"):
        if not path.exists():
            sys.exit(f"This needs {path.as_posix()}, which isn't in this folder. Run it in the folder of the Answr download.")
    try:
        agents = [agent["id"] for agent in json.load(urllib.request.urlopen(f"{ANSWR}/models"))["data"]]
    except (OSError, ValueError):
        sys.exit(f"Answr isn't running yet. Start it in another terminal, in this folder, and run this again:\n\n{SERVE}\n")
    if AGENT.stem not in agents:
        sys.exit(f"Answr is running with another agent. Stop it, start it with this one, and run this again:\n\n{SERVE}\n")


if __name__ == "__main__":
    check_port()
    check_answr()
    print("Starting. The first time, this can take a minute.", flush=True)  # what it imports next is big

os.environ["LOGURU_LEVEL"] = "ERROR"  # before Pipecat starts to log
os.environ["CT2_VERBOSE"] = "-1"  # and Whisper

import httpx
import numpy as np
from faster_whisper import WhisperModel
from huggingface_hub import try_to_load_from_cache
from loguru import logger
from pipecat.adapters.llm.schemas.function_schema import FunctionSchema
from pipecat.frames.frames import EndWorkerFrame, LLMRunFrame, TranscriptionFrame, TTSAudioRawFrame
from pipecat.pipeline.pipeline import Pipeline
from pipecat.pipeline.worker import PipelineWorker
from pipecat.processors.aggregators.llm_context import LLMContext
from pipecat.processors.aggregators.llm_response_universal import LLMContextAggregatorPair
from pipecat.runner.utils import create_transport
from pipecat.services.openai.llm import OpenAILLMService
from pipecat.services.settings import STTSettings, TTSSettings
from pipecat.services.stt_service import SegmentedSTTService
from pipecat.services.tts_service import TTSService
from pipecat.utils.text.base_text_aggregator import Aggregation, TextType
from pipecat.utils.text.simple_text_aggregator import SimpleTextAggregator
from pipecat.utils.time import time_now_iso8601
from pipecat.workers.runner import WorkerRunner
from ruamel.yaml import YAML

WHISPER = pathlib.Path(os.environ.get("ANSWR_CACHE") or "~/.cache/answr").expanduser() / "whisper"
RATE = 24000  # samples per second of the recordings


def tell(line):
    print(line, file=sys.__stdout__, flush=True)


# ---- Hear: Whisper

QUESTION = """
To hear you, it needs a speech recognizer, Whisper, which runs on this computer. Which one should I download?
  1  base.en    148 MB  the fastest, and enough for this example
  2  small.en   486 MB  hears better, and is slower without an NVIDIA graphics card
  3  medium.en  1.5 GB  hears best, and is much slower without one
[1], or q to quit: """
TOKENIZER = "929c5252409436dce1b38a75d1abbcb5e132d170d8e324e4e04ed915fa2d22df"
VOCABULARY = "ff77588746d3a2595d32ab5b69ffd7b95ce2441ac57533cb66fc3eb575a115cf"
FILES = "config.json", "tokenizer.json", "vocabulary.txt", "model.bin"
MODELS = {  # the revision of each, and the SHA-256 of its files
    "base.en": (
        "3d3d5dee26484f91867d81cb899cfcf72b96be6c",
        "f3bc3821e9fc76a27bae538e11ae5b677dcdd352b4600429ce7951d398569aeb",
        TOKENIZER,
        VOCABULARY,
        "2a166925539a16005f14ff328359f9b9adb9dc4fb631bb3b227526862e93e2ef",
    ),
    "small.en": (
        "d1d751a5f8271d482d14ca55d9e2deeebbae577f",
        "666a9605530ac1f61fa8177f3702b4dacec9966749e42610839fcc32661d5fae",
        TOKENIZER,
        VOCABULARY,
        "62b2a45b05ee59acb4a5341b33ee35e041395d378d418a18acfe4c9e768ee37a",
    ),
    "medium.en": (
        "a29b04bd15381511a9af671baec01072039215e3",
        "4a1848ebabe7938d9797c15a2e8e4ce1d36e6fd4a43d096ae5955257c67c7962",
        TOKENIZER,
        VOCABULARY,
        "11b220779aea4c6f3ce9d2549c8a95ea869ed84066864b999531ef53e594fe5b",
    ),
}


def download(url, path):
    """The big one goes on from where the file ends."""
    with path.open("ab" if path.name == "model.bin" else "wb") as file:
        had = file.tell()
        ask = {"Range": f"bytes={had}-", "Accept-Encoding": "identity"}
        with httpx.stream("GET", url, headers=ask, follow_redirects=True, timeout=60) as web:
            if web.status_code == 416:  # nothing is left to send
                return
            web.raise_for_status()
            if not web.headers.get("Content-Range", "").startswith(f"bytes {had}-"):  # it sends all of it
                file.truncate(had := 0)
                if web.status_code == 206:
                    raise httpx.HTTPError("The server sent another part than the one I asked for.")
            total, start = had + int(web.headers.get("Content-Length", 0)), time.monotonic()
            for data in web.iter_bytes(100_000):
                file.write(data)
                speed = (file.tell() - had) / (time.monotonic() - start)
                if total > 100_000_000:  # the others take a moment
                    left = (total - file.tell()) / speed
                    left = f"{left / 60:.0f} min" if left > 90 else f"{left:.0f} s"
                    line = f"{file.tell() / 1e6:.0f} of {total / 1e6:.0f} MB   {speed / 1e6:.1f} MB/s   {left} left"
                    print(f"\r  {line:<60}", end="\n" if file.tell() == total else "", flush=True)


def sha256(path):
    with path.open("rb") as file:
        return hashlib.file_digest(file, "sha256").hexdigest()


def find_whisper():
    """The last one that was downloaded, or one that another program left in the cache of Hugging Face."""
    if here := [WHISPER / name for name in MODELS if (WHISPER / name).exists()]:
        return max(here, key=lambda folder: folder.stat().st_mtime)
    for name, (revision, *_) in MODELS.items():
        found = [try_to_load_from_cache(f"Systran/faster-whisper-{name}", file, revision=revision) for file in FILES]
        if all(isinstance(path, str) for path in found):
            return pathlib.Path(found[0]).parent


def get_whisper():
    if found := find_whisper():
        return found
    if not sys.stdin.isatty():
        sys.exit("It needs to ask which speech recognizer to download. Run this once in a terminal.")
    try:  # Held until this function ends. Unlike a file, a crash frees it.
        alone = socket.create_server(("127.0.0.1", 26798))
    except OSError:
        sys.exit("Another playground is downloading it already. Wait until that one is done.")
    names = {"": "base.en", "1": "base.en", "2": "small.en", "3": "medium.en"}
    while (answer := input(QUESTION).strip().lower()) not in names:
        if answer == "q":
            sys.exit("Nothing was downloaded.")
    name = names[answer]
    revision, *digests = MODELS[name]
    part = WHISPER / f"{name}.part"  # so that half a download isn't taken for a whole one
    part.mkdir(parents=True, exist_ok=True)
    try:
        for file in FILES:
            download(f"https://huggingface.co/Systran/faster-whisper-{name}/resolve/{revision}/{file}", part / file)
    except KeyboardInterrupt:
        sys.exit("\nStopped. Run this again to go on from there.")
    except httpx.HTTPError as err:
        reason = f"({err or type(err).__name__})"
        sys.exit(f"\nThe download stopped. Check your connection, and run this again to go on from there.\n{reason}")
    if [sha256(part / file) for file in FILES] != digests:
        shutil.rmtree(part)
        sys.exit("The download is damaged, so I deleted it. Run this again.")
    part.touch()  # the last one that was chosen
    tell(f"To choose another one later, delete {WHISPER / name}")
    return part.rename(WHISPER / name)


def hear(sound):
    segments, _ = whisper.transcribe(sound, language="en", beam_size=1, condition_on_previous_text=False)
    return " ".join(s.text.strip() for s in segments).strip()


class Whisper(SegmentedSTTService):
    """Pipecat gives it each thing that you say, once you stop."""

    wants_wav_segments = False  # but plain samples
    segment_sample_rate = 16000

    def __init__(self):
        super().__init__(settings=STTSettings(model=None, language=None))

    async def run_stt(self, audio):
        text = await asyncio.to_thread(hear, np.frombuffer(audio, np.int16).astype(np.float32) / 32768)
        if text:
            tell(f"You:   {text}")
            yield TranscriptionFrame(text, self._user_id, time_now_iso8601(), None)


# ---- Think: Answr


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


def pretend_tools(path):
    """The tools of an agent file. Answr asks for them and never runs them: this does, as your own app would. These only pretend:
    they answer what evals.toolResults in that file says. A real one must not do the work of the same params.tool_call_id twice."""
    agent = YAML(typ="safe").load(path)
    results = agent.get("evals", {}).get("toolResults", [])

    async def answer(params):
        name, given = params.function_name, params.arguments
        fits = (r["result"] for r in results if r["tool"] == name and r.get("parameters", {}).items() <= given.items())
        result = next(fits, {"outcome": "error"})
        tell(f"Tool:  {name} {json.dumps(given)} -> {json.dumps(result)}")
        await params.result_callback(result)

    # Answr looks only at the names. It knows the parameters.
    return [FunctionSchema(t["name"], t["description"], {}, [], answer) for t in agent.get("tools", [])]


# ---- Speak: the recordings in the .answr file


class WholeLines(SimpleTextAggregator):
    """Answr sends each line whole, and a recording is of a whole line. Pipecat would cut it into sentences."""

    async def aggregate(self, text):
        yield Aggregation(text=text.strip(), type=TextType.SENTENCE)


class Recordings(TTSService):
    """To say what isn't recorded, as with a live LLM, use a text-to-speech service of Pipecat instead."""

    def __init__(self):
        settings = TTSSettings(model=None, voice=None, language=None)
        super().__init__(sample_rate=RATE, push_start_frame=True, push_stop_frames=True, settings=settings)
        self._text_aggregator = WholeLines()

    async def run_tts(self, text, context_id):
        tell(f"Agent: {text}")
        name = hashlib.sha256(f"{clips['voice']}\n{text}".encode()).hexdigest()
        if name not in clips["clips"]:
            tell("       (this isn't recorded, so you can't hear it)")
            return
        await self.stop_ttfb_metrics()
        sound = decode(bundle.read(f"speech/clips/{name}.wav")[58:])  # after the header
        for i in range(0, len(sound), RATE // 5):  # 100 ms
            yield TTSAudioRawFrame(sound[i : i + RATE // 5], RATE, 1, context_id=context_id)


def decode(ulaw):
    """G.711 µ-law, as on the phone, to 16-bit samples."""
    u = ~np.frombuffer(ulaw, np.uint8)
    size = (((u & 15).astype(np.int32) * 8 + 132) << (u >> 4 & 7)) - 132
    return np.where(u & 128, -size, size).astype(np.int16).tobytes()


# ---- One call


async def bot(runner_args):
    logger.remove()
    logger.add(sys.stderr, level="ERROR")
    transport = await create_transport(runner_args)
    answr = Answr(
        api_key="unused",
        base_url=ANSWR,
        default_headers={"Answr-Session": str(uuid.uuid4())},  # a new one for each call
        settings=Answr.Settings(model=AGENT.stem),
    )
    user, assistant = LLMContextAggregatorPair(LLMContext(tools=pretend_tools(AGENT.with_suffix(".yaml"))))
    worker = PipelineWorker(
        Pipeline([transport.input(), Whisper(), user, answr, Recordings(), transport.output(), assistant])
    )

    @worker.rtvi.event_handler("on_client_ready")
    async def greet(rtvi):
        await worker.queue_frame(LLMRunFrame())  # nobody has spoken yet, so Answr greets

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
        tell(f'\n{opens} Allow the microphone, press Connect, and say: "I need a checkup on Friday at nine."\n')
        return


if __name__ == "__main__":
    from pipecat.runner.run import main

    tell("You are about to call a dental clinic. Speak English: it doesn't understand other languages yet.")
    whisper = WhisperModel(str(get_whisper()), compute_type="int8")
    hear(np.zeros(16000, np.float32))  # the first time is slow
    bundle = zipfile.ZipFile(AGENT)
    clips = json.loads(bundle.read("speech/index.json"))
    threading.Thread(target=open_page, daemon=True).start()
    sys.argv += ["-t", "webrtc"]
    logging.disable(logging.WARNING)
    logger.disable("pipecat.runner")
    logger.disable("pipecat.transports")
    with open(os.devnull, "w") as nowhere, contextlib.redirect_stdout(nowhere):  # Pipecat's own start lines
        main()
