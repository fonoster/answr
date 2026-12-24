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

### Matching cases

These `NLU` cases are about finding the intent of a sentence. Their vectors have 2 dimensions, so no case needs a model.
Every key is required, and an unknown one fails.

`clean` prepares sentences for the model:

```json
{ "id": "NLU-041", "title": "Clean text in English", "format": "clean",
  "rows": [{ "text": "Yes! It's 9:30, right?", "clean": "yes it's 9:30 right" }] }
```

`match` runs a classifier on the vector of a sentence. `head` has what [`head.safetensors`](answr.md#the-classifier) has,
apart from the model. `confidence` is compared within 0.0001:

```json
{ "id": "NLU-043", "title": "The best intent and its probability", "format": "match",
  "head": { "intents": ["a", "b"], "coef": [[2, 0], [0, 2]], "bias": [0, 0], "vectors": [[1, 0], [0, 1]], "owner": [0, 1],
            "minConfidence": 0.45, "minSimilarity": 0.55 },
  "vector": [1, 0], "intent": "a", "confidence": 0.8808 }
```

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

`thresholds` sets both thresholds. A row is one `check` phrasing, with the intent it should get and its best intent before any
threshold:

```json
{ "id": "NLU-048", "title": "A wrong intent costs three misses", "format": "thresholds",
  "rows": [{ "want": "off_map", "intent": "a", "confidence": 0.52, "similarity": 0.9 },
           { "want": "a", "intent": "a", "confidence": 0.47, "similarity": 0.9 },
           { "want": "a", "intent": "a", "confidence": 0.48, "similarity": 0.9 }],
  "minConfidence": 0.55, "minSimilarity": 0.3 }
```

`minConfidence` is tried from 0.20 to 0.70 and `minSimilarity` from 0.30 to 0.70, in steps of 0.05. A row costs 0 when right, 1
when it falls to `off_map`, and 3 when it gets any other wrong intent. The lowest cost wins, then the lowest `minConfidence`,
then the lowest `minSimilarity`.

### Families

| Family | Covers |
| :--- | :--- |
| `SPC` | Formats and validation |
| `COR` | State machine: events in, effects out |
| `NLU` | Values and matching, per language |
| `CMP` | Compiler stages, with recorded LLM answers |
| `ENG` | HTTP and WebSocket contracts |

Run them all, or one:

```bash
go test -run TestConformance ./...
go test -run TestConformance/SPC-011 ./spec/...
go test -run TestConformance/NLU-043 ./nlu/
```

A new case takes the next free number. **A number is never reused**, even when its case is removed.

Retired: `SPC-038`, which said that an accepted offer could run its call again.
