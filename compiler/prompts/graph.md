This is the format of a conversation graph. In a call, a small program follows it and plays its lines, which are recorded before the
call. Where it has no good reply, a live LLM that knows the whole prompt adds a sentence.

```
{
  "entities":  { id: entity },
  "slots":     { id: slot },
  "fields":    { tool: { outcome: { field: slot } } },
  "intents":   { id: intent },
  "flows":     { id: { "steps": [step] } },
  "lines":     { id: { "text": "..." } },
  "handlers":  { ... },
  "completed": { ... }
}
```

`fields`, `handlers` and `completed` can be left out. Ids are lower case with `_`: `book_visit`. The id of a line can have
parts: `book_visit.day.invalid`. Any key that isn't described here is an error.

# How the program runs a call

- It walks the steps of a task from the first. A `collect` is skipped when its slot has a value, so what the caller says early
  ("a cleaning on Friday at two") is never asked again. A `confirm` says a summary and waits for a yes. A `call` runs a tool
  and follows the branch of its outcome.
- When the caller corrects a value, the steps that used it run again by themselves. Never plan for corrections.
- A caller can ask a question in the middle of a task. The program answers and comes back to the open question with its
  `again` line. A task whose tools are all `read` and that has no `confirm` is a lookup: it can interrupt another task, and
  then that one goes on.
- After an answer or a task, the program decides by itself if it offers more help. Never write that offer in another line.
- "Yes", "no", "thank you", "goodbye", "repeat that", "never mind" and "hello" are the program's own intents: `affirm`, `deny`,
  `thanks`, `goodbye`, `repeat`, `stop_task`, `greet` and `inform`. Don't write them. `off_map` is taken too.

# The parts

**Entity**: a type of value. `{ "type": ..., "values": {...}, "minWords": 2 }`.
- A caller can only give these types: `choice`, `weekday`, `time` and `person_name`. The first three need `values`.
- The keys of `values` are exactly the ones that the tools take. A weekday is `monday` to `sunday`, a time is `HH:MM` on the 24
  hour clock, in every language.
- Each value has `say`, how the agent says it aloud: `"14:30": { "say": "two thirty" }`. A choice also has `synonyms`: the other
  words that callers use for it. No synonym may be a word that people use for something else, such as "check" in "let me check".
- `minWords` is only for a `person_name`: 2 when the prompt asks for the full name, or for first and last.

**Slot**: a place for one value. `{ "entity": id, "filledBy": "caller" | "tool" | "context", "keep": "call" | "task", "sensitive": true }`.
- Tasks that need the same value share one slot. Two slots of one entity in the same task need `cues`, the words next to each
  one: `"cues": ["from"]`.
- `filledBy` is `tool` for a value that only a tool gives, and `context` for each value under "context" of the agent.
- `keep` says how long the value is good for. `call`: it is about the caller and stays true whatever they ask for next, such as their
  name, phone number or member number. They say it once, and no task asks for it again. `task`: it is about this one request, such as a
  service, a day, a time or an amount. Write it on every slot, except those filled by `context`.
- `sensitive` is true for names and for what identifies a person.

**Fields**: where the fields of a tool's answer go. A field without an entry goes to the slot with its own name, so that slot must
exist. The items of a list go to slots too: `{ "each": { "day": "offer_day" } }`.

**Intent**: what a caller can want.
- `{ "kind": "flow", "description": "The caller wants to ..." }`, with a flow of the same id. Use every tool in some flow.
- `{ "kind": "answer", "description": "...", "replies": [reply] }`: something that callers say and that gets a reply. A flow can have `replies`
  too, said when it starts.
- **Reply**: `{ "at": [], "not": [], "line": line, "again": line, "live": true, "next": "ask" | "room" | "hold" | "end", "offer": { slot: value },
  "asks": { "line": line, "yes": intent, "no": intent } }`. The first that fits is said, and the last has no `at` and no `not`. `at`: one of these is
  so. `not`: none is. Names: a flow that is open, another intent that was heard in this call, `<tool>.<outcome>`, `slot:<name>` for a known
  value. `again` is for the second time. `live`: the live LLM answers, and `line` is for when it is late. `offer`: a value that the next
  question for that slot is about. `asks`: a yes or no question.
- `clears`: slots that are about somebody else from now on. `drops`: danger, so the task is over: `{ "until": [intent] }`.

**One task for each thing that callers get done.** The program knows a task by what the caller says, and by the values that only
that task collects: "two seats for Sunday" starts the only task that collects seats and a day.
- Never write a task that only repeats the first steps of another one. Asking if one certain table, room or time is free is the
  start of booking it: the task that books it checks it anyway, says if it's free, and goes on. A task of its own would stop
  there, and what the caller says next would be lost.
