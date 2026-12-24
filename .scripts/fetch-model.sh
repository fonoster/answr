#!/usr/bin/env bash
# Downloads the matching model and ONNX Runtime, and checks both. What is already there and right is not downloaded again.
set -euo pipefail

cache="${ANSWR_CACHE:-$HOME/.cache/answr}"
model_url=https://huggingface.co/Qdrant/paraphrase-multilingual-MiniLM-L12-v2-onnx-Q/resolve/faf4aa4225822f3bc6376869cb1164e8e3feedd0
runtime_url=https://github.com/microsoft/onnxruntime/releases/download/v1.32.0

case "$(uname -s)-$(uname -m)" in
  Linux-x86_64)
    system=linux-x64 library=libonnxruntime.so
    runtime_sha256=bb169b7e374731730d2ae406fb39de7be4b315f413a9132efe896261c31bb503 ;;
  Linux-aarch64)
    system=linux-aarch64 library=libonnxruntime.so
    runtime_sha256=81a46251dd90da4122f4b9ceb4433f836fbc79ee1eddffca7c09033af81a1939 ;;
  Darwin-arm64)
    system=osx-arm64 library=libonnxruntime.dylib
    runtime_sha256=8ddca23f532b9d4fbb279ba9b08dab6c0ac94fdc9aec2eb44a1db7049216c043 ;;
  *)
    echo "ONNX Runtime 1.32.0 has no build for $(uname -s) on $(uname -m)" >&2
    exit 1 ;;
esac

# check FILE SHA256: deletes the file and stops when the digest is another one.
check() {
  local got
  if command -v sha256sum >/dev/null; then
    got=$(sha256sum <"$1")
  else
    got=$(shasum -a 256 <"$1")
  fi
  got=${got%% *}
  if [ "$got" != "$2" ]; then
    rm -f "$1"
    echo "deleted $1: its sha256 is $got, not $2" >&2
    exit 1
  fi
}

# fetch FILE URL SHA256
fetch() {
  if [ -e "$1" ]; then
    check "$1" "$3"
    echo "already there: $1"
    return
  fi
  echo "downloading $2"
  mkdir -p "$(dirname "$1")"
  # Under another name until it is complete and right, so an interrupted download isn't taken for a wrong file.
  curl --fail --location --silent --show-error --retry 3 --output "$1.part" "$2"
  check "$1.part" "$3"
  mv "$1.part" "$1"
}

archive=onnxruntime-$system-1.32.0
fetch "$cache/minilm/model_optimized.onnx" "$model_url/model_optimized.onnx" \
  634d0f66c29dc934c8fa72b8a4fe91dd4d420a22f1d82a241058d4316e659a99
fetch "$cache/minilm/tokenizer.json" "$model_url/tokenizer.json" \
  fa685fc160bbdbab64058d4fc91b60e62d207e8dc60b9af5c002c5ab946ded00
fetch "$cache/$archive.tgz" "$runtime_url/$archive.tgz" "$runtime_sha256"

runtime=$cache/onnxruntime-1.32.0
if [ ! -e "$runtime/lib/$library" ]; then
  echo "extracting $archive.tgz"
  rm -rf "$runtime" "$runtime.part"
  mkdir "$runtime.part"
  tar -xzf "$cache/$archive.tgz" -C "$runtime.part" --strip-components=1
  mv "$runtime.part" "$runtime"
fi
