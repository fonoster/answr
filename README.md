<a href="https://github.com/fonoster/answr"><img src="./assets/banner.svg" alt="Answr: the compiler for voice agents. The LLM and the voice do their work before the call. During it, the answers are ready." width="100%"></a>

> [!WARNING]
> **We're just getting started.** Answr is being designed and built in the open, and there is nothing to install yet.
> Formats, commands and APIs will change fast over the next few weeks. Watch the repo to follow along.

[![Discord](https://img.shields.io/discord/1016419835455996076?color=5865F2&label=Discord&logo=discord&logoColor=white)](https://discord.gg/4QWgSz4hTC) ![License](https://img.shields.io/github/license/fonoster/answr?color=%2347b96d)

# The compiler for voice agents.

Most voice agents ask an LLM what to say and a speech service to say it, on every turn, while the caller waits. Answr does
that work **once, before the call**. You write a prompt and list your tools. Answr compiles them into one `.answr` file: what
callers may want, the steps of each task, and the replies, already recorded.

During the call, a small local model works out what the caller wants and the right recording plays. A live LLM steps in
only when the conversation leaves the map.

```mermaid
flowchart LR
  subgraph before[Before the call, once]
    yaml[agent.yaml<br/>prompt, tools, evals] --> compiler[answr compile]
    compiler <-.-> models[LLM and voice]
  end
  compiler --> bundle[(dental.answr)]
  bundle --> engine
  subgraph during[During the call, every turn]
    caller([Caller]) <--> engine[answr serve]
    engine -- on the map --> clip[Recorded reply]
    engine -. off the map .-> live[Live LLM and voice]
  end
```

## What you will get

- **A plain agent file.** A prompt, a first message, tools and evals in YAML. No flow charts to draw.
- **One file to ship.** The `.answr` bundle holds the conversation, the trained matcher and the recordings. The
  [format is documented](spec/answr.md), so any runtime can support it.
- **An engine you can plug in.** OpenAI-style APIs: Chat Completions for the stack you already have, and Realtime for
  speech to speech.
- **Your choice of models.** Swap the LLM that compiles, the one that judges and the one that steps in live, and the speech
  providers too.
- **Evals built in.** The same command line that compiles an agent tests it, with scripted calls and simulated callers.
- **A fake for your tests.** `answr-fake` is the real engine with scripted models, so your tests are fast and free.

## How it will look

These commands don't work yet. They show where we are going.

```yaml
# agent.yaml
answr: "0.1"
name: front-desk
language: en-US
firstMessage: Thanks for calling Bright Smile Dental. How can I help you?
goodbyeMessage: Thanks for calling. Have a great day!
systemPrompt: |
  You answer the phone for a small dental clinic. We're open Monday to Friday, nine to five.
  To book a visit you need the day and the caller's full name. Repeat both back before you book.
tools:
  - name: book_visit
    description: Book a visit.
    effect: write
    parameters:
      type: object
      properties:
        day: { type: string, enum: [monday, tuesday, wednesday, thursday, friday] }
        name: { type: string }
      required: [day, name]
    outcomes:
      booked: { description: The visit is booked. }
      full: { description: Nothing is open that day. }
```

```sh
answr compile agent.yaml -o front-desk.answr   # the LLM and the voice work here, once
answr eval front-desk.answr                    # scripted calls and simulated callers
answr run front-desk.answr                     # talk to it in your terminal
answr serve                                    # OpenAI-style APIs for your app
```

```sh
curl localhost:8080/v1/chat/completions \
  -H "Content-Type: application/json" -H "Answr-Session: call-1" \
  -d '{"model": "front-desk", "messages": [{"role": "user", "content": "Are you open on Friday?"}]}'
```

## Why we think it works

In a [prototype](https://github.com/psanders/AoTVoiceAI) with one agent and a small number of simulated calls, the compiled
agent answered in **0.57 s against 2.12 s** for a usual pipeline, at about a hundredth of the LLM and speech cost. It also
**completed fewer calls**: 75% against 96% in text. Closing that gap comes first here, and we will publish the results for
[eight benchmark agents](docs/ARCHITECTURE.md#benchmark-agents), in English and Spanish.

## Read more

| | |
| --- | --- |
| [Architecture](docs/ARCHITECTURE.md) | The pieces, the decisions and the milestones |
| [The agent file](spec/agent.md) | What you write |
| [The `.answr` format](spec/answr.md) | What the compiler makes, and how a runtime runs it |
| [An example](examples/dental) | One agent in both forms |

## The family

Answr is part of [Fonoster](https://github.com/fonoster/fonoster), and is built to be used on its own.
[Routr](https://github.com/fonoster/routr) routes the call, [Roomr](https://github.com/fonoster/roomr) carries the audio,
and Answr knows what to say.

## Community

Ask questions and share ideas in [issues](https://github.com/fonoster/answr/issues) or on
[Discord](https://discord.gg/4QWgSz4hTC).

## License

[MIT](LICENSE), by [Fonoster Inc](https://fonoster.com).
