# Install Answr

The commands for a Mac with Apple silicon and macOS 14 or newer are in the [README](../README.md#quick-start).
`answr setup` downloads the model that understands the caller, once:
265 MB on Linux, 291 MB on a Mac, 349 MB on Windows.

- **Downloads are kept** in `.cache/answr` in your home folder, or in `$ANSWR_CACHE`: this model, and the playground's Whisper in `whisper/`.
- **To start over**, `answr setup --no-cache` downloads its model again. It leaves Whisper alone.

## Linux and Windows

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

On Windows, write `.\answr` wherever the documentation has `./answr`, and `$env:NAME = "..."` instead of `export NAME=...`.

Then call the dental agent as in the [README](../README.md#quick-start). On Windows, write `curl.exe` instead of `curl`.

## Talk to an agent by typing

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
Agent: So that's a checkup on Friday at ten thirty. Shall I book it?
You: yes
Agent: You're all set for Friday at ten thirty. If you're new here, please come ten minutes early to fill in a form. Is there anything else I can help you with?
You: no that's all, thanks
Agent: Thanks for calling. Have a great day!
```

Between the lines, it also prints what it heard and what it asked of the booking system.

The folder `agents/` has every ready-made agent, each with its fake tools in `<agent>-tools.json`. `answr serve` serves
them too. Only the dental agent has recordings, which a synthetic voice made: `af_heart` of
[Kokoro](https://huggingface.co/hexgrad/Kokoro-82M). So that every line can be recorded, it doesn't read the caller's name back
before it books. A real agent should.

## If something doesn't work

- **There is no download for a Mac with an Intel processor**, because ONNX Runtime, which runs the model, no longer has a build
  for it.
- **The programs aren't signed.** With the commands above they just run. If you download them with a browser instead, macOS says
  that it can't verify `answr`: run `xattr -dr com.apple.quarantine .` in its folder. Windows says that it protected your PC:
  choose **More info**, then **Run anyway**.
- **Linux needs glibc 2.34 or newer** and `libstdc++`, so Ubuntu 22.04 or Debian 12 work and Alpine doesn't. In a minimal container,
  install `libstdc++6` and `ca-certificates`.
- **Windows needs Microsoft's Visual C++ Redistributable**, which most computers already have. If `answr setup` ends by asking for
  it, install [this one](https://aka.ms/vs/17/release/vc_redist.x64.exe) and run it again.

Each [release](https://github.com/fonoster/answr/releases) also has the agents as single files,
[`answr-fake`](FAKES.md#run-it-as-a-server) to test your app against, and `checksums.txt`.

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
