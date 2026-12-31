# Answr architecture

How Answr is built, and why. It is experimental, and what isn't built yet is marked as such.

Answr compiles the prompt of a voice or chat agent into a conversation that runs without an LLM. The LLM, and the voice if there is
one, do their work once, before the conversation begins. During it, a small local model finds what the caller wants, and a state
machine picks the reply, which is sent as text or played from a recording. A live LLM answers only what the state machine can't.

**Voice and chat run the same bundle, core and matcher.** Chat comes in over the [LLM interface](#llm-interface) and voice over the
[speech interface](#speech-interface). An app with its own recognizer and voice uses the first one too. Here and in `spec/`, a
**call** is one conversation, typed or spoken, and the **caller** is the person in it.

## What the prototype tells us

From [AoTVoiceAI](https://github.com/psanders/AoTVoiceAI), one dental agent, held-out calls, 2026-12-23:

| | Compiled | Usual pipeline |
| :--- | ---: | ---: |
| Wait before the agent is heard, median | 0.57 s | 2.12 s |
| LLM and speech cost per audio call | $0.0004 | $0.043 |
| Calls completed, text (24 each) | **75%** | **96%** |
| Calls completed, audio (8 each) | **38%** | **88%** |

Speed and cost are settled. **Quality is the risk**, and neither the language nor the server changes it. About ten fixes
landed after that run and were never measured on held-out calls. So quality is measured at every milestone, for free
where possible, and the paid comparison comes last.

Each cause of a failed call has an owner, and it is rarely the engine:

| What failed | Who fixes it |
| :--- | :--- |
| A piece of a sentence outvoted the whole, and the agent hung up | The matcher, measured by evals |
| "Friday instead?" was read without the call around it | The matcher, which receives the state (see [Understanding](#understanding)) |
| A correction was taken as a name | The matcher, measured by evals |
| Misheard names were never read back | The prompt, with an eval for misheard names |
| Only the first open time could be offered | The tool, which can now return a list to `choose` from |

**The engine and the libraries hold mechanics, not manners.** They never add a confirmation, a read-back or a question. How
a conversation should go is written in the prompt and proven by evals. See
[what the runtime does not decide](../spec/answr.md#what-it-does-not-decide).

## Decisions

| # | Topic | Choice |
| :--- | :--- | :--- |
| 1 | Source format | Our own small YAML, close to Autopilot, with JSON Schema for tools |
| 2 | Bundle format | Our own `.answr`: a ZIP with a JSON state machine |
| 3 | Language | Go, like Roomr and Routr 3 |
| 4 | Runtime shape | A pure function: state and event in, state and effects out |
| 5 | Matching model | Swappable, by retraining the classifier and never by swapping the file alone |
| 6 | How others use it | They call the engine. Autopilot does too |
| 7 | LLM interface | Chat Completions, for any OpenAI client. Then Responses |
| 8 | Speech interface | A subset of OpenAI Realtime over WebSocket |
| 9 | Conversation behavior | Comes from the prompt and evals, never from the engine or libraries |
| 10 | Spoken languages | English and Spanish from the start |
| 11 | Tests | Fakes and numbered cases from milestone 1 |
| 12 | Speech in development | Whisper and Kokoro, running locally |
| 13 | Paid API calls | At the very end, and each run needs approval |
| 14 | Errors, no, silence, off the map | One table of handlers in the graph, with standard defaults, as in Dialogflow CX and Rasa |
| 15 | Options from a tool | One recorded sentence per option |
| 16 | Call records | Complete vCons. Redaction belongs to another component |
| 17 | Listening | Separate components that add to the notes of the call, and one place that decides when the caller is done |

### Is there a standard to adopt?

No, for either file.

| Candidate | Why not |
| :--- | :--- |
| [Open Agent Spec](https://github.com/oracle/agent-spec) | The closest to a standard for describing agents and flows. Its language spec has no intents, slots, first message or tool outcomes, and the compiler depends on all four |
| [Rasa CALM flows](https://www.rasa.com/docs/reference/primitives/flows) | The best model for the bundle. We take `collect` and flows made of steps. But it is one product's format, meant to be written by people, and it branches on expressions, so nobody can list every reply ahead of time |
| [Pipecat Flows](https://docs.pipecat.ai/pipecat/flows/introduction) | Each node is a prompt for a live LLM |

What we do adopt: JSON Schema for tools, BCP 47, IANA time zones, OpenAI function calls and events on the wire.

The one idea of our own is **tool outcomes**. A tool lists everything it can answer. That makes the conversation finite,
and only a finite conversation can be recorded and checked before the call.

### Why Go

We built the prototype's matcher in Rust and Go (tokenizer, embedding, classifier) and ran it on 272 English sentences on an
M4 Pro. Both gave the same intent as Python on all of them.

| | Rust | Go | Python today |
| :--- | ---: | ---: | ---: |
| Median, two runs | 2.5 and 3.2 ms | 5.7 and 6.3 ms | 3.1 ms |
| 95th percentile, two runs | 4.1 and 5.2 ms | 11.5 and 12.7 ms | 5.1 ms |

Speed doesn't decide: a few milliseconds hardly matter in a wait of 570. Rust would win if others had to embed the core in
Node, Python or a browser. They call the engine instead, so Go wins: people, CI and release tooling carry over from Roomr
and Routr. Go doesn't check that every event is handled in every state, so a linter and the `COR` cases have to.

Spanish passes the same comparison: 65 of the 526 sentences that the tests of the real model compare with Python are in
Spanish.

## The pieces

```mermaid
flowchart LR
  yaml[agent.yaml] --> compiler
  subgraph before[Before the call]
    compiler[Compiler] <--> llm[LLM]
    compiler <--> tts[TTS]
    evals[Evals] <--> judge[Judge LLM]
  end
  compiler --> bundle[(dental.answr)]
  bundle --> evals
  bundle --> engine
  subgraph during[During the call]
    engine[Engine] --> core[Core: state machine]
    engine --> nlu[NLU: matcher and values]
    engine -. off the map .-> live[Live LLM and TTS]
  end
  client[Pipecat, Autopilot, your app] <-- OpenAI style APIs --> engine
```

One Go module. The compiler, runtime and evals are packages, and the commands are thin.

| Package | Does | May import |
| :--- | :--- | :--- |
| `spec` | Types for both formats and for events, effects and state, validation, reading and writing bundles | internal/envref |
| `core` | The state machine. No I/O, no goroutines, no clock | spec |
| `notes` | What the components of a call found, and the turn, which decides when the caller is done. No I/O, no goroutines, no clock | spec |
| `nlu` | The notes of a call and `spec.Turn` in, reading out. Trains the classifier. One package per language for values | spec, notes |
| `nlu/onnx` | Runs the matching model on this machine with ONNX Runtime, whose telemetry it turns off, and downloads both for `answr setup`. The only package with cgo | spec |
| `providers` | LLM, TTS and STT clients behind three interfaces | spec |
| `providers/openai` | Asks an LLM over Chat Completions: OpenAI, Gemini, Groq or a server of one's own | providers, providers/secret |
| `providers/anthropic` | Asks Claude over the Messages API, for the compiler | providers, providers/secret, providers/internal/speech |
| `providers/live` | Asks the live LLM for one turn: an `ask_live` effect in, a `live_done` out | spec, providers |
| `providers/deepgram` | Speaks with Deepgram's voices, and hears with its Flux models | providers, providers/secret, providers/internal/speech |
| `providers/elevenlabs` | Speaks with ElevenLabs' voices, and hears with its realtime models | providers, providers/secret, providers/internal/speech |
| `providers/internal/speech` | The request, the audio and the stream that the speech clients share | providers, providers/secret |
| `providers/secret` | Reads secrets from their references and keeps them out of logs | internal/envref |
| `internal/envref` | The `${NAME}` references of `answr.yaml`, and how a secret may be written | |
| `providers/fake` | An LLM, a voice and a recognizer with scripted answers, delays and failures | spec, providers |
| `speech` | One call over audio: the recognizer's words to `session`, and the replies as sound. Knows what the caller had heard | spec, notes, providers, session |
| `session` | One call: gives the events to `core` in order, asks the live LLM, and waits while its host has a tool run. The loop that every host shares | spec, core, notes, nlu, providers, providers/live |
| `record` | Turns a call into a vCon, from the steps and notes of its session, and sends it | spec, core, notes, providers/secret, session |
| `internal/audio` | G.711, and the WAV files of the recordings | |
| `compiler` | Source in, bundle out | spec, core, nlu, providers, internal/audio |
| `evals` | Scenarios, simulated callers, judge | spec, core, notes, nlu, providers, session |
| `engine` | The server | spec, core, notes, nlu, providers, providers/secret, record, session, speech |
| `cmd/answr`, `cmd/answr-fake` | The commands | all |

The rule that matters: **`core` and `spec` never import a provider, a model or a network**.

So `core` only asks for things, and whoever hosts it does them: the terminal, the engine or the evals. A host answers each
`ask_live` with exactly one `live_done`, in the order they were asked, since they have no id. For a request it canceled, or
with no live model, it sends `failed`.

**A live turn sends the caller's words to the provider of the LLM**: the prompt of the agent, the last 40 things said, and the
values so far, names included. The model writes one piece of what to say, or calls `hand_back` with an intent or values that it found. It
gets no other tool, so it can't book: only the graph calls a tool.

**Its piece goes between what the program says before and after it.** `ask_live` has both: `said`, with the results of this turn,
and `asks`, with the question that follows. So the prompt says to repeat none of it and to ask nothing. In a call over audio
the piece has until the end of what is being said, and at least 2.5 seconds. Later, the planned line is said instead.
It decides what the answer is, with the whole prompt of the agent and the call, and not only how to word a planned one.

**A request that the agent can carry out is handed over at once**, also without its details, since the task asks for them. A live
LLM that asks which day the caller wants never starts the booking. That, and how its replies begin, is only in its prompt. The
fakes can't prove a prompt, so `go run ./internal/livecheck` has 18 sentences for the real model, and what is expected of each.
It is a paid run.

## Understanding

```go
type Understander interface {
	Read(ctx context.Context, c notes.Call, t spec.Turn) (spec.Reading, error) // intents, values, complete, aside
}

// In package notes. c.Words() gives those of the open turn.
type Words struct {
	Text    string
	Start   int64 // of spoken words: where their audio starts
	Ended   bool // of spoken words: the recognizer believes that the caller is done
	Final   bool
	Unheard bool
}
```

- The default is the prototype's: a multilingual MiniLM embedding, a linear classifier, and rules for values.
- A host gives typed `Words` to `session` with `Hear`, and spoken ones with `Listen` and `Next`. It adds them to the notes of the call, passes those with `state.Turn()`, and adds
  the reading. When the turn says that the caller is done, both go to `core` in a `heard` event.
- **`Final` says that the caller is done**: the text was typed, or the host's own timer ran out. The reading is then always
  complete. Without it, `complete` says whether to wait for more, and `Final` never changes the intents or the values.
- **`Ended` only decides when the words don't.** With it, "Hello?" or a short answer that fits nothing is complete. A
  spelling, half a name or "I want to" still waits, since many callers pause there.
- **`Unheard` says that the last reply never reached the caller.** The reading is the same, and the `heard` event carries it.
- **At a `confirm` or an `offer`, a yes with more behind it has to earn it**, because a yes that counts can write. The words
  behind it must be filler, repeat what was asked, or be harmless when the matcher hears them alone. A clear yes also counts
  next to something that nobody understands, when no word of it sets a condition or doubts. Each language has its lists.
- **A question only about what we just answered** also gets `off_map`, so that the live LLM can say more than the same line. It
  ends in "?", has more than 3 words, isn't the question of before once more, and doesn't ask to hear it again. So an echo, such as "closed on weekends, I see",
  isn't one.
- **A sentence with a value is also matched in pieces**, cut at its signs and at "and" or "but". A piece that is
  surely a question about its value doesn't give it: "make it Monday, and how much is a whitening?" is Monday, and no service.
  In doubt the value stays, because requests have no end of forms and questions have few. With more than 8 pieces, nothing is cut.
  When a cut would lose or change a value, as in "las nueve y media", it isn't made.
- `Words` has only text for now. The prototype's `listener` finds intents straight from audio, and can plug in here later
  without changing the core.
- The classifier only fits the model it was trained on. `answr retrain <directory> -o <file>` trains it again from
  the phrasings of an agent and writes a whole bundle, in less than a minute and without an LLM. There is only one model for now.
- Rules for hearing and saying values depend on the language. English and Spanish are separate packages that pass the same
  numbered cases.

## Listening to a call

**Step 1 of [the order below](#in-what-order) is built:** the notes and the turn, for typed words and today's intent. Of step
3, the engine hears and speaks over the [speech interface](#speech-interface), so far with the fake recognizer and voice. The
rest isn't built. What we learn from a call comes from separate components, each with its own model. They write what they
find in the notes of the call and never talk to each other. One part, the turn, reads the notes and decides when the agent
answers.

```mermaid
flowchart LR
  caller[Caller's audio] --> stt[Speech to text] & eot[End of turn] & who[Caller matching]
  agent[Agent's audio] --> eot
  typed[Typed words] --> notes
  stt --> notes[(Notes of the call)]
  eot --> notes
  who -. off by default .-> notes
  notes -->|words so far| intent[Intent]
  intent --> notes
  notes --> turn[Turn]
  turn -->|"heard"| core[Core: state machine]
  core -->|state| intent
```

| Component | Takes | Notes | Without it |
| :--- | :--- | :--- | :--- |
| **Speech to text** | The caller's audio | Words, with the time of each one when the recognizer gives it | Only typed words |
| **End of turn** | Both sides, each on its own channel | How likely it is that the caller is done | The silence timer decides |
| **Intent** | The words of every turn so far, and the state | What the last sentence means: the reading of [Understanding](#understanding) | No agent |
| **Caller matching** | The caller's audio | How likely it is that this is a known caller | Nothing changes. **Off by default** |

**A note** says which component wrote it, which part of the call it is about, how sure it is and what it found. Notes are only
added, in the order in which they arrive. A later one can replace an earlier one from the same component, as when a recognizer
corrects a word.

**The turn** is a pure function, like `core`: the notes and the time go in, and "wait" or "the caller is done" comes out. It
is the only place that combines end of turn, `complete` and the silence timer. The host owns the clock.

- **Spoken words end a turn after a pause**, counted from the last new word: 1 second when the reading is `complete`, 1.5
  seconds when it isn't. `complete` alone isn't enough, since a recognizer sends "a checkup" on the way to "a checkup on Friday".
  A shorter pause cuts callers off: Deepgram's words can stand still for 0.5 to 1.1 seconds in the middle of a sentence.
  Typed words that are `complete` end it at once, and so do spoken ones with `Ended`. So the pause only counts
  when the recognizer doesn't say how the caller sounds. Punctuation that comes late isn't a new word.
- **Deepgram sets `Ended` early**, with its `EagerEndOfTurn` at a confidence of 0.5: the words have to look complete too. A caller
  who goes on after it is heard as somebody who interrupts.
- **ElevenLabs does the same with `scribe_v3_live`**, whose `eager_end_of_turn` comes at a probability of 0.5. Its other realtime
  models only commit the words after 1.5 seconds of silence, so there the pauses above decide.
- **ElevenLabs gives no times while the caller speaks.** It hears about a second at a time, so its words count as said a second
  before they came. So a "yes" to the last question doesn't answer the next one, and when the guess is wrong the agent asks once
  more. Its words can also stand still for longer than Deepgram's. How often the pause then cuts a caller off isn't measured:
  hearing with ElevenLabs is only tested against a fake.
- **At a `confirm` or an `offer`, that early sign doesn't end a turn.** The turn waits for the pause or for the sure sign, which is
  Deepgram's `EndOfTurn` or ElevenLabs' commit, since a caller can say "yes" and then "but make it Monday", and the first word
  alone would book.
- **The live LLM is asked before the turn is over**, as soon as the words look complete. When the caller goes on, the answer is
  dropped, and nothing that they said or agreed to depends on it. A turn asks at most 3 times early and once at its end, and
  the provider can charge for each. A sentence that needs a tool isn't asked early.
- **The voice is asked for the next sentence while one plays**, so there is no gap between them. When the caller interrupts, the
  provider may charge for a sentence that nobody heard.
- **The recognizer has to send what it has so far** while the caller speaks. One that only sends whole sentences comes too late to
  keep the turn open.
- **Words with the same `start` correct each other**, and a different `start` adds to the turn. When a turn is over, a
  correction of its words is ignored, or one "yes" could answer two questions. Only what the recognizer adds after them is
  new: "yes" and then "yes, wait" is a second turn with "wait".
  - Its words can be corrected at the same time: "Four Friday" and then "For Friday at nine" is a second turn with "at nine".
    So the new words are looked for behind the last word that is the same, or starts with the same two letters.
  - When no word is like one of before, nothing is new, or "oh sure" for "yes" would be a second yes.
  - A recognizer that takes words back, and then hears a sentence that starts after them, has to give it another `start`.
- **A reading only counts for the words it has read.** The note of intent says how many notes there were.

The `TRN` cases in [`spec/conformance`](../spec/README.md#turn-cases) have these rules.

These rules keep the parts separate:

1. **Only words and intent can hold up a reply.** End of turn can make it faster, never slower than the silence timer.
   Whatever isn't ready is left out.
2. **A component knows the notes and the audio, and never another component.** Intent also gets the state. So each one can be
   replaced, turned off or tested alone. None needs the events of one vendor: a recognizer's own turn detection sets `Ended`,
   which makes a reply faster, and without it the pauses decide.
3. **Only the caller's words can agree to something.** Intent reads a yes from the sentence that has it, and earlier turns
   can't turn another sentence into one. What end of turn and caller matching find never answers a `confirm` or an `offer`,
   and it never proves who somebody is.
4. **A call can be replayed from its notes**, without audio and without the models. The same notes and times give the same
   turns. So a new model is compared on the calls we already have.
5. **When a component fails**, its notes stop and the call goes on as if it weren't there. Without speech to text, a spoken
   call can't go on.

**Where it runs.** All of it is inside the engine, and which parts run depends on the interface:

- **Speech interface:** the engine gets the caller's audio over the WebSocket and gives it to the components. Speech to text
  can be a service, Deepgram or ElevenLabs, that the engine calls. The engine has the agent's audio already, since it plays it.
- **LLM interface:** the app has its own speech and sends text, already complete. No audio reaches the engine, so only
  intent runs. The words take the same path.

**Privacy.** The notes have what the caller said, so they never go to the log. A voiceprint identifies a person, and some laws
ask for consent first. So caller matching only runs when the operator turns it on, and Answr keeps no voiceprint until we
have decided where, for how long and with what consent.

### What it is built on

Experiments from the prototype, on 1,445 simulated bank calls. None was on calls with real customers.

| Choice | Why |
| :--- | :--- |
| Intent sees the earlier turns | The task of a call was right 95% of the time after two turns, against 81% from the last turn alone. Answr already knows the state, so it may gain less |
| End of turn hears both sides | 0.825 AUC, against 0.784 with the caller alone |
| The silence timer stays | The best model noticed only a third of the turn ends when 5% of the pauses could be cut off |
| Caller matching proves nothing | 0.93 AUC after five to seven turns |

### In what order

Each step works on its own, and a component stays only if it does better than what it replaces.

| | Step | Done when |
| :--- | :--- | :--- |
| 1 (built) | The notes and the turn, with typed words and today's intent | Every reply is the same as before |
| 2 | Intent sees the earlier turns | Fewer wrong intents on calls nobody tuned on, and no new wrong write |
| 3 | Audio in: speech to text and the silence timer | Whole calls over audio, with local speech |
| 4 | The end of turn model | Shorter waits, and no more callers cut off |
| 5 | Caller matching | The privacy questions are answered first |

## Compiler

```
answr compile agent.yaml -o dental.answr --llm anthropic/claude-opus-5-6
answr eval dental.answr agent.yaml
```

| Stage | Uses | Result |
| :--- | :--- | :--- |
| 1. Load | | Source, checked against the schema |
| 2. Draft | LLM | Slots, flows, answers, lines |
| 3. Check | | Every structural problem, such as an outcome with no reply. Never style or behavior. Goes back to 2 until there are none, at most 4 times |
| 4. Phrase | LLM | How callers say each intent, and what is off the map |
| 4a. Name | LLM | What names each task and asks for nothing: "appointment" |
| 5. Word | LLM | Several wordings per line, taken from whole calls, then checked |
| 6. Train | | Classifier and thresholds |
| 6a. Improve | LLM | More phrases for the intents that are taken for others, until the target, a round that doesn't help or the cost limit |
| 6b. Mend | LLM | Plays the scripted calls of the agent file, and the LLM mends what fails. At most 2 rounds |
| 7. Record | TTS | Clips |
| 8. Pack | | The bundle, the score of the test, and a summary |

**Stages 1 to 4 and 6 to 8 are built**, and `answr compile` runs them. The sentences
of stage 4 are repaired like the draft. After 4 repairs the compiler stops, and writes no
bundle. The next `--paid` run asks for that step from the start, and one without it names the files to delete.

- **What the LLM writes is in the prompts**, `compiler/prompts/`: how to behave in a conversation is said there, and never in
  code. It writes entities, slots, intents, flows and lines. The code adds the tools, the greeting, the goodbye, the intents
  that steer any call, and the standard `handlers` and `completed`.
- **The answers of the LLM are recorded** in `recorded/`, next to the agent file, a file for each step with the hash of what was
  asked. The same question isn't asked again, so a second build is free. With another prompt, agent or model it is, and only
  with `--paid`. In `examples/`, those files are in the repository, and the tests build every agent from them.
  Half a file counts as not there, and nothing is asked when the directory can't be written.
- **Every fifth phrase of an intent is for the test**, from the moment it is written. Neither the training, nor the thresholds, nor
  a prompt has it, and it is scored once, for the summary. The LLM that wrote the others wrote it too, so it says how well the agent
  understands what that LLM thinks of, and real callers can be harder.
- **Improving** needs no scripted calls. Each phrase to train on is also tried by a classifier that didn't learn it, which shows the
  weak intents and what they are taken for. The LLM gets those with some of the misses, and only adds phrases. The target is 90%
  right and at most 2% wrong. Every round is measured on the phrases of before the first one, and one that isn't better is taken back.
- **Mending** gives the LLM the calls that failed, with how each sentence was understood and what the tools answered. It answers
  with the entries of the graph and the sentences that change. A version is kept only when more calls pass than with the best one
  before it, so mending never makes an agent worse by its own calls. When the LLM fails or the limit is reached, the best one is
  still packed, and the command says which calls fail. Those calls are no longer a fair test then: keep others aside for that.
- Changing one answer records one clip again.
- A changed prompt writes the whole graph anew, so names and wording can change. Keeping them stable isn't built yet.
- `--paid` needs `--max-cost <dollars>`, a limit for the whole command. Before each request, the compiler counts the most it can
  cost: a token for each byte of input, and all the output it may use. It stops if that could go over the limit, and always
  says what it spent. The prices are in `compiler/price.go`, for the provider's standard tier, and a model without one is
  refused. The dental agent cost about $3 to compile.
- The keys are those of `answr serve`: the `providers` of `answr.yaml`, or the variables.
- **Recordings are kept in `recorded/clips/`**, under the name of their voice and text. So only a new text or another voice is
  recorded again. Without `--paid`, the bundle gets those that are there, and the rest is spoken live. They count for the same
  `--max-cost`, and the prices of voices are in `compiler/record.go`. A voice without one is refused.
- **What is recorded:** each line with everything that its values can be, unless one can be anything, such as a name, or there
  are more than 1,000 ways to fill it. The lines with the fewest go first, and it stops before 256 MiB. For the dental agent that is
  808 clips with 46,494 characters. The other wordings of the lines without values come last, and are 260 clips and 14,739
  characters more. In all that is $1.84 with Aura-2 and $2.45 with Flash v2.5. At about 15 characters per second, they are
  68 minutes and about 98 MB. The other wordings of a line with values are spoken live.
- Some voices of ElevenLabs' library may cost more than the price of their model. The limit doesn't know that.
- Clips are G.711 µ-law at 24,000 samples per second, half the size of PCM. Opus would be about a fifth of that, and
  needs a library and a listening test over a phone line first.

## Engine

`answr serve --config answr.yaml`. The `model` in a request names the agent. [`SERVE.md`](SERVE.md) says how to run it.

### LLM interface

Package `engine`. `POST /v1/chat/completions`, streamed or not, because Pipecat, LiveKit and most voice frameworks can
already point to one. `GET /v1/models` lists the agents. `POST /v1/responses` comes later.

```http
POST /v1/chat/completions
Content-Type: application/json
Answr-Session: call-1

{"model": "front-desk", "messages": [{"role": "user", "content": "I want a checkup on Friday at nine"}]}
```
```json
{
  "id": "chatcmpl-call-1-1",
  "object": "chat.completion",
  "created": 1766600000,
  "model": "front-desk",
  "choices": [{
    "index": 0,
    "message": { "role": "assistant", "content": "Sorry, that time is taken. The closest I have is Friday at ten thirty. Would that work?", "refusal": null },
    "logprobs": null,
    "finish_reason": "stop"
  }],
  "usage": { "prompt_tokens": 0, "completion_tokens": 0, "total_tokens": 0 },
  "answr": { "status": "open" }
}
```

- **`model`** is the name of the agent.
- **The key.** With `Options.Key`, every request needs it as `Authorization: Bearer <key>`, `GET /v1/models` too. It is
  checked before the body is read, and it is never logged. Without it the engine asks for none and ignores one that is sent, as
  in `answr-fake`.
- **Without a key, `answr serve` only listens on this machine**, and wraps the engine in `LocalOnly`. That refuses a request
  from a web page of another site, and one whose `Host` isn't this machine.
- **Which call it is.** Chat Completions is stateless and Answr is not. An app sends the whole conversation, as for any LLM, and Answr
  recognizes the call by the ids of its tool calls, or else by what was said. When it can't, or when two calls that ran tools could be
  the one, the call starts over: a guess could book for somebody else. An app that changes or cuts the history says which call it is, in
  the header `Answr-Session` or in `metadata.answr_session`. A new value starts a call, and then only the last sentence is needed.
- **`answr.status`** is `open`, `ended` (the agent said goodbye: hang up) or `handoff` (pass the call to a person). After
  `ended` or `handoff`, a new sentence is an error.
- `usage` is 0. What the live LLM used isn't counted yet.

**With `"stream": true`** the same answer comes as `chat.completion.chunk` events and `[DONE]`, with one chunk for each `say`.
`answr` is in the last chunk that has a choice, the one with `finish_reason`. Read it from the chunks: the
`stream()` helper of OpenAI's Python library leaves it out of its final completion. `stream_options.include_usage` works as in
OpenAI's API. The turn runs first and is sent when it is over, so an error is always a normal HTTP error.

**What counts as the caller's sentence.** Of the `user`, `assistant` and `tool` messages, in this order:

| The messages | The session | What happens |
| :--- | :--- | :--- |
| Equal to those of the last request that was heard | Started | The same request again: the same answer, with the same `id`. Nothing is heard |
| The last one is from a `tool` | Started, and waits for it | The agent goes on with the result. See [Tools](#tools) |
| The last one is from the `user`, and a tool has no result | Started | The tool failed. The sentence is heard after what the agent does then, as one that was said before the answer came |
| The last one isn't from the `user`, or there is none | Started | Nothing new was said. Also the last answer again |
| The last one isn't from the `user`, or there is none | New | The call starts, and the answer is the agent's first message |
| The last one is from the `user` | New | The call starts and hears it. The first message isn't said: the app has greeted already, or doesn't want to |
| The last one is from the `user`, and the last answer wasn't heard (below) | Started | It hears the last message, but a yes, a no or a thanks in it answers nothing, and the question is asked again. If the call is over, the last answer again |
| The last one is from the `user` | Started | It hears that message. Those before it are ignored |

**So an app sends the whole conversation, also with `Answr-Session`.** Clients send a request again when it takes long, and a
"yes" heard twice could book what nobody confirmed. Only the messages tell those requests from a new sentence. With only the
last sentence in each request, a second "yes" in a row gets the first answer again.

**An answer counts as heard when the request shows it.** The caller can speak again before a slow answer reaches them,
and their "yes" is then for something else. So Answr looks for the last sentence that it answered, from the end of the
request. After it, the `assistant` messages must have some words of that answer: its first two in a row, or any three in
a row, whatever the case and the punctuation. A part that was cut short counts. "One moment, please.", from the app
itself, doesn't, and neither does a blank message. The line that the agent says before it tries a tool again is no proof
either. When the sentence isn't there, as with only the last one in each request, the answer counts as heard. **So an
app sends back the words that it got.** One that changes them, or leaves them out, hears each question again, and the
log says so once for each session when it changes them.

**Fillers have to be generic.** An app that says something by itself while it waits sends "One moment, please.", and none of
the agent's own words. A filler with those counts as proof that the caller heard the answer.

Requests of one session run one after the other. A client that leaves doesn't stop its turn.

**How much the engine remembers.** Calls live in memory:

| What | Limit |
| :--- | :--- |
| A call | Forgotten 1 hour after its last request, or 10 minutes after it when the agent ended the call or handed it off. Never during a turn |
| All calls | 10,000. When they are that many, a new one takes the place of the call that has been over the longest. When all are open, it is refused |
| The caller's sentence | 2,000 characters. A longer one is refused and not cut, since the end could be "don't book it". The messages before it can be longer |
| A session key | 200 characters |

**A restart forgets every call.** The next request of a call that was forgotten starts a new one from the beginning: the caller
is asked again, and nothing is booked without a new yes. The log has a warning when a new session comes with two or more
sentences of the caller.

**The other fields.** An ignored one is logged the first time that an agent gets it, by name and without its value. That is at most
100 names for each agent, each cut to 80 characters.

| Field | What we do |
| :--- | :--- |
| `temperature`, `top_p`, `frequency_penalty`, `presence_penalty`, `logit_bias`, `seed`, `stop`, `max_tokens`, `max_completion_tokens`, `reasoning_effort`, `verbosity`, `prediction` | Ignored: they steer an LLM |
| `tools`, and a `tool_choice` that is `auto` or `none` | Which tools the client can run now. See [Tools](#tools) |
| `system` and `developer` messages | Go to the live LLM as they are. See [Knowledge](#knowledge). Without a live LLM they are ignored |
| `functions`, `function_call` and `function` messages | Ignored: `tools` took their place |
| `store`, `service_tier`, `user`, `safety_identifier`, `prompt_cache_key`, `prompt_cache_options`, `prompt_cache_retention`, `stream_options.include_obfuscation`, other keys of `metadata` | Ignored: they are about OpenAI's service |
| Any field that isn't OpenAI's | Ignored |
| `n` over 1, `response_format` other than `text`, `modalities` with `audio`, `audio`, a `tool_choice` or `function_call` that asks for a call, `logprobs`, `top_logprobs`, `web_search_options`, `moderation` | Error: the client waits for something that never comes |

A field that is `null` counts as not there. A `content` is a string or a list of `text` parts, which are joined.

**Errors** have the shape of OpenAI, `{"error": {"message", "type", "param", "code"}}`:

| Status | `code` | When |
| :--- | :--- | :--- |
| 401 | `invalid_api_key` | The key is missing or wrong. The answer has the header `WWW-Authenticate: Bearer` |
| 403 | `forbidden_origin` | `LocalOnly`: a web page of another site sent it, or its `Host` isn't this machine |
| 400 | `bad_session` | It is empty, has more than 200 characters, isn't printable ASCII, has `"` or `\`, or the header and `metadata` differ |
| 400 | `unknown_tool_call` | The last message is the result of a call that Answr didn't ask for, or that it forgot |
| 400 | `session_ended` | The call is over, and the caller said something new |
| 400 | `other_model` | The session started with another agent |
| 400 | `unsupported_parameter` | See the fields above. `param` names it: `n`, `messages[2].content[0]` |
| 400 | `bad_request` | Not JSON, over 1 MiB, no `model` or `messages`, an unknown `role`, a wrong type in a field we use, a sentence with no text or with more than 2,000 characters. Without a `model`, the message lists the agents |
| 404 | `model_not_found` | No agent has that name. The message lists those there are |
| 500 | `engine_error` | The turn failed. The reason goes to the log, without what the caller said |
| 503 | `unavailable` | Chat Completions is off on this server, or the agent can't do speech to speech here |
| 503 | `too_many_sessions` | 10,000 calls are open, and this one is new |

A refused request changes nothing and starts no session. Every error has the header `x-should-retry: false`, because OpenAI's
libraries send a 500 twice more by themselves.

**When a tool fails**, the log has a line for each attempt, with the reason and without what was sent or answered:

```text
level=WARN msg="a tool failed" agent=front-desk session=call-1 call=c3 reason="tool \"book_visit\": no outcome fits the result"
```

### Speech interface

`GET /v1/realtime?model=<agent>`, WebSocket. The client sends the caller's audio and plays what it gets. The events are a
subset of OpenAI's Realtime API. Each connection is one call, and needs the same key as Chat Completions. `answr serve` and
`answr-fake` serve it. An agent without a recognizer and a voice on this server answers 503 `unavailable`, and a
recognizer that fails during a call ends it with an `error` with that code.

| Client events | What Answr does |
| :--- | :--- |
| `session.update` | Sets the audio formats and `session.answr.context`, only before the first audio or `response.create`. `instructions`, `tools` and `tool_choice` can change at any time |
| `input_audio_buffer.append` | Gives the audio to the recognizer at once |
| `input_audio_buffer.commit` | Asks the recognizer for the words of what it has |
| `conversation.item.create` | Takes what the caller typed, which the next `response.create` answers, the result of a tool, or a `system` message |
| `conversation.item.truncate` | Learns how much of a reply the client really played |
| `response.create` | The first one makes the agent greet. Later ones answer what was typed. To what was spoken, the agent answers by itself |
| `response.cancel` | Stops a reply |

| Server events | When |
| :--- | :--- |
| `session.created`, `session.updated` | The connection opens, and after each update |
| `input_audio_buffer.speech_started` | The first words of a turn came. **The client stops playing** |
| `input_audio_buffer.speech_stopped`, `.committed`, `conversation.item.added`, `.done`, `conversation.item.input_audio_transcription.completed` | The caller is done, with what they said |
| `response.created`, `response.output_item.added`, `response.content_part.added` | A reply begins |
| `response.output_audio_transcript.delta`, `response.output_audio.delta` | Each sentence, then its sound, faster than it plays |
| `response.output_audio.done`, `response.output_audio_transcript.done`, `response.content_part.done`, `response.output_item.done`, `response.done` | All the sound was sent, or the caller spoke over it, or the voice failed: then `status` is `cancelled`, and the transcript has what had played |
| `response.function_call_arguments.done` | A tool for the client to run |
| `conversation.item.truncated` | After a `truncate` |
| `answr.turn` | Ours, before `response.done`: the `intents` and how sure they are, whether the reply was `recorded`, and the `status` of the call, as in `answr.status` |
| `error` | Something was refused or failed. The call goes on, unless the connection closes too |

- **The agent greets after the first `response.create`**, as in OpenAI's API, so send it once you can play the sound. The agent
  hears from the first audio on. A caller who speaks before the greeting gets an answer, and no greeting.
- **Nothing from before the call is the caller's.** A message that comes before the first `response.create` is an earlier
  conversation, and gets the error `history_not_supported`: a "yes" in it could book something.
- When the agent ends the call or hands it off, the
  server closes the connection with 1000 after the last sound. Play what you have, then hang up.
- **Formats:** `audio/pcm` at 8000, 16000, 24000 (the default) or 48000, `audio/pcmu` and `audio/pcma`.
- **The caller speaks over the agent:** the agent stops, and only what had played counts as heard. The caller has heard a
  question once all but the last three words of its sentence had played. Before that a yes, a no or a thanks answers nothing, and the
  question is asked again. Words that the recognizer sends late are judged by when they were said. How much had played comes
  from the clock, or from the client's `truncate`.
- **When nobody speaks** for 10 seconds after the agent's last word played, the agent asks if the caller is still there, and 10
  seconds after that it says goodbye. The [`silence` handler](../spec/answr.md#handlers) of the agent decides that.
- **A voice that fails doesn't leave the caller in silence.** When it gives an error, or no sound for 5 seconds, the agent says
  its line `common.tool_error` in a response of its own, from a recording if there is one, and the call goes on. What wasn't
  said doesn't count as heard, so a yes to it does nothing and the agent says it again. A call that was at its goodbye ends.
  When nothing can be said, the call ends with an `error`.
- **The recognizer has 5 seconds to connect**, and what the caller says meanwhile waits for it. Then the call ends with an `error`.
- **Words that come late are logged**, once for each call: the audio that came in is more than 2 seconds ahead of what the recognizer
  had heard. ElevenLabs doesn't tell that, so with it nothing is logged. The pause that ends a turn doesn't count. A slow
  network between the client and Answr isn't seen, unless
  its audio comes in bursts, and neither is one while the client sends no audio. A client that sends audio faster than it is spoken gets the
  warning too.
- **While a tool runs again, the caller already hears "One moment, please."** The rest of the reply comes in the same response.
- **A recording wins over the live voice**, by [its name](../spec/answr.md#speech-index).
- **A tool** has 30 seconds to give its `function_call_output`. Then its outcome is `error`.
- **A connection that drops ends the call.** A booking that was sent still gets its answer. There is no way back into a call.
- **A setting that means nothing to Answr is ignored**, and logged once by name, as in Chat Completions: the voice, the turn detection,
  the temperature. So an app for OpenAI connects as it is. What would leave it waiting is an error: another `model`,
  `output_modalities` with text, a format we don't have, a `response.create` with an `input` or a `conversation` of its own, and
  `input_audio_buffer.clear`, since the recognizer has the audio already.
- A call lasts at most 1 hour, a message has at most 1 MiB, a turn 2,000 characters, and 1,000 calls can be open.
- WebRTC and SIP are out. Roomr is the media edge.

### Tools

**Answr never runs a tool. The client does**, with the tools that it already has, as with any LLM. The agent file declares what each tool
takes and [what it can answer](../spec/agent.md#the-result-of-a-tool), and the client offers those that it can run, by name:

```json
{ "model": "front-desk",
  "messages": [{ "role": "user", "content": "I want a checkup on Friday at nine" }],
  "tools": [{ "type": "function", "function": { "name": "check_availability" } }] }
```

The answer asks for the call, with `finish_reason` `tool_calls`:

```json
{ "role": "assistant", "content": null,
  "tool_calls": [{ "id": "call_x7k2_c1", "type": "function",
    "function": { "name": "check_availability", "arguments": "{\"day\":\"friday\",\"time\":\"09:00\"}" } }] }
```

The client runs it and sends the conversation again, with that message and the result:

```json
{ "role": "tool", "tool_call_id": "call_x7k2_c1", "content": "{\"outcome\": \"open\"}" }
```

- **Only the names count.** The parameters are those of the agent file.
- **One call at a time.** `content` has what the agent says before it, such as "One moment, please.".
- **A tool that isn't offered fails at once**, as when `tools` is missing or `tool_choice` is `none`. The agent says its error line, and the
  log has the reason. Tools of the client that the agent file doesn't have are never called.
- **The same id is the same work.** When a tool fails, the agent can ask for it again with the same id, and a client that sends a request
  again gets the same id. **A client must not run an id twice.** Or it books twice.
- **Over audio** it is the same, with the events of Realtime: `session.tools`, `response.function_call_arguments.done` and
  `function_call_output`.

### Knowledge

**Answr has no knowledge base.** What the agent must always know is in its prompt, and the compiler makes recorded answers from it. What a
client looks up during the call, as in RAG, goes in a `system` message, or in `instructions` over audio. Answr gives that text to the live
LLM as it is, after the prompt of the agent, for the turns that the graph has no answer for. Each request replaces the text of the
one before. A prepared answer still comes first, so a fact that changes belongs in a tool, and not in both places. An agent without a live LLM can't use the text, and the log says so.

### Which speech and models to use

| What | Where | Example |
| :--- | :--- | :--- |
| Which models an agent wants before the call (`build`) and during it (`call`), voice and recognizer included | `agent.yaml`, as `provider/model` | `deepgram/aura-2-thalia-en` |
| Which live LLM a bundle wants, and its prompt | `live.json` in the bundle, never with a key | `groq/openai/gpt-oss-20b` |
| Which recognizer and voice a bundle wants | `speech.json` in the bundle, never with a key | `deepgram/flux-general-en-v1.5` |
| How to reach each provider | `answr.yaml`, with [secrets as references](../spec/server.md#references): `${NAME}`, `secret://env/NAME` or `secret://file/<path>` | `providers.deepgram.apiKey` |
| Another one to compile, for one run | A flag, instead of `build.llm` | `--llm` |

The live voice must be the one in the recordings. The engine refuses to start an agent when it can't provide that voice.
Whoever wants another pipeline uses the LLM interface and brings their own speech.

**One format for every live LLM: OpenAI's Chat Completions.** The compiler can also ask Claude, through `providers/anthropic`:
Anthropic's own API, streamed, because an answer can take minutes. Its docs say that its OpenAI-compatible API is for testing.

OpenAI, Gemini and Groq speak Chat Completions, and so do many servers that people run themselves. Package `providers/openai` asks all of them, with tools and without streaming or structured
output. Among servers with this API, only OpenAI, Gemini and Groq are tested, and "tested" means
against the fake. Of the real ones, only Gemini was asked, a few times by hand, and before the live LLM said just one piece.

**OpenAI's newer models limit tools in Chat Completions.** Answr sends `reasoning_effort: "none"` to OpenAI
with every request that has tools, so it can only use models that take both:

| Model | Tools in Chat Completions |
| :--- | :--- |
| From GPT-5.4 on | [Only with `none`](https://developers.openai.com/api/docs/guides/migrate-to-responses). OpenAI's own example uses GPT-5.6 Terra |
| GPT-6 Astra, GPT-6.1 Sol | [None](https://developers.openai.com/api/docs/guides/migrate-to-responses) |
| GPT-6.2 Astra, GPT-6.2 Sol | None: they [refuse `none`](https://developers.openai.com/api/docs/guides/reasoning) |

## Fakes and conformance

The approach that worked for Roomr and Fonoster: the fake is the real thing with scripted edges, and one suite runs against both.

| Fake | For | What it is |
| :--- | :--- | :--- |
| Fake providers | Answr's own tests | An LLM, a voice and a recognizer with set answers, delays and failures |
| `answr-fake` | Everyone who calls Answr, such as Autopilot | The real engine with fake providers and a control API |

[`FAKES.md`](FAKES.md) says how to start the fake providers from a Go test, script them and read what they were asked. The
LLM is a server. The voice and the recognizer are fakes inside the process.

Cases are numbered, language-neutral files in `spec/conformance/`:

| Family | Covers | | Family | Covers |
| :--- | :--- | :--- | :--- | :--- |
| `SPC-nnn` | Formats and validation | | `CMP-nnn` | Compiler stages, with recorded LLM answers |
| `COR-nnn` | State machine: events in, effects out | | `ENG-nnn` | HTTP and WebSocket contracts |
| `NLU-nnn` | Values and matching, per language | | `TRN-nnn` | The turn: notes and times in, sentences out |
| `REC-nnn` | Call records: a call in, a vCon out | | | |

Tests carry their case id. A case number is never reused. An issue names the cases that must fail before it and pass after it.

**Fakes prove mechanics. The benchmark agents prove quality.** A conformance case never says how an agent should converse.

## Benchmark agents

Written by us, all fictional, inspired by the examples that LiveKit, Pipecat and Vapi publish. Each has fake tools, scripted
calls, and held-out callers that nobody tunes against.

| Agent | Language | What it stresses |
| :--- | :--- | :--- |
| Dental front desk | English | Booking, moving, canceling. The link to the prototype |
| Patient line | English | Checking identity first, then visits and billing |
| Order support | English | Order numbers, returns |
| Lead qualification | English | Outbound, open answers |
| Hotel reception | Spanish | Dates, several tasks in one call, policies |
| Personal banking | Spanish | Many similar questions, money |
| Property management | Spanish | Picking the right task, handing off to a person |
| Food ordering | Spanish | Several items with changes. **A stretch: measured, but blocks nothing** |

## Milestones

| | Delivers | Done when | Paid |
| :--- | :--- | :--- | :--- |
| 1 | `spec`, `core`, `nlu`, fake providers, numbered cases, a first `answr-fake` with basic Chat Completions | The dental bundle passes the prototype's 19 scenarios in the terminal and through `answr-fake`, with no network | No |
| 2 | The eight agents and `compiler`, built on recorded LLM answers | All eight compile from recordings | No |
| 3 | `evals` and the **free gate** | On the seven agents that count, every scripted call passes, and unseen phrasings are understood well enough. The bar is set once we have a first measurement | No |
| 4 | The full LLM interface | Pipecat and Autopilot hold a call through it | No |
| 5 | The speech interface, with Whisper and Kokoro | Whole calls over audio, against the fakes and locally | No |
| 6 | **The paid gate** | Within 5 points of the usual pipeline over about 25 held-out calls per agent, and no agent more than 15 behind | Yes, each run approved |
| 7 | Release | Docs, images, recordings with a production voice | Yes, each run approved |

The risk we accept: a problem that only real conversation shows is found late, at milestone 6.

## Open

1. **Lists of items**, for food orders. Not in 0.1.
2. **End of turn.** Which model, small enough for a CPU and with both sides of the call. Until then a silence timer decides,
   and the wait times of milestone 6 need a streaming recognizer.
3. **Kokoro's Spanish** has few voices, and nobody here has listened to them for this yet.
4. **The caller speaks over the agent.** The engine stops the reply. The state machine doesn't take `interrupted` yet, so the
   state doesn't have the words that were heard.
5. **Caller matching.** What it is for, which earlier calls it compares with, and who keeps the voiceprints.
