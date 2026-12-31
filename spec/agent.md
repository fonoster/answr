# The agent file

What a person writes, for a voice agent, a chat agent, or one that is both. It is close to a Fonoster Autopilot file, without the
telephony. A **call** is one conversation, typed or spoken, and the **caller** is the person in it.

```yaml
answr: "0.1"
name: Bright Smile Dental
language: en-US
timezone: America/New_York
firstMessage: Thanks for calling Bright Smile Dental. How can I help you?
goodbyeMessage: Thanks for calling. Have a great day!
systemPrompt: |
  You answer the phone for Bright Smile Dental...

tools:
  - name: check_availability
    description: Check whether a day and time are open.
    effect: read
    parameters:                       # JSON Schema, as in every LLM API
      type: object
      properties:
        day: { type: string, enum: [monday, tuesday, wednesday, thursday, friday] }
        time: { type: string, enum: ["09:00", "09:30"] }
      required: [day, time]
    outcomes:
      open: { description: The time is open., when: { match: { /status: open } } }
      taken:
        description: The time is taken. This is the closest open one.
        fields: { offer_day: { type: string, enum: [monday, tuesday] } }
        when: { match: { /status: taken } }

build:                                # before the call, once
  llm: anthropic/claude-opus-5-6
  judge: anthropic/claude-opus-5-6
call:                                 # during the call
  llm: groq/openai/gpt-oss-20b        # leave out for backup lines only
  stt: deepgram/flux-general-en-v1.5
  voice: deepgram/aura-2-thalia-en    # also records the replies

evals:
  toolResults:                        # what the tools pretend to answer
    - { tool: check_availability, parameters: { time: "09:00" }, result: { outcome: taken, fields: { offer_day: monday } } }
    - { tool: check_availability, result: { outcome: open } }
  scenarios:
    - ref: book
      conversation:
        - userInput: I'd like to book a cleaning
          expected: { text: { type: CONTAINS, response: What day } }
  simulations:
    - { ref: hurried, caller: A student in a hurry, goal: Book a cleaning on Thursday at nine }
```

## What it adds to an Autopilot file

