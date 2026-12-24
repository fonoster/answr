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

| Family | Covers |
| :--- | :--- |
| `SPC` | Formats and validation. The only family with cases so far |
| `COR` | State machine: events in, effects out |
| `NLU` | Values and matching, per language |
| `CMP` | Compiler stages, with recorded LLM answers |
| `ENG` | HTTP and WebSocket contracts |

Run them all, or one:

```bash
go test -run TestConformance ./spec/...
go test -run TestConformance/SPC-011 ./spec/...
```

A new case takes the next free number. **A number is never reused**, even when its case is removed.

Retired: `SPC-038`, which said that an accepted offer could run its call again.
