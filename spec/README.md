# Answr formats, version 0.1 (draft)

| File | What it is | Written by |
| :--- | :--- | :--- |
| [`agent.md`](agent.md), [`agent.schema.json`](agent.schema.json) | The source: a prompt, tools and evals in YAML or JSON | A person |
| [`answr.md`](answr.md), [`answr.schema.json`](answr.schema.json) | The `.answr` bundle: the state machine and everything needed to run it | The compiler |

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
| `format` | `agent` or `graph` |
| `base` | The document to start from, relative to the case file |
| `change` | JSON Patch operations on it. Only `add`, `remove` and `replace` |
| `text` | Instead of `base` and `change`, when the case is about raw text, such as a repeated YAML key |
| `problems` | The exact list, in order. Empty for a valid document. Messages are not compared |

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

`syntax` is checked first, then `schema`, then the rest together, sorted by path, code and missing name. Two missing things are two
problems.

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

### Hearing and saying values

`NLU` cases hold sentences by language, and one case is one ability. The values are the same in every language, and a case
about something that only one language has holds only that one. Two formats cover values:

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

- `entities` is a directory next to the cases, with one file per language: entities by id, as in `graph.json`.
- `entity` is the one the case is about. A row may have its own `entity`, which wins over the file's.
- `date` is the date of the call.
- **`"value": null` means that nothing is heard.** A `problem` is `invalid` or `partial`, and only `partial` can have a
  `value` too.
- What a visit can be for tells "my cleaning on Thursday", a visit the caller has, from a day they want. The runner takes
  these words (`Things`) from every `choice` in that language's entity file: the keys, each `say` and the synonyms.
- A key that the format doesn't list fails.
- `TestConformance/NLU-006/es` runs one language of one case.

### Families

| Family | Covers |
| :--- | :--- |
| `SPC` | Formats and validation |
| `COR` | State machine: events in, effects out |
| `NLU` | Values and matching, per language |
| `CMP` | Compiler stages, with recorded LLM answers |
| `ENG` | HTTP and WebSocket contracts. So far, tools over HTTP |

`SPC`, `NLU` and `ENG` have cases so far. Run them all, one family, or one case:

```bash
go test -run TestConformance ./...
go test -run TestConformance ./spec/...            # SPC
go test -run TestConformance ./nlu/lang            # NLU, hear and say
go test -run TestConformance ./providers/tools     # ENG
go test -run TestConformance/SPC-011 ./spec/...
```

A new case takes the next free number. **A number is never reused**, even when its case is removed.

Retired: `SPC-038`, which said that an accepted offer could run its call again.