- **`build` and `call`**: which model works before the call, and which one during it. Every key is optional, and so are both
  sections. A value is `provider/model`: the provider ends at the first `/`, so `groq/openai/gpt-oss-20b` is the model
  `openai/gpt-oss-20b` at Groq. It is never a credential. `anthropic` only compiles, so it can't be in `call.llm`. `call.llm` goes in the bundle, with the prompt, as
  [`live.json`](answr.md#the-live-llm). The live LLM gets the prompt, the day, the task, the values so far, the open question
  and the last 40 things said. It says one short piece, between what the agent says before and after it, or hands the turn back with an
  intent or values.
- **`call.stt`** is `deepgram/<model>` with a Flux model, or `elevenlabs/<model>` with a realtime one, such as `elevenlabs/scribe_v3_live`.
- **`call.voice`** is `deepgram/<voice>`, or `elevenlabs/<model>/<voice id>`, such as `elevenlabs/eleven_flash_v2_5/<voice id>`:
  any voice of ElevenLabs can speak with any of its models. Without the model it is an error. With `call.stt`, it goes in the bundle as [`speech.json`](answr.md#the-recognizer-and-the-voice). An
  agent that lacks one of the two is for chat only.
- **`outcomes`**: everything a tool can answer. The compiler writes a reply for each one before any call happens, so an
  outcome that isn't listed can't be answered from the graph. `error` is always implied: the tool failed, the client doesn't offer
  it, or its result fits no outcome.
- **`effect`**: `read` or `write`. A fact about the tool: a `read` changes nothing, so it can run in the middle of another
  task. It doesn't add a confirmation. If the agent should confirm before booking, the prompt says so.
- **`when`**: how a result becomes an outcome, by exact values. There is no expression language. A tool that returns
  `{"outcome": "taken", "fields": {...}}` needs no `when`. See [the result](#the-result-of-a-tool).
- **Answr never runs a tool.** `tools` is only the contract. The client runs them, over Chat Completions and over audio, with
  OpenAI's own events. See [`ARCHITECTURE.md`](../docs/ARCHITECTURE.md#tools).
- **Errors, a no, silence and turns off the map** have standard behavior. To change it, say so in the prompt: "if the
  calendar is down, offer to call back". Without `call.llm`, or when it fails, turns off the map get a
  recorded reply: the backup line of the `live` branch. The prompt can change that line too.
- **How a call ends** has standard behavior too: when a task is over, the agent asks if there is anything else, and says
  goodbye on a no or a thank-you. To change it, say so in the prompt: "when they need nothing else, remind them to
  arrive ten minutes early and say goodbye". It becomes [`completed`](answr.md#when-a-task-is-over) in the bundle.
- **A list of options** is an outcome field of type `array` whose items are objects, such as the open times of a day.
- **`evals.scenarios`**: scripted calls, which `answr eval` runs, and `answr compile` to mend what fails. See [a scripted call](#a-scripted-call).
- **`evals.simulations`**: a model plays the caller. Scenarios catch regressions; simulations find new failures. **They aren't built yet**, and neither is
  `build.judge`: `answr eval` skips them and says so.

### A scripted call

Each turn of a scenario has a sentence of the caller, and in `expected` what must follow. A scenario stops at its first turn
that fails. Two things fail a turn whatever is in `expected`, so that a pass means a pass:

- **A `write` that the turn doesn't list in `tools`.** Listing it is how a scenario says that it expects one.
- **A tool that ends in `error`**, `read` or `write`. One that fails and answers when it is asked for again is fine.

A key of `expected` that isn't there isn't checked:

| Key | Passes when |
| :--- | :--- |
| `text` with `CONTAINS` | The reply contains it, whatever the case of the letters |
| `text` with `EXACT` | The reply is exactly that, without spaces at the ends |
| `text` with `SIMILAR` | A judge finds that it means the same. Not supported yet |
| `tools` | Every call in the list was made in this turn, in that order. A `read` that isn't listed is fine, and a `write` never is. `parameters` must be equal to the arguments; without them, any will do. A call that was sent again counts once. `result` is what the tool answers to that call, instead of `evals.toolResults` |
| `offMap` | `true`: the turn left the map. `false`: it didn't |
| `ended` | `true`: the agent said goodbye and ended the call in this turn. `false`: it didn't |

The reply is everything the agent said in that turn, with the first wording of every line. The first message isn't checked. A
turn after the call is over fails.

**A scenario checks facts, and not wording**, so that it holds for any agent that does the job. What was called with which values,
and what was written, says more than a reply. Keep `text` for a value that the caller has to hear, such as `Thursday` or
`ninety`, and never use it for a phrase such as "Shall I book it?".

The agent file and the bundle must have the same `name`.

**A call names a day, never "tomorrow".** Scenarios run with today's date, and must give the same result on any day.

**`evals.toolResults`** is what the tools pretend to answer in `answr compile`, `answr eval` and `answr run`, so nothing real is
ever booked there. It is a list, and the first entry of the tool whose `parameters` are all in the arguments of the call answers.
Without `parameters` it fits any call. A call that no entry fits is an `error`. `result` in a turn answers one call in another way, as
when nobody picks up: `{ tool: call_manager, result: { outcome: no_answer } }`.

### The result of a tool

The client sends back a text: `content` of a `tool` message, or `output` over audio. It should be a JSON object.

```json
{ "status": "taken", "offer_day": "friday", "offer_time": "10:30" }
```

The outcome is the first of these that applies:

1. The first outcome in the tool's order whose `when.match` fits: each JSON Pointer finds exactly that JSON value. `1` is `1.0` and
   isn't `"1"`. An empty `match` never fits.
2. The one that the text names, as in `{"outcome": "taken", "fields": {...}}`, when the tool declares it. A missing `fields` is `{}`.
3. `error`, also for a text that isn't JSON. A client whose tool failed can send any text, or `{"outcome": "error"}`.

The fields come from the outcome that was chosen. By `when`, they are the members of the object's top level with the declared
names. By `outcome`, the same from `fields`. Others are dropped, also inside the items of a list. The outcome becomes `error`,
and no other is tried, when a declared field:

- is missing or null;
- is a list or an object where a value is expected. A value is a string, a number or a boolean;
- isn't a list of objects with every declared key where a list is expected. An empty list is a list;
- isn't one of the values of its `enum`, when it declares one, also inside a list;
- has a number above 9,007,199,254,740,991, or below its negative, also inside a list. **Ids are strings**: such a number can't
  be kept exact, so it would name something else. A `match` never fits one.

A reply would need a value that isn't there, or a call would send a wrong one.

**The same id is the same call.** For a `write` that ended in `error`, nobody knows if it was done, so the agent may ask for it again,
with the same id. A client must not do the work of one id twice: when it did it the first time, it sends that result again.

## What it leaves out

Phone numbers, transfers, DTMF, idle timers, voice activity settings, credentials and provider URLs. The host and the engine
own those.

## Moving from Autopilot

`conversationSettings` and `languageModel.tools` map one to one. `operation` stays in the client, which runs the tools. `outcomes` and `effect`
have no equivalent, so an importer can only suggest them, and a person has to check them.
