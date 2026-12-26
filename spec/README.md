# Answr formats, version 0.1 (draft)

| File | What it is | Written by |
| :--- | :--- | :--- |
| [`agent.md`](agent.md), [`agent.schema.json`](agent.schema.json) | The source: a prompt, tools and evals in YAML or JSON | A person |
| [`answr.md`](answr.md), [`answr.schema.json`](answr.schema.json), [`manifest.schema.json`](manifest.schema.json), [`live.schema.json`](live.schema.json), [`speech.schema.json`](speech.schema.json), [`recordings.schema.json`](recordings.schema.json) | The `.answr` bundle: the state machine and everything needed to run it | The compiler |
| [`server.md`](server.md), [`server.schema.json`](server.schema.json) | `answr.yaml`, the configuration of `answr serve` | An operator |

[`examples/dental`](../examples/dental) holds one agent in both forms. It was converted from the AoTVoiceAI prototype.

## Conformance cases

[`conformance/`](conformance) has numbered cases in JSON, for a runtime in any language. One file is one case, named by its id:

```json
{
  "id": "SPC-011",
  "title": "Every outcome of a called tool needs a branch",
  "format": "graph",
  "base": "../../examples/dental/graph.json",
  "change": [{ "op": "remove", "path": "/flows/book_visit/steps/3/on/full" }],
  "problems": [{ "code": "missing_branch", "path": "/flows/book_visit/steps/3/on" }]
}
```

| Key | What |
| :--- | :--- |
| `format` | `agent`, `graph`, `manifest`, `live`, `speech`, `recordings`, `bundle` or `server` |
| `base` | The document to start from, relative to the case file |
| `change` | JSON Patch operations on it. Only `add`, `remove` and `replace` |
| `text` | Instead of `base` and `change`, when the case is about raw text, such as a repeated YAML key |
| `problems` | The exact list, in order. Empty for a valid document. Messages are not compared. In a `path`, a name of more than 80 characters is cut there and ends in `…` |
| `more` | `true` when the graph has more than the 100 problems listed, and the error must say so. Otherwise left out |
| `rows` | A list of cases in one file. What a row has depends on the `format`: `change` and `problems` on the same `base`, or the keys below for `bundle` and `server` |

The format `bundle` has only `rows`, about the size of its files:

```json
{ "id": "SPC-060", "title": "A JSON file has at most 4 MiB, and any other file 64 MiB", "format": "bundle",
  "rows": [{ "path": "graph.json", "size": 4194304, "refused": false }, { "path": "graph.json", "size": 4194305, "refused": true }] }
```

In each row, a valid bundle has the file at `path` made `size` bytes long, with spaces at the end of JSON and zeros at the end of
any other file, and its digest made right. `refused` says whether that size must be refused, with an error that names the file and
the limit. The zeros break the classifier, so there only an error about the size counts.

The format `server` has only `rows` too. Each one is an `answr.yaml`, with these keys:

| Key | What |
| :--- | :--- |
| `text` | The file |
| `env` | The environment variables. Any other is unset |
| `value` | Optional: the document with its defaults and variables filled in, and its secrets as they are written |
| `problems` | As above |

The codes, and the place each one points to:

| Code | Meaning | `path` points to |
| :--- | :--- | :--- |
| `syntax` | Not YAML or JSON, or a repeated key | `""`, the whole document |
| `schema` | Breaks the published schema, unknown keys included | The deepest failing place. At most one per document |
| `unknown_ref` | Names a slot, entity, tool, line or outcome that doesn't exist | The value that names it, or the key for an outcome in `on` |
| `missing_branch` | A called tool has an outcome with no branch | The step's `on` |
| `missing_argument` | A required tool parameter isn't in `with` | The step's `with` |
| `missing_line` | One of the lines the runtime uses by name is missing | `/lines` |
| `value_not_known` | A line, a `with` or a `set` uses a value that isn't known at that point | The place that names the line, the parameter in `with`, or the slot in `set` |
| `duplicate_id` | Two steps of one flow share an `id` | The second step's `id` |
| `missing_intent` | A flow has no `flow` intent with its id, so nothing can start it | The flow |
| `not_collected` | A `clear` names a slot that no `collect` of its flow fills, so nothing would fill it again. In the agent's `handlers` and in `completed`, one flow that collects it is enough | The entry in `clear` |
| `newer_format` | The bundle needs a newer runtime. Only in a manifest | `/answr` |
| `unset_variable` | A `${NAME}` without a default is unset or empty. Only in a server | The value that has it |
| `bad_secret` | In a server, a secret isn't written as a reference, or has a default. In an agent or a graph, the `url` of a tool has a user or a password | The secret, or the `url` |