- A lookup is for what no other task answers, such as what is free first, or what they have booked now. Let it collect only what
  its tool needs.
- The `description` tells the tasks apart by what the caller wants in the end, for every word that people use for it. To postpone,
  delay, push back or bring forward something is to change it, and never to cancel it.

**Steps**, each with an `id` that is unique in its flow:
- `{ "id", "collect": slot, "ask": line, "invalid": line, "partial": line, "again": line }`
  - `invalid` says what is allowed, and asks again. For a name it answers "that's not my name": a short apology, and a request to
    spell it.
  - `partial` is only for an entity with `minWords`: they gave the first name, so ask for the rest.
  - `again` is the question alone, short, for after a detour.
- `{ "id", "confirm": line, "again": line, "handlers": { "no": [branch] } }`
- `{ "id", "call": tool, "with": { parameter: slot }, "on": { outcome: branch }, "handlers": { "no": [branch] } }`, with a branch
  for each outcome that the tool declares. A failure of the tool has a handler of its own, so `error` is never a branch.

**Branch**: `{ "then": ..., "say": line, ... }`
- `next`: go on. `say` only when there is news.
- `finish`: the task is over. `say` tells the result.
- `ask`: `say` explains and asks for a new value, `clear` lists the slots to forget, the one that they will answer first, and
  `again` is only the question. `say` can use a cleared value, `again` can't.
- `offer`: `say` proposes the values that the tool gave, as a yes or no question. `set` says what a yes changes:
  `{ "day": "offer_day" }`. `again` offers them again, shorter, with the values.
- `choose`: for a list. `from` is the field, `say` opens, `option` is one whole sentence for one item, `more` asks if they want
  to hear more, and `set` is as in `offer`.
- `handoff`: pass the call to a person. `end`: hang up.

**Lines**: what the agent says. A line can have `cases`, other lines for a moment: `{ "text": "...", "cases": [{ "at": [], "not": [], "line": line }] }`. `{slot}` puts in a value, and only one that is known there: collected in an earlier step, given by
the outcome of this branch or by every way through an earlier call, or from the context.

The program uses these by name. All of them are required, without values:

| Line | What it does |
| :--- | :--- |
| `common.anything_else` | Asks if there is anything else |
| `common.how_help` | Asks how you can help, in the middle of a call |
| `common.welcome` | Answers a thank you, very short |
| `common.all_right` | Answers an "okay" or a "no" when nobody asked anything: fine, and you are there if they need more. No question |
| `common.stopped` | The caller dropped the task: says that it's fine |
| `common.what_change` | The caller said no to a summary: asks what to change |
| `common.not_understood` | Says that you didn't get that. No question |
| `common.part_missed` | Says that you didn't get the other thing they said |
| `common.give_up` | Says sorry, you can't help with this on this call, and says goodbye |
| `common.one_moment` | Asks for a moment |
| `common.tool_error` | Says that you can't reach the system now. No question |
| `common.still_there` | Asks if they are still there |

`greeting` and `goodbye` come from the agent. Don't write them, but you can name them in a branch.

**Handlers**: only when the prompt asks for something else than this standard:

```
{
  "tool_error": [{ "then": "retry", "say": "common.one_moment" }, { "then": "finish", "say": "common.tool_error" }],
  "no":         [{ "then": "ask", "say": "common.what_change" }],
  "off_map":    [{ "then": "live", "say": "common.not_understood", "next": "room" }, { "then": "live", "say": "common.not_understood", "next": "room" },
                 { "then": "end", "say": "common.give_up" }],
  "silence":    [{ "then": "stay", "say": "common.still_there" }, { "then": "end", "say": "goodbye" }]
}
```

Write only the entries that change. A step can have its own `handlers`, for itself.

**Completed**: only when the prompt says how to close a task or a call, or how often to offer more help. The standard is:

```
{ "say": "common.anything_else",
  "after": { "answer": 0, "task": 50, "silence": 100 },
  "times": 1,
  "on": { "deny": { "then": "end", "say": "goodbye" }, "thanks": { "then": "end", "say": "goodbye" },
          "affirm": { "then": "stay", "say": "common.how_help" } },
  "unasked": { "deny": { "then": "live", "say": "common.all_right" }, "thanks": { "then": "stay", "say": "common.welcome" },
               "affirm": { "then": "live", "say": "common.all_right" } } }
```

`after` is how often the offer in `say` is made, in percent: after an answer, after a task, and when the caller then says nothing.
`times` is the most offers in a call. `on` is what a no, a thank you or a yes does after the offer, and `unasked` when there was none.
