# Swarm

A web page to call the agents of Answr. A swarm of dots moves with the voices, and the words light up as they are spoken.

It needs [uv](https://docs.astral.sh/uv/), and the ready-made agents, which `.scripts/make-agents.sh` writes to `agents/`. Run both
commands in the folder that has `agents/`:

```bash
./answr serve agents/dental.answr   # or several, with pretend tools: go run ./cmd/answr-fake agents/*.answr
uv run demos/swarm/demo.py          # in a second terminal. It opens http://localhost:7860
```

## Who can be called

The page lists the agents that Answr serves.

- **With a Deepgram key**, `answr serve` hears and speaks by itself, so every agent it serves can be called. This costs money.
- **Without one**, Whisper hears you on this machine and the recordings in the bundle play. Both are free, and a live
  LLM may cost money. It needs an English agent with recordings. Of the ready-made agents, only the dental one has them. The others are listed with the reason why they
  can't be called.

In the second way, a sentence without a recording, such as what [a live LLM](../../docs/SERVE.md#a-live-llm) says, is spoken by
Kokoro on this machine. The demo asks before it downloads that voice, 354 MB. Without it, such a sentence is only shown.

## The numbers

- **Typical silence before a reply**: what the caller hears, from the last sound of their voice to the first sound of the agent.
- **Answr's own part of it**: from the recognized words to the words of the reply. The rest is mostly waiting to be sure that the
  caller finished, and recognizing the speech. It is shown only in the free way: with a Deepgram key, Answr tells the caller's words
  when it already has the reply, so the page can't measure it.

Both are the middle value of all the replies in the call.
