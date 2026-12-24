# The `.answr` bundle

One compiled agent. A runtime needs nothing else to hold a conversation, apart from the matching model, which the bundle
names by digest.

## Contents

A ZIP file. The same files in a plain directory are also valid, for development.

| Path | Needed | What |
| :--- | :--- | :--- |
| `manifest.json` | yes | Format version, agent, digest of every file, matching model, voice, what the runtime must support |
| `graph.json` | yes | The state machine. [Schema](answr.schema.json) |
| `nlu/head.safetensors` | yes | The trained intent classifier: weights, example vectors, thresholds |
| `nlu/examples.json` | yes | The phrasings it was trained on, so another model can be trained without an LLM |
| `live.json` | no | The system prompt, for turns the graph can't answer |
| `speech/index.json`, `speech/clips/` | no | The recordings, one set per voice |
| `report.json` | no | What was compiled, what stays live, what it cost |

A bundle without `speech/` is a **text** bundle. A runtime says which it supports: `text` or `speech`.

### Rules for the manifest

- A runtime refuses a bundle with a newer minor version while the format is 0.x.
- `nlu.model` has an id, a digest, the vector size, the pooling and the text cleaning rules. **A runtime refuses to run
  the classifier on any other model**, because its weights only mean something for that one.
- No secrets. HTTP headers hold `secret://name` references, and the engine resolves them.

### Speech index

A clip is found by what it says: `sha256(voice + "\n" + text)`, with every value filled in. So the runtime first writes
the sentence and then looks for a recording. If there is none, that sentence is spoken live, in the same voice.
Unchanged sentences keep their clip between compiles.

## Concepts

| Concept | Meaning | In Rasa |
| :--- | :--- | :--- |
| **Intent** | What a sentence is for. `flow` starts a task, `answer` is a fact, `control` steers (yes, no, repeat, goodbye) | intent |
| **`off_map`** | Reserved: nothing here fits. Trained with its own examples | fallback |
| **Entity** | A type of value and how to hear and say it: weekday, time, choice, name | entity |
| **Slot** | A named place for a value. Two slots can share an entity: `from` and `to` | slot |
| **Tool** | Something outside, with parameters, an effect and a closed list of outcomes | custom action |
| **Flow** | The ordered steps of a task: `collect`, `confirm`, `call` | flow |
| **Branch** | What happens on each outcome: `next`, `finish`, `ask`, `offer`, `handoff`, `end` | `next` with `if` |
| **Line** | Something the agent says, with several wordings and how usual each one is | response |
| **Policy** | What the author chose for turns off the map and repeated misses | `config.yml` |

Rasa's CALM flows are the closest relative, and `collect` is theirs. The differences: branches are tool outcomes and
not expressions, so the compiler can prove that each one has a reply; and corrections are part of the semantics below.

### Entities

`choice`, `boolean`, `integer`, `number`, `digits`, `date`, `weekday`, `time`, `phone`, `email`, `person_name`, `text`.

- Values are canonical: `09:30`, `2026-12-24`, `+15551234567`.
- An entity with `values` is **closed**, so every sentence that uses it can be recorded. Any other is **open**, and the
  sentence that contains it is spoken live.
- When a flow has two slots of one entity, a value goes to the slot that was just asked. Otherwise to the slot whose
  `cues` are next to it ("**from** Boston"). Otherwise the runtime asks.

## How it runs

The runtime is a pure function. It does no I/O, reads no clock and rolls no dice: the time and the random seed are inputs.

```
step(graph, state, event) -> (state, effects)
```

| Event | |
| :--- | :--- |
| `start` | Session begins. Context values, date, seed |
| `heard` | A sentence and its reading: intents with confidence, values, whether it is complete |
| `tool_result` | Outcome and fields for a call id |
| `live_done` | The live model answered, or hands the turn back with a topic and values |
| `interrupted` | How much of the last reply was really played |
| `silence` | The host's idle timer fired |

| Effect | |
| :--- | :--- |
| `say` | Line, values, final text |
| `call` | Tool, arguments, call id |
| `ask_live` | The turn, the state, and the question the graph is waiting on |
| `handoff`, `end` | For the host to carry out |

State is plain JSON, so a session can be saved, moved or replayed.

### Walking a flow

1. Go through the steps from the top. Stop at the first one that needs the caller or a tool.
2. `collect` is skipped when its slot has a value.
3. `confirm` and `call` remember the values they used. They are skipped while those values are the same, and **run again
   when one changes**. So a correction at any point needs no extra steps.
4. An `answer`, or a flow with only `read` tools, can interrupt a flow. Afterwards the flow repeats its question (`again`).
5. While a call is pending, new sentences wait. Only `stop_task` and `goodbye` are taken at once, and neither cancels a
   `write` that was already sent.

### What the runtime guarantees

Only mechanics, the same for every agent:

1. **The graph is complete.** Every outcome of a called tool has a branch, and every line only uses values known at that
   point. A compiler refuses a graph that breaks this, because it would fail in the middle of a call.
2. **A retry is not a second call.** It carries the same call id, as an idempotency key.
3. **The state is honest.** `interrupted` records what was really played, so the graph and the live model can know it.

### What it does not decide

How a good conversation goes. The runtime, the compiler and the libraries add no confirmation, read-back or question that
the agent's author didn't ask for:

| Behavior | Comes from | Checked by |
| :--- | :--- | :--- |
| Whether to confirm before booking, and what to read back | The prompt, which becomes a `confirm` step and its line | Evals |
| Asking for a full name, or for its spelling | The prompt | Evals |
| How sure to be before hanging up | `confidence` on that intent, in the bundle | Evals |
| Reading a sentence right | The matcher and its phrasings | Evals |

When an agent books the wrong name, the fix is a better prompt and an eval that catches it. It is not a rule here.

## Conformance

`spec/conformance/` will hold cases as JSON: a graph, a list of events and the effects they must give. Cases need no model, network
or audio. A runtime in any language is an Answr runtime when it passes them.

## Not in 0.1

Conditions on values, flows that call flows, lists as slot values, knowledge bases, more than one language per bundle.
