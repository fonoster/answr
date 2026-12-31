# Your agent in one file

An agent is one file, for chat and for voice. Get this example, in the folder of Answr:

```sh
curl -fLO https://github.com/fonoster/answr/releases/latest/download/my-agent.yaml
```

```yaml
# my-agent.yaml
answr: "0.1"
name: my-agent
language: en-US # what it speaks and understands
build:
  llm: anthropic/claude-opus-5-6 # writes the conversation, once
call:
  llm: groq/openai/gpt-oss-20b # answers what nobody planned
  stt: deepgram/flux-general-en-v1.5 # hears the caller. For chat only, leave out this and voice
  voice: deepgram/aura-2-thalia-en # speaks, in the recordings and live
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
evals:
  toolResults: # what the tools pretend to answer
    - { tool: book_visit, result: { outcome: booked } }
```

**For chat only, take out `call.stt` and `call.voice`.** Nothing is recorded then, so it costs less and needs no key for speech. With
them, the same agent answers chats and calls.

Compile it, which is when the LLM writes the conversation and the voice, if there is one, records it. That costs money, never more than
`--max-cost`, and needs `ANTHROPIC_API_KEY`, and `DEEPGRAM_API_KEY` for the voice:

```sh
./answr compile my-agent.yaml -o my-agent.answr --paid --max-cost 5
```

At the end it says what it made. This is part of what it says of [the dental agent](../examples/dental):

```text
  Understands   34 intents, from 1,672 phrases
                264 more for what it should not act on
  Tested on     472 other phrases: 85% right, 11% unsure, 4% wrong
  Weakest       inform, 67% right, taken for price_cleaning
  Does          5 tasks, with 6 tools
  Says          107 lines, in 591 wordings
```

An intent is one thing that a caller may want. One phrase in five is kept only for the test, so the agent never learned it. The LLM
wrote those too, and real callers can be harder. When it's unsure, the agent doesn't act: `call.llm` answers. If it understands less
than 90% right, or gets more than 2% wrong, you get a warning, and the agent is still made.

Another warning names intents that are too alike, with phrases that were mistaken. Say in the prompt how the two differ. If they mean
the same to your agent, say that they are one. Only the clearest pairs are found, so talk to your agent too.

Chat with it in your terminal. Nothing is really booked: its tool answers what `evals.toolResults` says.

```sh
./answr run my-agent.answr my-agent.yaml
```

To talk with your voice, follow the last two steps of the [README](../README.md#full-experience).

## Run real tools

**Answr never runs a tool. Your app does**, as with any LLM. Serve the agent:

```sh
./answr serve my-agent.answr
```

Your app calls it like any OpenAI-style API, and says which tools it can run:

```sh
curl localhost:26797/v1/chat/completions \
  -H "Content-Type: application/json" \
  -d '{"model": "my-agent", "messages": [{"role": "user", "content": "Are you open on Friday?"}],
       "tools": [{"type": "function", "function": {"name": "book_visit"}}]}'
```

When the caller has agreed, the answer has a `tool_calls` for `book_visit`. Your app books the visit, and sends back
`{"outcome": "booked"}` or `{"outcome": "full"}`. [`SERVE.md`](SERVE.md#book-a-visit) has a whole app that does it, in 40 lines, and
[`LOCAL-SPEECH.md`](LOCAL-SPEECH.md) one that you talk to. **Run each tool call id only once**, or you book twice.

## More

- **`call.llm` says one short piece** in the middle of a reply. It never books: only the steps that were compiled call a tool.
- **`answr eval` plays scripted calls**, once the agent file has some, as [the dental agent](../examples/dental/agent.yaml) does.
  `answr compile` plays them too, and the LLM mends what fails.
- **`answr retrain` makes a bundle again** from a finished graph and its phrasings, without an LLM.
- **Two things aren't written by `answr compile` yet**, and the ready-made dental agent has them by hand: remembering what a caller says
  [for the whole call](../spec/answr.md#how-long-a-value-is-kept), also before a task, and [replies that depend on the
  moment](../spec/answr.md#replies-for-a-moment). To add them, unzip the bundle, edit its `graph.json`, and `retrain` the folder.
- **[`answr-fake`](FAKES.md#run-it-as-a-server)** serves it with fake models, to test your app against.

## Choose the models

| In the file | What it does | What works | Its key |
| :--- | :--- | :--- | :--- |
| `build.llm` | Writes the conversation | `anthropic/claude-opus-5-6`, or [another with a known price](../compiler/price.go) | `ANTHROPIC_API_KEY`, or that of the other |
| `call.llm` | Answers what nobody planned | `groq/`, `openai/` or `gemini/` | `GROQ_API_KEY`, `OPENAI_API_KEY` or `GEMINI_API_KEY` |
| `call.stt` | Hears, in a call | `deepgram/<Flux model>` or `elevenlabs/scribe_v3_live` | `DEEPGRAM_API_KEY` or `ELEVENLABS_API_KEY` |
| `call.voice` | Speaks, in a call | `deepgram/` or `elevenlabs/<model>/<voice id>` | `DEEPGRAM_API_KEY` or `ELEVENLABS_API_KEY` |

Without the key of `call.llm`, the agent says one of its backup lines instead.