`syntax` is checked first, then `schema`, then the rest together, sorted by path, code and missing name. Two missing things are two
problems. In a manifest, `newer_format` is checked right after `syntax`, and then it is the only problem.
In a server, `unset_variable` is checked right after `syntax`, and nothing else is checked until every variable has a value.

### State machine cases

A `COR` case is a graph, the events that go in and the effects that must come out:

```json
{
  "id": "COR-001",
  "title": "A flow asks for the first slot it lacks",
  "graph": "graphs/visits.json",
  "steps": [
    { "event": { "type": "start", "date": "2026-12-21", "seed": 1 },
      "effects": [{ "type": "say", "line": "greeting", "text": "Hello." }] },
    { "event": { "type": "heard", "text": "book Friday", "reading": { "intents": [{ "id": "book", "confidence": 1 }], "values": [{ "entity": "weekday", "value": "friday" }], "complete": true, "aside": false } },
      "effects": [{ "type": "say", "line": "book.time", "text": "What time?" }] }
  ]
}
```

| Key | What |
| :--- | :--- |
| `graph` | The graph to run, relative to the case file. It is valid |
| `change` | JSON Patch operations on it, as above |
| `steps` | The events of one session, in order. The first one meets a session that hasn't started |
| `effects` | What the event must give, exactly and in order |
| `error` | `true` instead of `effects`, when the event can't happen then. The state stays as it was. Messages are not compared |
| `turn` | What a matcher may know after the event: `date`, `flow`, `waiting`, `slot`, `slots`, `known`, `partial`, `asked`, `rejected` and `answered`. A key left out is empty |

A runner saves and loads the state between every two steps and runs each step twice. A case fails if the state loses
something or the two runs differ. The keys of the state are private to each runtime.

### Turn cases

A `TRN` case is the notes of one call and the times at which the host asks whether the caller is done. The format is `turn`:

```json
{
  "id": "TRN-001",
  "title": "A complete sentence ends the turn after a short pause",
  "format": "turn",
  "steps": [
    { "note": { "by": "speech", "at": 1000, "words": { "text": "a checkup" } } },
    { "note": { "by": "intent", "at": 1010, "about": 1, "reading": { "intents": [{ "id": "book", "confidence": 1 }], "complete": true, "aside": false } } },
    { "now": 1999, "again": 2000 },
    { "now": 2000, "heard": { "text": "a checkup", "reading": { "intents": [{ "id": "book", "confidence": 1 }], "complete": true, "aside": false } } }
  ]
}
```

| Key | What |
| :--- | :--- |
| `note` | Adds a note. `by` is `typed`, `speech` or `intent`, and `at` is when it came, in ms. `about` is how many notes a reading has read. Without it, all before it |
| `words.ended` | In a spoken `note`: the recognizer believes that the caller is done. A `complete` reading then ends the turn at once, and one that isn't still waits. Default false |
| `words.unsure` | With `ended`: the recognizer isn't sure, and the caller can go on. Default false |
| `words.deciding` | In a spoken `note`: the agent asked a `confirm` or an `offer`. An `unsure` end then doesn't end the turn: it waits for one that is sure, or for the pause. Default false |
| `now` | Asks at that time |
| `heard` | What the caller said, when they are done: the event without its `type`. Without it, the answer must be to wait |
| `again` | When to ask next if no other note comes. Without it, the answer must be that there is no such time |

### Tools over HTTP

A case with the format `tool_http` is one call of a tool: the answer of its service, and the result it must give.

