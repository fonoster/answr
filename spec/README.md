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
| `turn` | What a matcher may know after the event: `date`, `flow`, `waiting`, `slot`, `slots`, `partial`, `asked`, `rejected` and `answered`. A key left out is empty |

A runner saves and loads the state between every two steps and runs each step twice. A case fails if the state loses
something or the two runs differ. The keys of the state are private to each runtime.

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

### Families

| Family | Covers |
| :--- | :--- |
| `SPC` | Formats and validation |
| `COR` | State machine: events in, effects out |
| `NLU` | Values and matching, per language |
| `CMP` | Compiler stages, with recorded LLM answers |
| `ENG` | HTTP and WebSocket contracts. So far, tools over HTTP |

`SPC`, `COR` and `ENG` have cases so far. Run them all, one family, or one case:

```bash
go test -run TestConformance ./...
go test -run TestConformance ./spec/...            # SPC
go test -run TestConformance ./core/...            # COR
go test -run TestConformance ./providers/tools     # ENG
go test -run TestConformance/SPC-011 ./spec/...
```

A new case takes the next free number. **A number is never reused**, even when its case is removed.

Retired: `SPC-038`, which said that an accepted offer could run its call again.
