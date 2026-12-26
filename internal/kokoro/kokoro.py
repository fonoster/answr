# /// script
# requires-python = ">=3.11,<3.14"
# dependencies = ["kokoro-onnx==0.6.1", "numpy"]
# ///
"""The voice of the ready-made agents, for main.go. Usage: kokoro.py <directory that keeps the model and the sentences>"""

import hashlib
import json
import pathlib
import re
import struct
import sys
import urllib.request
import wave

import numpy as np
from kokoro_onnx import Kokoro

VOICE, RATE = "af_heart", 24000
MODEL = "https://github.com/thewh1teagle/kokoro-onnx/releases/download/model-files-v1.0/"
FILES = {
    "kokoro-v1.0.onnx": "7d5df8ecf7d4b1878015a32686053fd0eebe2bc377234608764cc0ef3636a6c5",
    "voices-v1.0.bin": "bca610b8308e8d99f32e6fe4197e7ec01679264efed0cac9140fe9c29f1fbf7d",
}
folder = pathlib.Path(sys.argv[1])


def fetch(name):
    path = folder / name
    if not path.exists():
        folder.mkdir(parents=True, exist_ok=True)
        part = path.with_suffix(".part")  # so that half a file isn't taken for a whole one
        urllib.request.urlretrieve(MODEL + name, part)
        part.replace(path)
    with path.open("rb") as f:
        assert hashlib.file_digest(f, "sha256").hexdigest() == FILES[name], f"{path} is not the right file"
    return str(path)


def trim(samples):
    """Kokoro begins with silence, which the caller would wait for."""
    loud = np.nonzero(np.abs(samples) > 0.01)[0]
    return samples[max(0, loud[0] - RATE // 50) : loud[-1] + RATE // 8]


def say(sentence):
    """Many lines share a sentence, so each one is kept."""
    path = folder / "sentences" / (hashlib.sha256(f"{VOICE}\n{sentence}".encode()).hexdigest()[:32] + ".wav")
    if not path.exists():
        path.parent.mkdir(parents=True, exist_ok=True)
        samples, rate = kokoro.create(sentence, voice=VOICE, lang="en-us")
        assert rate == RATE
        part = path.with_suffix(".part")
        with wave.open(str(part), "wb") as f:
            f.setnchannels(1), f.setsampwidth(2), f.setframerate(RATE)
            f.writeframes((trim(samples) * 32767).astype(np.int16).tobytes())
        part.replace(path)
    with wave.open(str(path)) as f:
        return f.readframes(f.getnframes())


kokoro = Kokoro(fetch("kokoro-v1.0.onnx"), fetch("voices-v1.0.bin"))
for line in sys.stdin:
    pcm = b"".join(say(sentence) for sentence in re.split(r"(?<=[.!?]) ", json.loads(line)))
    sys.stdout.buffer.write(struct.pack("<I", len(pcm)) + pcm)
    sys.stdout.buffer.flush()