```json
{
  "id": "ENG-005",
  "title": "The first outcome that fits wins",
  "format": "tool_http",
  "tool": {
    "description": "Check a time.",
    "effect": "read",
    "parameters": { "type": "object", "properties": { "day": { "type": "string" } } },
    "outcomes": {
      "open": { "when": { "status": [200] } },
      "taken": { "when": { "match": { "/status": "taken" } } }
    },
    "http": { "method": "POST", "url": "/tools/check" }
  },
  "session": "s1",
  "call": { "call": "c1", "tool": "check", "arguments": { "day": "friday" } },
  "answer": { "status": 200, "body": { "status": "taken" } },
  "request": { "method": "POST", "path": "/tools/check", "headers": { "Idempotency-Key": "\"s1/c1\"" }, "body": { "day": "friday" } },
  "result": { "call": "c1", "outcome": "open" }
}
```

| Key | What |
| :--- | :--- |
| `tool` | A tool as in `graph.json`. The runner puts the address of its server before `url` |
| `session` | The session id |
| `call` | The `call` effect, without its `type` |
| `answer` | `status` with `body` (any JSON) or `text` (sent as it is), and optional `headers`. Or `"timeout"`: no answer comes |
| `request` | Optional: what the service must get. `path` has the query, with its names in byte order and a space as `+`. Only the headers listed are compared. Without `body`, there must be none |
| `result` | The exact `tool_result` event, without its `type` |

In every case the service must get exactly one request.

### Chat Completions

A case with the format `chat` is one or more requests to the engine, in order, and what each one gets.

```json
{
  "id": "ENG-023",
  "title": "The session can be in the metadata",
  "format": "chat",
  "graph": "../../examples/dental/graph.json",
  "date": "2026-12-21",
  "matches": { "i'd like to book a cleaning": { "intent": "book_visit", "confidence": 0.99 } },
  "tools": [],
  "steps": [
    {
      "body": {
        "model": "agent",
        "messages": [{ "role": "user", "content": "I'd like to book a cleaning" }],
        "metadata": { "answr_session": "s1" }
      },
      "status": 200, "content": "What day works for you?", "answr": { "status": "open" }
    }
  ]
}
```

