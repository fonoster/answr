# Swarm

A web page to call the agents of Answr. A swarm of dots moves with the voices, and the words light up as they are spoken.

It needs [uv](https://docs.astral.sh/uv/), and the ready-made agents in `agents/`, which `.scripts/make-agents.sh` writes and a
[download of Answr](../../docs/INSTALL.md) has. Run both commands in the folder that has `agents/`:

```bash
./answr serve agents/dental.answr   # or several: go run ./cmd/answr-fake agents/*.answr
uv run demos/swarm/demo.py          # in a second terminal. It opens http://localhost:7860
```

**Nothing is really booked.** The demo runs the tools of the agent, and they answer what `evals.toolResults` says in its file,
`agents/<agent>.yaml`. You see each call in the terminal.

## Who can be called

The page lists the agents that Answr serves.

- **With the keys that the agent asks for**, such as Deepgram's, `answr serve` hears and speaks by itself, so every agent it serves
  can be called. This costs money.
- **Without them**, Whisper hears you on this machine and the recordings in the bundle play. Both are free, and a live
  LLM may cost money. It needs an English agent with recordings. Of the ready-made agents, only the dental one has them. The others are listed with the reason why they
  can't be called.

In the second way, a sentence without a recording, such as what [a live LLM](../../docs/SERVE.md#a-live-llm) says, is spoken by
Kokoro on this machine. The demo asks before it downloads that voice, 354 MB. Without it, such a sentence is only shown.

To hear the caller with Flux, Deepgram's recognizer, and keep the recordings and Kokoro, set the key for the demo only, and not for
`answr serve`. It costs money, and the audio of the caller goes to Deepgram:

```bash
DEEPGRAM_API_KEY=... uv run demos/swarm/demo.py
```

## The numbers

The response time is measured as Pipecat does, with its own meter: from the last sound of the caller until the agent starts to speak,
on the server. The wait to be sure that the caller finished is in it. The network and the browser aren't, so the caller hears a bit
more silence than that. For each kind of answer, the page shows the p50, which half of them
beat, and the slowest one:

- **Ready answers**: Answr had the reply within 250 ms.
- **Slower answers**: Answr needed more, mostly because it asked the LLM or a tool. A recording can still play in the end.

When a reply has several lines, the time is that of the first one.

When Answr hears by itself, that meter sees nothing. The page then measures what it hears, and says so.
