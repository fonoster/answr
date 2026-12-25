<a href="https://github.com/fonoster/answr"><img src="./assets/banner.svg" alt="Answr: Ahead-of-Time compiler and runtime for Voice AI agents. The LLM and the voice do their work before the call. During it, the answers are ready." width="100%"></a>

> [!WARNING]
> **We're just getting started.** Answr is being designed and built in the open, and there is nothing to install yet.
> Formats, commands and APIs will change fast over the next few weeks. Watch the repo to follow along.

[![Discord](https://img.shields.io/discord/1016419835455996076?color=5865F2&label=Discord&logo=discord&logoColor=white)](https://discord.gg/4QWgSz4hTC) ![License](https://img.shields.io/github/license/fonoster/answr?color=%2347b96d)

# Ahead-of-Time compiler and runtime for Voice AI agents.

Most voice agents ask an LLM what to say, and a speech service to say it, on every turn, while the caller waits. Answr does
that work **ahead of time**.

- **The compiler** runs once, before the call. It turns your prompt and tools into one `.answr` file: what callers may want,
  the steps of each task, and the replies, already recorded.
- **The runtime** works during the call. A small local model works out what the caller wants, and the right recording plays. A
  live LLM steps in only when the conversation leaves the map.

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

## What the prototype showed

We tested the idea in a [prototype](https://github.com/psanders/AoTVoiceAI), with one dental agent and a small number of
simulated calls. It was much faster and cheaper. It also **completed fewer calls**.

| | Compiled | Usual pipeline |
| :--- | ---: | ---: |
| Wait before the agent is heard, median | 0.57 s | 2.12 s |
| LLM and speech cost per audio call | $0.0004 | $0.043 |
| Calls completed, text (24 each) | **75%** | **96%** |
| Calls completed, audio (8 each) | **38%** | **88%** |

Closing that gap is the main job here. We will publish the results for
[eight benchmark agents](docs/ARCHITECTURE.md#benchmark-agents), in English and Spanish.

## What you will get

- **A plain agent file.** A prompt, a first message, tools and evals in YAML. No flow charts to draw.
- **One file to ship.** The `.answr` format is [documented](spec/answr.md), so any runtime can support it.
- **A server that fits your stack.** OpenAI-style APIs: Chat Completions for text, and Realtime for speech.
- **Your choice of models.** Pick the LLM that compiles, the one that judges, the one that steps in live, and the speech
  providers.
- **Evals built in.** Test an agent with scripted calls and simulated callers, from the same command line.
- **A fake for your tests.** `answr-fake` is the real engine with scripted models, so your tests are fast and free.

## How it will look

> [!NOTE]
> **Only `answr compile`, `answr retrain`, `answr run`, `answr eval`, `answr serve` and `answr-fake` work so far.**
> `compile` turns an agent file into a bundle. The answers of its LLM for the dental agent are recorded, so that one is
> free. For another agent it needs `--paid --max-cost <dollars>`. `retrain` makes a bundle from a finished graph and its
> phrasings. `run` talks to it in your terminal. `eval` runs the scripted calls of the agent file.
> [`answr-fake`](docs/FAKES.md#run-it-as-a-server) serves it over HTTP with fake tools, to test your app against.
> [`serve`](docs/SERVE.md) does the same with the real services of the agent and its live LLM, without speech yet. To talk
> to the dental agent, with Go and a C compiler (the first command downloads the matching model, 252 MB, once):
>
> ```sh
> .scripts/fetch-model.sh
> go run ./cmd/answr compile examples/dental/agent.yaml -o dental.answr
> go run ./cmd/answr run dental.answr --tools examples/dental/fake-tools.json
> go run ./cmd/answr eval dental.answr examples/dental/agent.yaml --tools examples/dental/fake-tools.json
> ```
>
> Then serve it as Chat Completions on `localhost:8080`, with fake tools:
>
> ```sh
> go run ./cmd/answr-fake dental.answr
> ```
>
> Or with its real tools, as [`docs/SERVE.md`](docs/SERVE.md) says:
>
> ```sh
> go run ./cmd/answr serve dental.answr
> ```

You write an agent file:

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

You compile it, which is when the LLM and the voice work. Then you run its scripted calls and talk to it in your terminal, both
with fake tools, and serve it to your app:

```sh
answr compile agent.yaml -o front-desk.answr
answr eval front-desk.answr agent.yaml --tools rules.json
answr run front-desk.answr --tools rules.json
answr serve
```

Your app calls it like any OpenAI-style API:

```sh
curl localhost:8080/v1/chat/completions \
  -H "Content-Type: application/json" -H "Answr-Session: call-1" \
  -d '{"model": "front-desk", "messages": [{"role": "user", "content": "Are you open on Friday?"}]}'
```

## Read more

| | |
| --- | --- |
| [Architecture](docs/ARCHITECTURE.md) | The pieces, the decisions and the milestones |
| [The agent file](spec/agent.md) | What you write |
| [The `.answr` format](spec/answr.md) | What the compiler makes, and how a runtime runs it |
| [Serve an agent](docs/SERVE.md) | Run `answr serve`, from a first booking to a server with a key |
| [The fakes](docs/FAKES.md) | Test your app against `answr-fake` |
| [An example](examples/dental) | One agent in both forms |

## The family

Answr is part of [Fonoster](https://github.com/fonoster/fonoster), and is built to be used on its own.
[Routr](https://github.com/fonoster/routr) routes the call, [Roomr](https://github.com/fonoster/roomr) carries the audio,
and Answr knows what to say.

## Thanks

Thank you to Kelsey Hightower for the inspiration. The talk
[Zero Token Architecture](https://www.youtube.com/watch?v=WtPoI8jrBLs) makes the case for inferring once and running the
result everywhere, as reliable, deterministic code. Answr applies that idea to phone calls: the LLM does its work before the
call, and a live one answers only what is off the map.

## Community

Ask questions and share ideas in [issues](https://github.com/fonoster/answr/issues) or on
[Discord](https://discord.gg/4QWgSz4hTC).

## License

[MIT](LICENSE), by [Fonoster Inc](https://fonoster.com).