| Key | What |
| :--- | :--- |
| `graph`, `change` | As in the state machine cases. The runner sets `policy.variety` to 0 |
| `date` | The day of every call |
| `key` | Optional: the key that the engine asks for |
| `matches` | As in a `reading` case |
| `tools` | What the tools answer: the rules of [`FAKES.md`](../docs/FAKES.md#tools) |
| `llm` | Optional: how the live LLM behaves, with the keys of [`FAKES.md`](../docs/FAKES.md#behavior). Only `agent` has it |
| `steps` | The requests |

The engine serves the same graph twice, as `agent` and as `other`. The keys of a step:

| Key | What |
| :--- | :--- |
| `request` | The method and the path. Without it, `POST /v1/chat/completions` |
| `session`, `authorization` | The headers `Answr-Session` and `Authorization`. Without the key, there is no header |
| `body` | Any JSON, or a string that is sent as it is |
| `status` | The HTTP status |
| `content`, `answr` | The whole text of the answer, and its `answr` object. When the body has `"stream": true` the runner joins the chunks, and checks that the stream is as in [`ARCHITECTURE.md`](../docs/ARCHITECTURE.md#llm-interface) |
| `models` | Instead of those two, for `GET /v1/models`: the ids, in order |
| `error` | Instead of those: the `code` of the error, its `param` unless it is null, and optionally `names`, which its message must have |
| `calls` | Optional: how many requests the tools got in this step |

### Calls over audio

A case with the format `realtime` is one connection to `/v1/realtime`, with an agent named `front-desk`. It has `graph`, `date`,
`matches` and `tools` as in a `chat` case. Optional `hears` is what the recognizer hears, and at which ms of the audio.

```json
"hears": [{ "atMs": 1000, "text": "I'd like to book a cleaning" }],
"steps": [
  { "send": { "type": "session.update", "session": { "instructions": "Be brief." } },
    "error": { "code": "unsupported_parameter", "param": "session.instructions" } },
  { "audio_ms": 3000, "says": "What day works for you?" }
]
```

| Key of a step | What |
| :--- | :--- |
| `send` or `audio_ms` | One event of the client, or that much silence |
| `says` | All that the agent says until 4 seconds later. Without it, nothing |
| `error` | The `code` and `param` of the only `error` event. Without it, there must be none |

### Hearing and saying values

`NLU` cases hold sentences by language, and one case is one ability. The values are the same in every language, and a case
about something that only one language has holds only that one. Three formats cover values:

```json
{
  "id": "NLU-006",
  "title": "A day the caller turns down is not the day",
  "format": "hear",
  "entities": "entities",
  "entity": "day",
  "date": "2026-12-23",
  "sentences": {
    "en": [{ "text": "Tuesday instead of Monday", "value": "tuesday" }, { "text": "not Monday", "value": null }],
    "es": [{ "text": "el lunes no, mejor el martes", "value": "tuesday" }]
  }
}
```

| Format | Needs | A row |
| :--- | :--- | :--- |
| `hear` | `entities`, `entity`, `date` | `text`, and `value`, `problem` or both. Optional `expected`: the agent just asked for it. Default false |
| `say` | `entities`, `entity` | `value` and `say`: `{ "value": "09:30", "say": "nine thirty" }` |
| `correct` | Nothing else | `text`, and `value` or `problem`. Optional `before`: the name we have, or had before the caller said it was wrong. Optional `expected`, as in `hear` |

- `entities` is a directory next to the cases, with one file per language: entities by id, as in `graph.json`.
- `entity` is the one the case is about. A row may have its own `entity`, which wins over the file's.
- `date` is the date of the call.
- **`"value": null` means that nothing is heard.** A `problem` is `invalid` or `partial`, and only `partial` can have a
  `value` too.
- What a visit can be for tells "my cleaning on Thursday", a visit the caller has, from a day they want. The runner takes
  these words (`Things`) from every `choice` in that language's entity file: the keys, each `say` and the synonyms.
- `correct` is about a `person_name` after a correction or a spelling. It has no entity, so its `problem` is never `partial`:
  `{ "text": "It's s o f i a.", "before": "Safia Bennett", "value": "Sofia Bennett" }`.
- A key that the format doesn't list fails.
- `TestConformance/NLU-006/es` runs one language of one case.

### Matching cases

These `NLU` cases are about finding the intent of a sentence. Their vectors have 2 dimensions, so no case needs a model. `alone` is the task that it only names, when there is one.
Every key is required, and an unknown one fails.

`clean` prepares sentences for the model:

```json
{ "id": "NLU-041", "title": "Clean text in English", "format": "clean",
  "rows": [{ "text": "Yes! It's 9:30, right?", "clean": "yes it's 9:30 right" }] }
```

`words` gives the [features of the words](answr.md#the-classifier) of a clean sentence, by position. The rest are 0. They are
compared within 0.0001:

```json
{ "id": "NLU-177", "title": "The features of the words of a sentence", "format": "words", "clean": "how", "features": 1024,
  "values": { "94": -0.2785, "396": 0.2785, "978": -0.6963 } }
```

`match` runs a classifier on the vector of a sentence. `head` has what [`head.safetensors`](answr.md#the-classifier) has,
apart from the model. `confidence` is compared within 0.0001. `alone` is the task that the sentence only names, when there is one:

```json
{ "id": "NLU-043", "title": "The best intent and its probability", "format": "match",
  "head": { "intents": ["a", "b"], "coef": [[2, 0], [0, 2]], "bias": [0, 0], "vectors": [[1, 0], [0, 1]], "owner": [0, 1],
            "minConfidence": 0.45, "minSimilarity": 0.55 },
  "vector": [1, 0], "intent": "a", "confidence": 0.8808 }
```

The heads of these cases have no features of words, and `train` has none either.

`train` trains only the weights. The vectors stand for the phrasings of each intent, and `coef` has a row for each intent, in
sorted order:

```json
{ "id": "NLU-047", "title": "Training finds the one minimum", "format": "train",
  "vectors": { "a": [[1, 0], [0.9, 0.1], [0.8, 0.3]], "b": [[0, 1], [0.2, 0.9]], "c": [[-1, 0]] },
  "coef": [[2.4472, -1.6284], [-0.1205, 3.0035], [-2.3267, -1.3751]], "bias": [0.5194, -0.8093, 0.2899], "tolerance": 0.001 }
```

The weights are the one minimum of this function whose biases add up to zero, so any correct method finds them. Here n is the
number of phrasings, L of intents, and `wᵢ = n / (L · count(yᵢ))`:

`(1/n) Σ wᵢ · −log softmax(coef·xᵢ + bias)[yᵢ]  +  (0.05 / 2n) · ‖coef‖²`

`thresholds` sets both thresholds. A row is a phrasing that was [left out of the training](answr.md#the-phrasings), with the intent it should
get and its best intent before any threshold:

```json
{ "id": "NLU-048", "title": "A wrong intent costs three misses", "format": "thresholds",
  "rows": [{ "want": "off_map", "intent": "a", "confidence": 0.52, "similarity": 0.9 },
           { "want": "a", "intent": "a", "confidence": 0.47, "similarity": 0.9 },
           { "want": "a", "intent": "a", "confidence": 0.48, "similarity": 0.9 }],
  "minConfidence": 0.62, "minSimilarity": 0.5 }
```

`minConfidence` is tried from 0.20 to 0.70 and `minSimilarity` from 0.30 to 0.70, in steps of 0.05. A row costs 0 when right, 1
when it falls to `off_map`, and 3 when it gets any other wrong intent. With `low` the lowest cost of a pair, each pair counts
`exp((low − cost) / (0.04 · max(low, 1)))`, and the thresholds are the mean of all pairs, so counted, rounded to two
decimals. A small change in the scores then moves them a little, and never by a whole step.

### Reading cases

A `reading` case is a sentence with the call around it, and the whole reading it must give:

```json
{
  "id": "NLU-052",
  "title": "A no at the start of the answer, and a new day",
  "format": "reading",
  "graph": "../../examples/dental/graph.json",
  "turn": { "date": "2026-12-21", "flow": "book_visit", "waiting": "confirm", "slots": { "day": "monday" } },
  "matches": { "no make it thursday": { "intent": "off_map", "confidence": 0.25 } },
  "text": "no, make it Thursday",
  "reading": {
    "intents": [{ "id": "deny", "confidence": 1 }],
    "values": [{ "entity": "weekday", "value": "thursday" }],
    "complete": true, "aside": false
  }
}
```

| Key | What |
| :--- | :--- |
| `graph`, `change` | As in the state machine cases |
| `turn` | What is known about the call, with the keys of `turn` in a state machine case. A key left out is empty |
| `matches` | What the matcher gives, by clean text, so no case needs a model. `alone` is the task that it only names, when there is one. A sentence with a value is also matched in pieces, and they are listed too. A text that isn't listed fails the case |
| `words` | The intents that have each word in their phrasings, for `left`. Default: the matcher doesn't know, and nothing is left |
| `text` | What the caller said |
| `final` | The host knows that the caller is done. Default false |
| `before` | What the caller said in the turn before. Default none |
| `ended` | The words are spoken, and the recognizer believes that the caller is done. Default false |
| `reading` | The reading, compared whole. `confidence` must be equal |
| `items` | For a table, a list instead of the keys from `turn` to `reading`. Each item has those keys |

### Families

| Family | Covers |
| :--- | :--- |
| `SPC` | Formats and validation |
| `COR` | State machine: events in, effects out |
| `NLU` | Values and matching, per language |
| `CMP` | Compiler stages, with recorded LLM answers |
| `ENG` | HTTP and WebSocket contracts. So far, tools over HTTP, Chat Completions and calls over audio |

`SPC`, `COR`, `NLU` and `ENG` have cases so far. Those of `CMP` are Go tests, with the recorded answers in `examples/`. So are `ENG-051` to `ENG-054` and `ENG-060`,
which need a clock, and providers that hang. Run them all, one family, or one case:

```bash
go test -run TestConformance ./...
go test -run TestConformance ./spec/...            # SPC
go test -run TestConformance ./core/...            # COR
go test -run TestConformance ./providers/tools     # ENG, tools over HTTP
go test -run TestConformance ./engine              # ENG, Chat Completions and calls over audio
go test -run TestConformance ./nlu/                # NLU, matching and reading
go test -run TestConformance ./nlu/lang/           # NLU, hear, say and correct
go test -run TestConformance/SPC-011 ./spec/...
go test -run TestConformance/NLU-043 ./nlu/
```

A new case takes the next free number. **A number is never reused**, even when its case is removed.

Retired: `SPC-038`, which said that an accepted offer could run its call again.
