# The `.answr` bundle

One compiled agent. A runtime needs nothing else to hold a conversation, apart from the matching model, which the bundle
names by digest.

## Contents

A ZIP file. The same files in a plain directory are also valid, for development. Both are read with the same checks.

| Path | Needed | What |
| :--- | :--- | :--- |
| `manifest.json` | yes | Format version, digest of every other file, matching model. [Schema](manifest.schema.json) |
| `graph.json` | yes | The state machine. [Schema](answr.schema.json) |
| `nlu/head.safetensors` | yes | The trained intent classifier: weights, example vectors, thresholds. [Format](#the-classifier) |
| `nlu/examples.json` | yes | The phrasings it was trained on, so another model can be trained without an LLM. [Format](#the-phrasings) |
| `live.json` | no | The live LLM and its prompt, for turns the graph can't answer. [Schema](live.schema.json), [format](#the-live-llm) |
| `speech.json` | no | The recognizer and the voice, for calls over audio. [Schema](speech.schema.json), [format](#the-recognizer-and-the-voice) |
| `speech/index.json`, `speech/clips/` | no | The recordings, of one voice. [Schema](recordings.schema.json), [format](#speech-index) |
| `report.json` | later | What was compiled, what stays live, what it cost |

**Today a 0.1 bundle has the four files marked `yes`, and it may have `live.json`, `speech.json` and recordings.** Any other is refused. The rest comes with
the features that need them.

A bundle without `speech.json` is a **text** bundle, and no key says it. A runtime says which it supports: `text` or `speech`.

### The file

The same files always give the same bytes, with any ZIP library:

- `manifest.json` comes first, then the others in byte order of their path.
- No compression, every date 1980-01-01 00:00, no extra fields and no comments. Sizes and CRC are in each file's own header,
  before its data, since some unzippers refuse an uncompressed file without them.

A reader takes a ZIP made by any other tool: in any order, compressed, with dates. It checks, in this order, and the first
failure is the error:

1. There is a `manifest.json`, and it is valid.
2. Every file in `files` is there, and every file there is in `files`. A path with any part that starts with a dot, such as
   `.DS_Store` or `__MACOSX/._graph.json`, is ignored, and so are directory entries. A name twice in a ZIP is an error.
3. No `.json` file is over **4 MiB** once unpacked, `manifest.json` included, no recording is over **4 MiB**, all of them together
   aren't over **256 MiB**, and no other file is over **64 MiB**, whatever size its header says. Reading stops at the limit, before anything is decoded.
4. Every digest is right.
5. `graph.json` is valid. At most **100 problems** are reported. With more, checking stops there and the error says that only
   the first 100 are shown. They are the same ones every time, but another runtime can find others first.
   A problem shows at most the first 80 characters of a name or value of the file, then `…`, in its place too.
6. The intents of `nlu/examples.json` are those of the graph and `off_map`, none missing and none extra.
7. `live.json` and `speech.json` are valid, when they are there.
8. The recordings are those of `speech/index.json`, none missing and none extra. Each has the right name and is a whole file.
   Their voice is the one of `speech.json`.

To change a bundle by hand, unzip it, edit a file, and run `answr retrain` on the directory.

### Rules for the manifest

These three keys, all required:

```json
{
  "answr": "0.1",
  "files": {
    "graph.json": "sha256:0f1c...",
    "nlu/examples.json": "sha256:3f5f...",
    "nlu/head.safetensors": "sha256:9ab2..."
  },
  "nlu": { "model": { "id": "..." } }
}
```

- `answr` is the format version. A runtime refuses a newer one while the format is 0.x, and says so before it checks anything
  else, since a newer bundle may have keys it doesn't know. Versions are compared as two whole numbers: `0.10` is newer than
  `0.2`.
- `files` has every file of the bundle except the manifest: `sha256:` and 64 lower-case hex digits.
- **The digest of a bundle** is the sha256 of its `manifest.json`, as it is in the file. It covers every file.
- The agent's name, language and time zone are in `graph.json` and nowhere else.
- `nlu.model` names the matching model and how sentences are prepared for it. **A runtime refuses to run the classifier on
  any other model**, because its weights only mean something for that one. All seven keys must be equal:

  ```json
  {
    "id": "Qdrant/paraphrase-multilingual-MiniLM-L12-v2-onnx-Q@faf4aa4225822f3bc6376869cb1164e8e3feedd0",
    "digest": "sha256:634d0f66c29dc934c8fa72b8a4fe91dd4d420a22f1d82a241058d4316e659a99",
    "tokenizer": "sha256:fa685fc160bbdbab64058d4fc91b60e62d207e8dc60b9af5c002c5ab946ded00",
    "dimensions": 384,
    "maxTokens": 128,
    "pooling": "mean",
    "cleaning": "words-1"
  }
  ```

  `id` has the exact revision, `digest` is of the ONNX file, and `tokenizer` is the digest of its tokenizer. The cleaning
  `words-1` turns `’` into `'` and capitals into lower case. Every character that is not a Unicode letter, mark or number,
  `_`, `'` or `:` becomes a space, and runs of spaces become one.
- No secrets, and nothing about how a tool is run: that is up to the client.

### The live LLM

`live.json` has what a live LLM needs to answer the turns off the map:

```json
{ "llm": "groq/openai/gpt-oss-20b", "systemPrompt": "You answer the phone for Bright Smile Dental..." }
```

- Both keys are required. `llm` is `call.llm` of the [agent file](agent.md), and `systemPrompt` is its prompt.
- **It never has a key or an address.** Whoever runs the bundle knows how to reach the provider.
- A bundle without the file has only its backup lines.
- **The live LLM hands a request over as soon as it knows the topic**, also without any of its values: the flow asks for them. It
  doesn't ask for them itself, or the flow never starts. It may ask what the prompt wants to know before, such as a safety question. The runtime tells it so, next to `systemPrompt`.

`answr compile` writes this file, and `answr retrain` copies it.

### The recognizer and the voice

`speech.json` has what hears and speaks in a call over audio:

```json
{ "stt": "deepgram/flux-general-en-v1.5", "voice": "elevenlabs/eleven_flash_v2_5/<voice id>" }
```

- Both keys are required. They are `call.stt` and `call.voice` of the [agent file](agent.md). Each can be of Deepgram or ElevenLabs, also one of each.
- **It never has a key or an address**, as `live.json`.
- A bundle without the file is text only.

`answr compile` writes this file when the agent file has both, and `answr retrain` copies it.

### The classifier

`nlu/head.safetensors` is a [safetensors](https://github.com/huggingface/safetensors) file: 8 bytes with the length of the
header (little-endian), a JSON header, then the data. With L intents, D dimensions, W features of words and N
training phrasings:

| Tensor | Type and shape | What |
| :--- | :--- | :--- |
| `coef` | F32 [L, D + W] | Weights |
| `bias` | F32 [L] | |
| `vectors` | F32 [N, D] | The training phrasings |
| `owner` | I32 [N] | The intent of each vector, by position in `intents` |
| `alone` | F32 [A, D] | The [phrasings that only name a task](#the-phrasings). Only when there are any |
| `aloneOwner` | I32 [A] | The task of each one of `alone`, by position in `intents` |

Answr writes the tensors in this order with no gaps, and pads the header with spaces to a multiple of 8, so the same
classifier always has the same bytes. It reads them in any order, as long as there are no gaps or overlaps, because other
safetensors writers choose their own. A header over 1 MB is refused.

In `__metadata__` safetensors allows only strings. All keys but `words` and `vocabulary` are required:

| Key | Value |
| :--- | :--- |
| `format` | `answr-head-1` |
| `intents` | A JSON list, sorted |
| `model` | The same object as `nlu.model`, as JSON |
| `minConfidence` | The lowest probability that counts, such as `0.45` |
| `minSimilarity` | The lowest similarity that counts, such as `0.55` |
| `words` | W, such as `4096`, at most 65536. Without it W is 0 |
| `vocabulary` | JSON: each clean word of the training phrasings, with the positions in `intents` of those that have it. Without it, no reading has a `left` |

The best intent has the highest probability in the softmax of `coef·(v, u) + bias`, where `v` is the vector of the sentence and `u`
the features of its words. It
counts when that probability is at least `minConfidence`, and the closest training phrasing **of that intent** has a dot
product with `v` of at least `minSimilarity`. Otherwise the sentence is `off_map`.

It is also `off_map` when the confidence is under 0.9 and a training phrasing of `off_map` has a dot product with `v` of at least 0.85, and more than any of
the best intent. So the phrasings of `off_map` can be near misses: with "why was my visit canceled" there, "how come my visit
got canceled" asks for no cancellation.

**A sentence that only names a task** is within a dot product of 0.9 of a phrasing of `alone`, and no training phrasing of the best
intent is closer. The matcher gives that task next to its intent. When no task is open, or the last one is over, the task is the intent
of the sentence. While another one is open, the sentence is `off_map` when its intent is a third task or the named one. In all other
cases nothing changes.

**The features of the words** are how the sentence is spelled. The model knows what a sentence is about, and mixes up two intents
that differ in one word. `u` has W numbers, made from the clean sentence:

- Its parts are each word `w` as `w:w`, with a weight of 1; each two words that follow each other as `b:first second`, with 0.7;
  and each 4 characters in a row of `^w$` as `c:....`, with 0.4. A part that is there twice counts once.
- `h` is the FNV-1a hash of 32 bits of the part, in UTF-8. Its weight goes to the position `(h mod 2³¹) mod W`, and is taken away
  there when the highest bit of `h` is 1.
- The result is scaled to a length of 0.8, next to `v`, which has 1.

### The phrasings

`nlu/examples.json` has how callers say each intent. `train` are the ones that the classifier learns. `check` are the test: nothing
reads them but the score at the end, neither the training, nor the thresholds, nor a prompt:

```json
{ "book_visit": { "train": ["book me a cleaning"], "check": ["i need a dentist appointment"] },
  "off_map":    { "train": ["can i talk to a real person please"], "check": ["do you guys do braces"] } }
```

- `train` and `check` are required. `check` may be an empty list, and `train` may not.
- `off_map` is required.
- `alone` is optional, and only for tasks: phrasings that name what the task is for and ask for nothing, such as "appointment".
  The classifier doesn't learn them. With nothing open, one of them starts the task. While another task is open, a sentence
  that only names one never switches to it. "Appointment", while they cancel theirs, is about the one they cancel.
- No two phrasings in the file are the same after cleaning.
- The file says which phrasings are for `check`, so training again gives the same classifier in any language, with no shared
  random numbers.

The two thresholds come from cross-validation on `train`: of the phrasings of an intent, counted from 0, the one at position n is
left out of round `n mod 5`. In each round a classifier learns the other phrasings and gives the best intent of those left
out. All of these are the rows that [set the thresholds](README.md#matching-cases). An intent with one phrasing is always learned,
and gives no row.

Until 2026-12-25 `check` set the thresholds. Files from before still load, and training from one gives other thresholds.

### Speech index

A clip is found by what it says: `sha256(voice + "\n" + text)`, with every value filled in. So the runtime first writes
the sentence and then looks for a recording. If there is none, that sentence is spoken live, in the same voice.
Unchanged sentences keep their clip between compiles.

- **A sentence here is the whole text of a `say`**, so that a line never changes from a recording to the live voice halfway. A
  line with a value that can be anything, such as a name, is always spoken live.
- `voice` is the `call.voice` of the agent file, whole. The name is the hash in hex.
- `speech/index.json` says what each clip has:

  ```json
  { "voice": "deepgram/aura-2-thalia-en", "clips": { "<name>": "Thanks for calling. Have a great day!" } }
  ```

- `speech/clips/<name>.wav` is a WAV file with G.711 µ-law, mono, at 24,000 samples per second: a header of 58 bytes, with
  the chunks `fmt ` (18 bytes), `fact` and `data` in that order, and then an even number of samples. No other WAV file is taken.
- `answr compile --paid` records, and `answr retrain` keeps what is there. A bundle without recordings speaks live.

## Concepts

| Concept | Meaning | In Rasa |
| :--- | :--- | :--- |
| **Intent** | What a sentence is for. `flow` starts a task, `answer` is a fact, `control` steers (yes, no, repeat, goodbye) | intent |
| **`off_map`** | Reserved: nothing here fits. Trained with its own examples | fallback |
| **Entity** | A type of value and how to hear and say it: weekday, time, choice, name | entity |
| **Slot** | A named place for a value. Two slots can share an entity: `from` and `to` | slot |
| **Tool** | Something outside, with parameters, an effect and a closed list of outcomes | custom action |
| **Flow** | The ordered steps of a task: `collect`, `confirm`, `call` | flow |
| **Branch** | What happens on each outcome: `next`, `finish`, `ask`, `offer`, `choose`, `handoff`, `end` | `next` with `if` |
| **Handler** | What happens when a turn leaves the plan: `tool_error`, `no`, `off_map`, `silence` | conversation repair pattern |
| **Completed** | What the agent does when a task is over and nothing else is open | `pattern_completed` |
| **Line** | Something the agent says, with several wordings and how usual each one is | response |
| **Policy** | How much the wording varies: see [Wordings](#wordings) | |

Rasa's CALM flows are the closest relative, and `collect` is theirs. The differences: branches are tool outcomes and
not expressions, so the compiler can prove that each one has a reply; and corrections are part of the semantics below.

**An intent's `confidence` is applied by whoever reads the sentence**, before the state machine: an intent the matcher is
less sure of becomes `off_map`. The state machine never looks at how sure a reading is.

**A sentence is read with the call around it.** At a `confirm` or an `offer`, a sentence that only asks for the active flow
is an `affirm`: "cancel it, please". So is one that only says that a value suits: "Friday works". A sentence that asks to
change what was just said is a `deny`, not another flow: "can we change it to Thursday?". A yes followed by a goodbye is
both. Each of these is the whole sentence, besides words like "okay" and "please".

More follow from the open question:

- A question is no `affirm` at a `confirm` or an `offer` when it doesn't open with a yes, or when all that comes behind the yes
  is whether it's right: "is that right?", "yes, is that right?". "Yes, and where are you?" and "yes, can you book it?" are.
  In English the order of the words is enough, since speech to text can leave out the mark: "is that right" is a question, and
  "that is right" a yes. In Spanish "está bien" is both, so without its mark it is a yes.
- **With no question open, each part of a sentence is matched by itself.** It is cut where a sentence ends, and at "and" or "but". Every
  request found is in the reading, and a part of two words or more that fits nothing is `off_map`, so that nothing the caller said gets
  lost. The whole is kept when it has as many requests, since a part can lose what "it" is, when a cut changes a value, and when a part is
  a yes, a no or a goodbye. While a question is open, the parts count only when
  the whole is a request, and they add something to it: "where are you, and is there parking?" But "yes, but I need a different day" is
  one answer.
- **`left` has the caller's words that the intents and values don't explain**: "and you take Cigna". It is `off_map` for that part.
  A `live` handler gets the entire sentence. Without one, the rest of the reading counts.
  - A word is explained when it is in a phrasing of an intent of the reading, is part of a value, or says nothing: "please", "the".
    Two that aren't are enough, and one about when: "after", or "morning" without a time. `left` goes from the first to the last.
    A goodbye and an answer explain their own words about when: "see you later". A task never does.
  - What the graph acts on then has to be surer. Next to `left`, a task or an answer needs a confidence of 0.7, or 0.5 when no
    task is open, and a "yeah" to "anything else?" isn't an `affirm`.
  - Next to other intents or to a value, `left` takes the place of `off_map`.
  - `remark` says that nobody has to answer `left`. It is only for what surely asks, needs and limits nothing: since when it
    hurts, "my tooth has been hurting since yesterday", or a part of the day next to a day, "Friday afternoon", since the time is
    asked next. Anything else about the caller or somebody else isn't one: "Tuesday at ten, my husband uses a wheelchair". The
    live model hears a remark all the same. When it can't answer, nothing is said about it.
- **A value is only what the caller settled on.** A limit, a choice and a day they turn down are in `left`, with no value:
  "after two", "three thirty or later", "Monday or Thursday", "any day but Friday". "Monday, no, Tuesday" is Tuesday.
- **Naming a service isn't a request.** "Whitening", "I'm interested in whitening" and "I have some questions about whitening first"
  give the service and start nothing. With a day or a time, or after a yes to "anything else?", they do: "a whitening on Thursday".
- **A question that names no service is about the one they were talking about**: that of the open task, or of what the caller said
  just before. After "how much is a whitening?", "how long does it take?" is about whitening, when there is an answer for that.
- **What follows the caller's name is what they call about**: "hi, my name is Maria Lopez, my crown came off".
- **A clear yes counts when the rest isn't understood**: "Yes, please. And what time do they come?" is an `affirm` next to
  `off_map`. The yes is a firm one, not only "okay", it is over before the rest starts, and the rest only asks. With a
  condition, a doubt, a wish, a price or a "no" in it there is no yes: "yes, as long as it doesn't hurt", "yes, and could it be with Dr.
  Lee?". Nor with something that isn't a question: "yes. My husband still has to agree". The question is then asked again.
  Nor when the rest is about what they agree to: which one it is or whose, or a day, a time or a person other than the one that
  was read back. "Yes, please. Is mine the one on Friday?", "yes. Can my sister take it?"
- A yes with the verb of the question is a yes, in every form that the language gives it: "yes, cancel it", or "sí, cancélela"
  and "cancélala, por favor", at "¿Cancelo la cita?". A question or a no with that verb never is: "¿sí la cancela?", "sí, pero
  no la cancele todavía". In Spanish, a verb for booking agrees to nothing at a cancel: "sí, resérvela".
- "Change it" is never an `affirm`, with a yes in front either. "Move it" is one at a `confirm` to move something.
- "Okay, see you then" is no `affirm` when the open flow settles no day or time, as at a cancel: the caller is coming.
- "Okay, thanks" is no `affirm` there either, since it can be only a thank-you. "Okay" and "yes, thanks" are.
- "Great, see you Thursday" gives Thursday, when the flow has another day. It is no `goodbye`.
- A bare number is a time at a `confirm` of a flow that collects one, when nothing else is said: "no, eleven".
- Three or four digits are a time when the clock has it and we asked for one, since speech to text can leave out the colon:
  "930", "0930", "1600". After "at", or "a las", they are one anywhere. An amount, a year or a piece of a longer number isn't.
- "The same day at four" gives the day that the flow has, or else the one that a tool gave.
- A whole answer to "what's your name?" that reads as a name is one, whatever the matcher hears: "Linda Park".
- A no with more after it, at `completed`, is read without the no: "no, cancel it" is a cancellation. When that is nothing
  the matcher knows, it is `off_map`, since "no, that's the wrong day" doesn't end the call. "No, that's all" is a `deny`.
- A goodbye with a thank-you in front is a `goodbye`, when no yes is asked for: "thanks, bye".
- "No, that's all, thanks" in reply to a question of a flow is a `goodbye`.
- A question about openings with a time the lookup can't use, "are you free Tuesday at two?", is about that time: an `inform`
  for the active flow, or else a request for the flow that asks for it soonest.
- **A lookup that is a part of the open task isn't started.** When that task collects all its slots and makes all its calls, with the
  same `with`, the runtime reads the request as an `inform`. "Actually, is three open?" at "shall I book it?" checks three and reads it
  back. Without a value that the lookup collects it is a question, and runs as any lookup does: "and when is mine?" at "shall I
  cancel it?" gets its answer, and then the open question again. So does one in a task with a `write` that no `confirm`
  comes before, since a question must not send it. It says nothing about a no before it.
- "Make it ten thirty" is no `deny` when ten thirty is what was offered, or what the flow already has. It only gives the
  value. At an `offer`, so does "make it Thursday".

**The `values` of a reading are the ones the caller gives.** A value that is only part of a question isn't one of them, and
no key says so: "yes, and how much is a whitening?" has no `service`. In doubt a value stays.

- A piece of a sentence drops its value when the matcher hears an `answer` and the piece has the form of a question about
  something, such as "how much", "do you close" or "are you open". Each language has its list. A piece with a thing in it, such
  as a service, drops it only for a price, a duration or the like: "what's the soonest I could get a cleaning?" is a cleaning.
  "Do you have anything on Friday?" and "is Monday at nine open?" ask for the value, so they give it.
- One or two words behind such a question and a joining word, "and", "but" or "or", belong to it: "how much is a checkup, and a
  cleaning?" and "are you open Friday, or Monday?" give nothing. Without the joining word they are a request: "how much is a
  checkup, a cleaning please" is a cleaning. So is saying that a value suits, as in "do you open on Monday, and Friday works".
- The value of any other piece stays: "how much is a whitening, I'll take a cleaning" is a cleaning.
- A piece that chooses and points back takes the thing, such as a service, of the last question with one: "how much is a
  cleaning? I'd like to book one for Friday" is a cleaning on Friday. It never takes a day or a time. It takes nothing when it
  names its own, or when the question has two: "a cleaning or a whitening? I'll take one".
- When it isn't clear that a piece chooses, the thing stays if the open flow has none yet: "how much is a cleaning? Fine, sign
  me up". It never replaces one that way, and it doesn't stay when the caller refuses, stops or says goodbye.
- "Never mind" next to a question is about the question: no `stop_task`.
- A sentence with more than 8 pieces is matched as a whole, and nothing of this section applies to it.

**A new value next to a question is a `deny`** at a `confirm`, after "what would you like to change?" and at an `offer`:
"Friday. Where do I park?" changes the day. It isn't one when:

- The caller only asks about the value: "a whitening, how much is it?", "my wife had a whitening. How much is it?". A request to
  change, or a choice after the question, does replace what is open: "make it a whitening, how much is it?".
- A yes stands. It doesn't when more follows a question about a new value: "yes, and how much is a whitening? Let's do that" is
  a `deny` with whitening.
- At an `offer`, another value repeats what is offered.

### Entities

`choice`, `boolean`, `integer`, `number`, `digits`, `date`, `weekday`, `time`, `phone`, `email`, `person_name`, `text`.

- Values are canonical: `09:30`, `2026-12-24`, `+15551234567`.
- **Canonical values are the same in every language.** A weekday is `monday` to `sunday`, a time is `HH:MM` on the 24-hour
  clock, and a choice is its key in `values`. "El lunes a las nueve" is `monday` and `09:00`, for the graph and for the
  tools. Only what the agent hears and says changes with the language.
- A `person_name` is as it is written, each word with a capital except particles: "María del Carmen López".
- A day further than a week away is `invalid`, also when the caller names its weekday: "Monday the fourth", "Monday next
  month", "a Tuesday in February". It is never the same day of this week.
- An entity with `values` is **closed**, so every sentence that uses it can be recorded. Any other is **open**, and the
  sentence that contains it is spoken live.
- When a flow has two slots of one entity, a value goes to the slot whose `cues` are next to it ("**from** Boston"). Whoever
  reads the sentence applies the cues: a cue names the slot, in the reading, of what is heard between it and the next cue.
  Without a cue, the value goes to the slot that was just asked, then to the first empty one. Otherwise it is ignored. Of
  two values for one slot, the last wins.

### How long a value is kept

Some things are said once and hold for the whole call, such as the caller's name. Others are about one task, such as a day.
`keep` says which, for each slot that the caller fills:

```json
"name": { "entity": "person_name", "keep": "call" },
"day":  { "entity": "weekday", "keep": "task" }
```

| `keep` | The value lives until |
| :--- | :--- |
| `call` | The call ends. Every task starts with it |
| `task` | The task ends, or another one replaces it |
| none | The end of the call for an open entity, and of the task for a closed one, as [here](#leaving-a-flow). It is only taken in a flow that collects it |

- **It is taken whenever the caller says it**, also before any task or next to a question: "hi, this is Mia Baker", and then
  "I want to book a cleaning", doesn't ask for the name. A sentence with only such a value goes back to the open question.
  With two such slots of one entity and no cue, nobody knows whose value it is, so it is left out. A cue counts here too, right
  before a name: "this is Mia Baker" is the caller, and "I'm calling for Owen Clarke" isn't. After "what's the name for the
  visit?", "my name is Mia Baker" answers that question.
- **The newest one counts**, for this task and the next ones. "No, it's Mia Barker" corrects it for the whole call.
- **`clear` is about one task.** After "I can't find that name", this task asks for another one. The next one starts with the
  last name that the caller gave.
- **What is for somebody else stays in its task.** After "one for my husband", that task asks for a name and keeps it for
  itself. The next one has the caller's own again. It is the same for a request that waited with another name.
- **A flow set aside** keeps what it had, and a lookup can only fill what is empty there, as for any value.
- **It doesn't change what is confirmed.** A step is done with the values it was done with, so a `confirm` is asked for each
  task. It only reads back a value that its line has.
- `context` slots always hold for the whole call, so they have no `keep`. Nothing the caller says changes one. What waits for one answer, such as an offer or the
  first half of a name, isn't a slot: it goes with its question.

In Dialogflow CX every parameter goes to the session and fills the forms of all pages, unless its scope is the flow. In Rasa a
slot is reset when its flow ends, unless the flow lists it in `persisted_slots`. Here it is one word on the slot, so all flows
agree on it.

### Replies for a moment

What fits as a reply depends on what happened before. "Have a great day!" is wrong for somebody on the way to an emergency room.
So an intent can have `replies` in place of a `line`, and the first one that fits is said:

```json
"has_questions": { "kind": "answer", "description": "Wants to know more before they decide",
  "replies": [{ "line": "go_ahead", "next": "hold" }] },
"broken_tooth": { "kind": "answer", "description": "Has a tooth that broke, and no emergency",
  "replies": [
    { "at": ["book_visit"], "line": "broken_tooth.booking", "offer": { "service": "checkup" } },
    { "line": "broken_tooth", "offer": { "service": "checkup" },
      "asks": { "line": "broken_tooth.book", "yes": "book_visit" } }] }
```

- **`at` fits when one of its names is so, and `not` when none is.** The last reply has neither, so there is always one, except for a
  flow, which can start without a word. A reply whose line uses a slot with no value doesn't fit. Nothing compares a value: a moment is only what is known or has happened.

  | Name | It is so when |
  | :--- | :--- |
  | A flow | It is open, also when a lookup set it aside |
  | Another intent | The caller said it in this call, this sentence included |
  | `<tool>.<outcome>` | The tool answered that in this call |
  | `slot:<name>` | The slot has a value now |
- `again` is said in place of `line` from the second time on.
- `live: true` gives the entire sentence to the live model, which decides the answer. `line` is said when it fails.
- **`next` says who has the word after it**, while a flow is open:

  | `next` | What follows |
  | :--- | :--- |
  | `ask` | The open question |
  | `room` | Nothing: the caller speaks. Only a `confirm` or an `offer` comes back, once, and a question that nobody heard yet |
  | `hold` | Nothing, and the task waits with all it knows |
  | `end` | The call ends |

  Without `next` it is `ask` when the sentence did something for the task, such as a value or a yes, and else `room`. With more
  than one reply, the first of `end`, `hold`, `ask` and `room` counts.
- **After `room`, the question comes back** when the caller says something for the task, only an "okay" or a "thanks", or nothing at all. A yes to a
  `confirm` or an `offer` counts only right after its own question, so a later "okay" asks it again and writes nothing.
- **After `hold`**, an "okay" or a silence gets the `back` line of the flow, once in the call: "Would you like me to find you a time now?". A yes to
  it goes on with the task. A no is read as the intent in its `no`, such as `stop_task`. Without `no` the task stays on hold, and the reply
  that put it there is said again, for the no and for each "thanks" after it. A yes or an "okay" after that no asks the open question, and
  so does "book it". Without a `back`, the open question comes back at once. A value for the task, or a yes, ends the hold.
- `offer` has a value that fits this caller. The next question for that slot is then about it, when a case of its line names this
  intent: "Would you like to book a checkup?". A yes takes the value, and a no asks the question as usual. It holds for the call.
  With an `asks` in the same reply, a yes that starts a flow takes the value along.
- `asks` is a yes or no question in place of the open one. A yes and a no are read as the intents in `yes` and `no`. When `yes` is
  a flow, the question is left out while a task is open. A branch with `then: finish` can
  have one too, as after a lookup. It agrees to nothing: no `write` follows without its own `confirm`.
- **With `again`, that question stays open until a yes or a no**, or until the intent that its `yes` or `no` names, like the question of a step.
  A silence doesn't close it, and an offer in the same reply or in a later one doesn't take its place. When it is asked by another reply,
  what waits for it still does, and so does a request said over it. A `stop_task` drops what waits, except what the same sentence asks for. When the caller asks for
  something else with a no over the question, a write without a `confirm` is dropped too. During a call of a task, the question comes before the next step, unless the
  caller says something else before the result. After anything else, the agent asks it once
  more, with the line in `again`, also while a task is open. A request or a value waits for the answer, and then goes on, also one of the same sentence as the
  intent that asks. An answer that `drops` the requests drops those too, and a
  `stop_task` drops them with the question. When `yes` is a flow, the question is only an offer: a
  request or a value goes on without its answer, and closes it.
- **Without `again`, it is asked once in the call**, and closes with the next sentence that has an answer of its own.
- Only `goodbye` and `thanks` have replies among the control intents. Those of a flow are said when it starts, unless
  the reply already has something. Only an `answer` can be live.
- An intent with a `line` works as before: the open question follows.

**Every other line can have `cases`**, such as the question of a step, the `say` of an outcome or the `goodbye`:

```json
"book_visit.name": { "text": "What's your full name?", "cases": [{ "at": ["for_other"], "line": "book_visit.name.other" }] }
```

- For a question, the `ask`, `again` or `confirm` of a step, `at` and `not` only see what the caller said last and what a tool answered
  since. An intent that offered a value for the slot, or emptied it, counts until the slot has a value. Elsewhere they see the whole
  call. A slot is always about now, so what a task knew is gone when it is over, except what is [kept for the call](#how-long-a-value-is-kept).
- The cases of a `confirm` say at least the slots of its `text`, since a yes is to what was said. One can add a name, as in "a cleaning for
  Theo Diaz". When any of these values changes, it is asked again.
- A voice that has only recordings leaves out the cases that weren't recorded, as it does with wordings. A line with a name never is, so
  give the line itself a text without it.
- A case names a line without cases.

**An intent can also change what is known:**

- `clears` empties slots, the first time it is heard in a task, or before one: after "it's for my son", the name of the caller isn't the one of the visit.
  What the same sentence gives stays. "It's for my son" once more in the same task keeps the son's name, and in the next task it
  asks who it is for.
- `from`, on a slot, takes the value of another slot when nobody gave it one: the `name` of a visit from the `caller`. An intent
  that clears the slot ends that, for the call. A name that could be for either of the two, before any task, is the other slot's.
- `drops` is for danger. The open task and those that wait are over, and nothing is asked. Until one of the intents in `until` is
  heard, a request for a flow starts nothing and gets the `again` of the reply. Without `until`, that is for the whole call.
- A `live` branch of a handler can have `next: "room"`, and then no question follows the words of the live model.

### Handlers

A conversation stays smooth when it recovers well. Every graph has one table of handlers for the whole agent, and a step
overrides an entry only when it needs something else. The closest one wins.

```json
"handlers": {
  "tool_error": [{ "then": "retry", "say": "common.one_moment" }, { "then": "finish", "say": "common.tool_error" }],
  "no":         [{ "then": "ask", "say": "common.what_change" }],
  "off_map":    [{ "then": "live", "say": "common.not_understood" }, { "then": "live", "say": "common.not_understood" },
                 { "then": "end", "say": "common.give_up" }],
  "silence":    [{ "then": "stay", "say": "common.still_there" }, { "then": "end", "say": "goodbye" }]
}
```

- Each entry is a list: the first time, the second time, and so on. The last one repeats, except a `retry`: `[retry]` sends a
  call twice and then finishes, or a tool that is down would be called for ever.
- Each handler has one count for the whole call, whatever the flow. It starts over when:

  | Count | Starts over when |
  | :--- | :--- |
  | `off_map` | A sentence, or the rest of one, takes a row from 3 to 14 of [the table below](#the-order-of-one-turn), or the live model gives a `text` or hands back something that works |
  | `tool_error` | A tool gives an outcome of its own, with all its fields and only values that they can have |
  | `no` | A value changes, a yes is taken, or a flow starts, ends or is dropped |
  | `silence` | The caller says something |
- Handlers use the same branches as outcomes, plus `retry` (the same call, with the same id), `stay` (say something and keep
  waiting) and `live` (the live model takes the turn).
- **At a `confirm` or an `offer`, `stay` says its line and then asks the question again**, on a no too. A yes counts only after
  that, so it is never to another line.
- **A `live` branch names its backup line in `say`.** When the live model fails, times out or isn't configured, that line
  plays and the open question is asked again. While the live model works, the line isn't said.
- **A handler never loses the task.** Slots stay filled, and the flow goes on from where it was, unless the branch clears a
  slot, finishes or ends.
- `no` is a no to a `confirm`, an `offer` or a `choose`, or to a `write` that hasn't gone out yet.
- **A `no` that asks what to change needs a way out**, or a caller with nothing to change hears it for ever. Its list has one: ask
  what to change, then ask if they still want it, then `finish`. A yes to either question asks the `confirm` again, and never
  sends the `write`. It is for the `no` of a `confirm`: a `write` without one has nothing to ask again.
- The four entries are required, so nothing is left for a runtime to invent. The compiler takes them from the prompt, and
  from a standard set where the prompt says nothing.

**`off_map`** uses the list of the step that asked the open question, else the graph's. **The rest** is what else the sentence
has: other flows, answers, and values that aren't `invalid`. A `live` handler gets the entire sentence, and the rest is taken only when the
live model fails or hands it back. Any other handler says its line first, and then the rest is taken. Only a clear yes comes before it, and nothing follows `end` or `handoff`. With an `affirm` next to another flow there, nothing is left: we can't tell
which of the two they meant. Then the open question comes back:

| `then` | On a sentence off the map |
| :--- | :--- |
| `live` | `ask_live` with the entire sentence. Nothing of it is said, taken or looked up first, so [the reply has one author](#the-order-of-one-turn) |
| `stay` | The line. The question stays open. It is asked again only at a `confirm` or an `offer`. With no `say`, the open question |
| `ask` | As in a branch: the line, the `clear`. With no flow, as `stay` |
| `finish` | The line. With a flow, a failed finish. With none, the open question |
| `handoff`, `end` | As in a branch |

**A question about what we just answered isn't a sentence off the map.** "But do you take Delta Dental specifically?", after the
line about insurance, needs more than that line. Its reading has the `answer` intent next to `off_map`, and no other intent
but `inform`, `thanks` or `greet`:

- When every `answer` in it was in the last reply, or in the sentence that the live model has just answered, and the handler
  has a `live`, it goes to the live model. It doesn't count as a time for the handler.
- **When the live model fails, the caller hears the line of the answer**, and no other. So they do when the handler has no
  `live`, with `unheard`, and while a call or the live model is pending.

**`silence`** does the same as `off_map` for a sentence with no rest, and never asks the live model. `completed` can
[offer more help](#when-a-task-is-over) first. It can't come while a tool or
the live model is asked: that is an error.

**`tool_error`** uses the list of the step that called, else the graph's. It covers a tool that failed or that the client doesn't offer (`error`), an
outcome the tool doesn't declare, and a declared field that is missing, `null`, of the wrong type or outside its `enum`. A `call` whose value
isn't known never goes out, and is an error too. So is an `offer` when a value of its `set` isn't known.

| `then` | On a tool error |
| :--- | :--- |
| `retry` | The line, and the same call: same id, and the arguments it first had. Sentences go on waiting |
| `ask` | As in a branch. With no `say` and nothing to `clear`, as `finish` |
| `stay`, `live` | The line, then wait for a change. With no `say`, as `finish`. `live` doesn't ask the live model: it can't know that the tool failed |
| `finish` | The line, then a failed finish |
| `handoff`, `end` | As in a branch |

- **When `retry` can't be**, the next entry that isn't `retry` is used, or `finish` with no line. That is when the call never
  went out, when the list is used up, and for a `write` when the caller said `deny`, `stop_task` or another value for this
  flow while it was pending. A value that went to a request that waits is no objection.
- **A failed finish** ends the flow and goes back to the one set aside, or ends as in `completed`. It only passes on values of
  open entities, such as a name. A lookup that failed gives nothing to the flow it interrupted.

This is how Dialogflow CX event handlers and Rasa's conversation repair work, reduced to one table.

### When a task is over

When a task is over and nothing else is open, the agent offers more help with the line in `say`. `on` has what a reply that is only a no, a
thank-you or a yes does then:

```json
"completed": {
  "say": "common.anything_else",
  "on": {
    "deny":   { "then": "end",  "say": "goodbye" },
    "thanks": { "then": "end",  "say": "goodbye" },
    "affirm": { "then": "stay", "say": "common.how_help" }
  }
}
```

- `say` and the three replies are required, so nothing is left for a runtime to invent. Each reply is a branch whose `then`
  is `stay`, `end` or `handoff`.
- **A reply with a value that the task before it didn't have isn't only a no**, a thank-you or a yes: after a visit on Tuesday,
  "no, Friday at ten thirty" takes the `off_map` handler, so the live model can offer to move it, and the call stays open.
- Anything else the caller says, such as a question or a new request, is handled as at any other moment. So is `goodbye`,
  which always ends the call.
- **The agent's author decides, in the prompt.** The compiler fills the table in from there, and with the values above where
  the prompt says nothing. The runtime only follows it, and ends a call by itself only on a `goodbye`.
- As in the agent's `handlers`, its lines can only use `context` slots.

An agent that offers more help after every reply sounds as if it wants to hang up. Three optional keys say how often the offer
in `say` is made, and what a reply does when it wasn't:

```json
"completed": {
  "say": "common.anything_else",
  "after": { "answer": 0, "task": 50, "silence": 100 },
  "times": 1,
  "on": { ... },
  "unasked": {
    "deny":   { "then": "live", "say": "common.all_right" },
    "thanks": { "then": "stay", "say": "common.welcome" },
    "affirm": { "then": "live", "say": "common.all_right" }
  }
}
```

- **`after`** is how often, in percent: after an `answer` or a lookup, after any other flow is over, and when the caller then says
  nothing. The seed decides, so calls differ. With a `policy.variety` of 0 nothing is drawn: the offer is made from 50 up.
  Without `after`, it is made each time, and never on a silence.
- **`times`** is the most offers in a call. Without it, any number.
- **Without the offer, the last line of the reply is said in one of its [`closing` wordings](#wordings)**, if it has any. When
  the reply would have no words at all, a flow that is over makes the offer anyway, and anything else says the line of
  `unasked.affirm`.
- **On a silence**, the offer takes the place of the `silence` handler, once something was answered or done, with no flow open, no request that waits and no question of the live model.
  It isn't made after words of the live model, which may have asked something, nor when the last reply had it. Then the handler
  runs as always.
- **`unasked`** is `on` for a reply that had no offer and no `common.how_help`, which asks the same. Its `then` can also be `live`: the live model knows what the "yes" or the "no"
  was about, and `say`, which is required, is the line when it can't answer. This doesn't count as a time for the `off_map` handler.
  "No, thanks" is always in `on`: it ends the matter, asked or not. Without `unasked`, `on` is for both.

### Offering choices

When a tool returns a list, `choose` reads the options out:

```json
"fields": { "openings": { "each": { "day": "offer_day", "time": "offer_time" } } }
```

Where a slot is named, `{ "slot": "offer_day", "enum": ["monday", "friday"] }` also says which values the tool can answer.
Any other makes the answer an error, and is never said. `compile` takes them from the `enum` in the agent file.

```json
{ "then": "choose", "from": "openings", "say": "openings.intro", "option": "openings.option", "more": "openings.more",
  "set": { "day": "offer_day", "time": "offer_time" } }
```

"I have a few openings. Tuesday at ten. Friday at two. Would you like to hear more?" Each option is a **whole sentence**, so
it can be recorded: joined whole sentences sound natural, and joins inside a sentence mostly don't. The caller can answer with a
position ("the first one") or with any value that fits a single option ("Friday"). A no goes to the `no` handler.

### Wordings

A line has a `text`, and can have other `ways` to say it, each with a `weight`: how usual it is.

- **Which wording is said**: of the `text` and the `ways`, those that were said the fewest times in this call, and among those one
  that is drawn with the seed, by `weight`. So two calls don't sound the same, and one call doesn't repeat itself. The `text`
  has the weight of the way with the same words, else the highest one of its line.
- **A wording with a recording goes first.** A host can tell the runtime which texts are recorded. When any of those that could be
  drawn is, the others are left out, since a voice would start them later. With no such host, all are alike.
- `repeat` says the last reply word for word, and so does a reply that is said again because it was `unheard`.
- **A wording that uses other slots than the `text` is never said**, or a yes could agree to a value that nobody heard.
- With a `policy.variety` of 0, a line is always said as its `text`. Any other value does the above.
- **`closing` has the wordings for the end of a reply**, when nothing is open and [no offer follows](#when-a-task-is-over). They
  take the place of `text` and `ways` there. They are drawn in the same way. When none of them is recorded and the line as it was
  drawn is, it stays. They make no offer of more help: only `completed` does.
- **How the seed draws**, from 0 up to `n`: the 32 bit FNV-1a of `<seed>/<number of the sentence>/<what>`, modulo `n`. For an offer,
  `what` is `offer` and `n` is 100. For a wording, they are the id of the line and the sum of the weights.

### Lines the runtime uses by name

`greeting`, `goodbye`, `common.how_help`, `common.stopped` and `common.welcome`. Every graph has them. `common.part_missed`
is optional.

## How it runs

The runtime is a pure function. It does no I/O, reads no clock and rolls no dice: the time and the random seed are inputs.

```
step(graph, state, event) -> (state, effects)
```

| Event | |
| :--- | :--- |
| `start` | Session begins. Context values, date, seed |
| `heard` | A sentence and its reading: intents with confidence, values, whether it is complete. `unheard` when the last reply never reached the caller |
| `tool_result` | Outcome and fields for a call id |
| `live_done` | The live model answered with a `text`, hands the turn back with a topic and values, or both. `asks` says that its `text` asks something. Or only `failed`: it couldn't answer |
| `interrupted` | How much of the last reply was really played |
| `silence` | Nobody has spoken for a while. Over audio, 10 seconds after the caller heard the last word of the agent. A typed call has no such timer |

| Effect | |
| :--- | :--- |
| `say` | Line, values, final text. The words of the live model have no line |
| `call` | Tool, arguments, call id |
| `ask_live` | The sentence and the flow. `said`: what this turn already said. `asks`: what the program says right after the words of the live model; without it the caller speaks next. The host answers each one with one `live_done`, in order |
| `handoff`, `end` | For the host to carry out |

State is plain JSON, so a session can be saved, moved or replayed. The exact JSON of each event and effect is in the Go types
of [`wire.go`](wire.go).

### Walking a flow

1. Go through the steps from the top. Stop at the first one that needs the caller or a tool.
2. `collect` is skipped when its slot has a value.
3. `confirm` and `call` remember the values they used. They are skipped while those values are the same, and **run again
   when one is no longer the same**, whoever changed it. So a correction at any point needs no extra steps. What the call's
   own outcome and accepted offer set doesn't count as a change: after a yes to an `offer` or a `choose`, the `call` is done
   with the values after its `set`. **The exception is a `write` call, when that `set` names a slot in the call's `with`**:
   it was refused, so after the yes it goes out again with the new values, as a new call with a new id. An accepted offer
   repeats no earlier step either: each `confirm` and `call` before it that was done stays done, with the values after `set`.
   **One yes sends one `write`.** When a write was refused and the caller doesn't accept its offer, the `confirm` before it
   is asked again before another write goes out, even with the same values.
4. An `answer` can interrupt a flow. So can another flow whose tools, if it has any, are all `read`, and that has no
   `confirm`. Afterwards the interrupted flow repeats its question (`again`).
5. While a call is pending, new sentences wait, and run in order after its result.
   - `goodbye` is taken at once, and so is `stop_task` when the call is a `read`. Both discard the sentences that wait, and
     `goodbye` also [the requests](#requests-that-wait). A late result is then ignored.
   - A `write` that was sent can't be taken back, so `stop_task` waits for its result. If the flow is over then, the result
     is the answer and the stop is dropped. If not, the flow is dropped before another call goes out.
   - `affirm`, `deny`, `thanks`, `repeat` and `greet` are taken out of a sentence that waits: they can't be a reply to a
     question the caller hasn't heard. Nor can a value in it accept an offer. If nothing else is left, the sentence isn't
     kept. A `deny` still counts against the next `write`, as below.
   - **Nothing is asked and no call goes out while a sentence waits.** When the walk reaches a step, the sentences that wait run
     first, and then it walks again: "no, make it Monday", said while Friday is being checked, never books Friday. The open
     question and `completed.say` wait too, and so does an `invalid` or `partial` line. The question is asked after the last
     sentence, unless one of them led to another question or a call. The lines of a branch are said at once, since they have the
     news. Only the call of a lookup
     doesn't wait: once it has its values it goes out, so what was said after it can't take its place.
   - A request for another flow that isn't a lookup waits for the task: see [Requests that wait](#requests-that-wait).
   - A sentence said while a flow was active can be handled after that flow finished or failed. Its values are compared with
     those the flow had. Only those that the flow collects count, an `invalid` one is new, and a `partial` one isn't:

     | The sentence | After a lookup | After any other flow |
     | :--- | :--- | :--- |
     | The flow, with no value or the same ones | Dropped | Dropped |
     | The flow, with a new value: "and one on Monday" | Runs again with it | Starts again, with its `confirm`. Without a `confirm` before its `write` it is dropped, since nobody agreed to a second one |
     | Only a new value: "make it Monday" | Runs again with it, also before the flow set aside goes on, whose day doesn't move | The `off_map` handler, also with an `answer` next to it |
     | Only the same values | Dropped | Dropped |
     | No value that the flow collects | As any other | As any other |

     What is dropped is the flow and its values, and not an `answer`. Once a sentence has started the flow again, those after
     it are for the new run. This isn't about a request that waits, nor about the values that went with it.
   - **With `unheard`, a sentence is taken in the same way when no call is pending**, since it can't answer a question that
     nobody heard either. What differs:
     - The open question comes back in full, not as its `again`, also when a lookup comes first. The question of a task that is
       set aside does too. Only one that said a value that was cleared since comes back as its `again`.
     - When nothing else is left of it, the last reply is said again, with its question in full.
     - A request that was just carried out, with the same values, isn't carried out again: its result is said again. With another
       value it is a new request.
     - A request for another flow starts at once, as in row 3 [below](#the-order-of-one-turn), also when it already waits:
       saying it again over the reply is insisting. With an `affirm` it waits. The other requests go on waiting.
     - When the last reply ended with `completed.say`, that reply is said again before anything else, so the caller learns what
       was done. A `stop_task` is then dropped.
6. While the live model has a sentence, new sentences wait in the same way, and run in order after its `live_done`.
   - `goodbye` and `stop_task` are taken at once, and discard the sentences that wait. The answer that still comes is ignored,
     also after `end`.
   - With a `text`, its words are said, and then **the program asks the open question**, which `ask_live` has in `asks`. A blank `text` adds nothing, when the turn has already said something.
   - **When the turn has already said something, the backup line is `common.part_missed`**: after "you're all set", nobody says
     "sorry, I didn't catch that". It is optional. Without it, nothing is said about the rest.
   - With `failed`, a blank `text` when nothing was said, or something the graph can't use, the backup line is said, and then the rest runs. Here the
     open question does come back.
   - **With `asks`, the live model asked something, so it hears the answer.** The program asks nothing, and the next sentence goes to it
     whole, whatever its reading is. That goes on until a `live_done` without `asks`, and until then no request starts. What they say to it, in any words, is no yes and no no to a
     question of the program, which stays open. A sentence said before it asked isn't the answer. It ends early when the program asks something, and a
     `repeat` that it hands back asks its question again.
   - **Nothing of a sentence that it gets is taken before it answers**, also when it gets it for an answer with `live`, so a question of a reply is still open then, and what it hands back is
     for that one.
   - A yes to a `confirm` or an `offer` that came with something else doesn't count, also when the live model hands back only that.
   - With a `text`, a `repeat` is left out. With a `text` next to another `intent` or `values`, the words are said first, and then the task goes on. The answers that the reading had
     aren't said, since the live model gave its own, and it can't have a yes to the open question.
   - After a `failed`, a request that the caller said no to meanwhile doesn't start.
   - With an `intent` or `values`, the sentence takes the turn table again. That can be a yes to the open question. But a
     `deny` heard meanwhile wins over it, and so does a `deny` or a `stop_task` in the sentence itself. Then the question is asked
     again.
   - A flow in the `intent`, or a `stop_task`, takes the place of the flows in the reading and of their values. When it is one of them,
     the others come after it. After any other `intent`, the requests of the reading go on.
   - When the caller has only said no since, or `stop_task`, those requests don't start. One that the `intent` names still does, unless it has no
     `confirm` before its write. A no with a new value only corrects them.
   - **What the live model hands back belongs to the moment its sentence was said.** For a sentence that had waited:
     - It can't ask again for a flow that finished or failed since. That request is dropped, with its values.
     - It can't answer a question asked since, and `deny`, `thanks` and `goodbye` are answers too. If nothing else is left,
       the open question is asked again.
     - A request in it that has to wait takes its place among the others, so the values said after it go with it: "it's for
       Leo Marsh" is then the name for that request, and not for the active flow.
7. A `write` is **held** when the walk has reached it and a sentence still waits or is with the live model.
   - After a sentence that was handled, or a `text`, the `write` goes out.
   - After a backup line, or any other line of `off_map`, it doesn't go out in that event. The agent has just said that it
     didn't understand, so the caller's next sentence comes first. A sentence with only `repeat` or `greet` isn't an answer to
     that, so the `write` stays held: `repeat` says the last reply again, and `greet` gets `common.how_help`.
   - **A no stops it.** After a `deny`, wherever it was said, the `no` handler runs in place of the flow's next `write`. There
     `stay` works as on a tool error, and a branch with no line and nothing to clear is a failed finish.
   - **The no counts until the caller agrees again**: with a yes to a `confirm` or an `offer` of that flow, by asking for the
     flow again, or by giving a new value for it, asked for or not: "make it Monday". A `deny` with a new value is such a
     value, "no, make it Monday". What was said before the no doesn't end it, and neither does an `invalid` or `partial` value.
   - **A value for a lookup doesn't end it either**: one said together with the request for the lookup, one given while the
     lookup goes on and that it can use, or one that it brings back. Only a yes to what the lookup offers for that flow does.
     A `deny` at a question of the lookup itself is about the lookup.

### The order of one turn

One sentence can carry a request, a value and a yes or no. A `heard` event takes the **first** row that applies:

| # | When | Then |
| :--- | :--- | :--- |
| 1 | `aside`, or `complete` is false | Nothing. The host decides how long to wait |
| 2 | The reading has `off_map`, or no intent and no value | With a `live` handler, the live model gets the entire sentence. Without one, [a clear yes](#the-order-of-one-turn) is taken first, with its call. Then the `off_map` handler, what else was understood, and the open question. With `end` or `handoff`, nothing follows the handler. A no doesn't count. Another flow runs after it, and with an `affirm` next to it, at a `confirm` or an `offer`, there is no rest |
| 3 | A `flow` intent that isn't the active flow | Start it, or go back to it if it was set aside. Take the values as in row 5. Walk |
| 4 | `stop_task`, with a flow active | Drop the flow, and one set aside: `common.stopped`, then `completed.say` |
| 5 | A value the active flow can use, and it is new, invalid or partial | Keep the good ones and walk. If one is invalid or partial, say its line and wait for that slot instead |
| 6 | `affirm`, waiting on a `confirm` or `offer` | The confirm is done, or the offer's `set` is applied. Walk |
| 7 | `deny`, waiting on a `confirm`, an `offer` or a change, or with a `write` held | The `no` handler. With a `write` held, nothing now: the walk runs the handler in place of the `write` |
| 8 | `goodbye` | `goodbye`, then `end` |
| 9 | `deny`, `thanks` or `affirm`, waiting on `completed` or right after words of the live model with no flow, with no `answer` intent | The branch in `completed.on`, or in `completed.unasked` when no offer was made |
| 10 | An `answer` intent | Back to the open question |
| 11 | `repeat` | The last reply again, word for word |
| 12 | `thanks` | `common.welcome`, then back to the open question |
| 13 | `greet` or `affirm`, without the active flow's own intent after "what would you like to change?" | With a flow, back to the open question; after "what would you like to change?", walk, so the confirm is asked again. With no flow, `common.how_help` |
| 14 | The active flow's own intent, or only values that we already have, or only values for the whole call | Back to the open question. After "what would you like to change?", the flow's own intent walks as in row 13, and with no `confirm` it sends the `write` |
| 15 | Anything else | The `off_map` handler |

- **Answers come first.** In rows 3 to 10, the lines of `answer` intents are said before anything else, in the order of the
  reading.
- The active flow's own intent is ignored when the reading has anything else: "yes, book it" at the confirm is a yes. **The
  exception is after "what would you like to change?"**: there "yes, book it" is row 14, as "book it" is.
- **A value counts, whatever is next to it**, also in a sentence that waited: "make it Monday, and when do you open?" gives the
  hours and checks Monday. A value that is only part of a question isn't in the reading, so "yes. And how much is a
  whitening?" is a yes.
- **A yes with another request.** `affirm` at a `confirm` or an `offer`, with a `flow` intent that isn't the active one: the
  sentence is taken as if the request wasn't in it, and the request comes after.
  - A lookup, or the flow set aside, runs once the yes has sent its call, or before the next question when it sent none.
  - Any other flow [waits for the task](#requests-that-wait): "yes, and cancel my other visit" books, then cancels.
  - A value that the other flow can use goes to it. When such a value is different from what was asked, the sentence isn't a
    yes: a lookup runs and comes back to the question, and for any other flow the question is asked again and the request
    waits. "Yes, and cancel the visit of Leo Marsh", asked about Ana Diaz, is that.
- **A sentence with `off_map` goes whole to a `live` handler**, also with a yes, a value or a request next to it. "Yes, and can I bring my
  daughter?" books nothing: the live model answers, and the `confirm` is asked again. So a reply has one author, the program or the live model.
- **Without a `live` handler, a yes next to `off_map`**, at a `confirm` or an `offer`, is taken like any other, and its call goes out. What wasn't
  understood comes after the result. It isn't taken with another value, another flow, a `deny`, a `stop_task` or a `goodbye`.
- **A yes only confirms what was asked.** After a refused offer or `confirm`, `affirm` alone never sends a `write`: the `confirm`
  before it is asked again, or without one the open question.
- **A yes with values.** At an `offer`, `affirm` accepts it unless the sentence has a different value for a slot in the
  offer's `set` or the call's `with`. At a `confirm`, unless it has a different value for a slot the line uses. Then row 5
  applies. Any other value is kept, after the yes: "yes, it's for Ana Diaz" accepts and gives the name. Naming what was
  offered, as in "ten thirty", is a yes too.
- **A no with values.** With `deny`, values that only repeat the offer are ignored: "no, not ten thirty" is a no, and "no, Monday, not
  Tuesday" is Monday, also with a yes in it.
- **Back to the open question** says the `again` line of what we wait for (the branch's own, if a branch asked), or its first
  line when it has no `again`. With no flow active it is the end of an answer, as in [`completed`](#when-a-task-is-over), or `common.how_help` when nothing has been answered
  or done yet, this turn included.
- **The last reply** is everything said since the last sentence we heard. What was said before a sentence that waited still
  belongs to it when both are in the same reply.

### Leaving a flow

- A flow whose tools, if it has any, are all `read`, and that has no `confirm`, is a **lookup**. A lookup started during
  another flow sets it aside. When the lookup finishes, its values go to the interrupted flow where that flow collects the
  same slots, and it walks on.
- If the caller accepted an offer in the lookup, its values replace what the flow had: that is the time they chose. If not,
  they only fill slots that are empty, so asking about Monday doesn't move a visit on Friday. When the flow stops at the
  same question as before, it says `again`.
- Without an accepted offer, a flow that was interrupted only gets the values that the caller gave the lookup, and not what its
  tools found: nobody chose that time.
- With no flow to return to, the values of a lookup are kept for the next flow, also what its tools found. So a lookup that finds
  something to book puts it in the slot that the booking collects (`"fields": {"first_time": "time"}`), and "I'll take that one"
  books it. When the next request has another value for what the caller gave the lookup, what the tools found is left out: an
  opening on Friday says nothing about a visit on Monday. A lookup started during a lookup replaces it,
  and the flow set aside stays aside.
- Any other flow replaces the active one and drops one set aside. So does any flow named together with `stop_task`, unless it
  is the one set aside.
- A new flow keeps the values of slots with an **open** entity, such as a name, and from a lookup it was given values by.
  Other slots start empty. Dropping or finishing a flow also keeps the open ones. `context` slots are always kept.
  [`keep`](#how-long-a-value-is-kept) says it for one slot, whatever its entity.
- A value that the lookup can't use and the flow set aside can, such as a name, is for that flow. It is taken when the lookup
  is over, even if the sentence also has a value for the lookup.
- **A visit for somebody else needs their name.** "One for my husband" and "my wife needs one too" give a `partial` name
  without a value, when we have another name, or the call still knows one that didn't work here. That empties the slot, also of a name that is kept, so the flow asks. After the
  flow has agreed on a name, only a no gives it: "no, it's for my husband".
- **Whose visit it is counts in any wording**: "the visit of Maria Lopez", "the order that Maria Lopez made". One word, "Maria's visit",
  is a `partial` name with that value. A name that is said and can't be read is a `partial` one without a value, like somebody else
  without a name. If it were nothing, the flow would go on with the name it has, and cancel the wrong visit. A doctor's
  name says who the visit is with, so it isn't one.
- With no flow active, a name that is kept is replaced by one the caller says. One said for a lookup doesn't replace it while a
  request from before it waits: that request starts with the name it would have had, or asks.

### Requests that wait

A flow that isn't a lookup would replace the task, so one that is asked for in the middle of it waits. The requests are one
list, in the order they were said. The first one starts when no flow is active or set aside, after the sentences that wait,
and with no "anything else?" before it. A request is in that list until it starts, is taken back or can't be done. It never
goes because another one starts. **It only starts when nothing else has to run first**, so a flow never starts and then waits:
until it starts, it is in the list, and then it is the task.

**Which ones wait**

- A request said during a call or a live turn, also next to `off_map`, or next to a yes. With a `deny` or a `stop_task` it
  doesn't: "no, cancel my visit instead" takes the task back and starts at once, or right after the call.
- What is asked for after that is new, also the flow of the task that was taken back: "no, cancel that visit" and "book
  Monday" cancel first, and then ask for the time and the name. Two such requests wait for each other.
- During a lookup that interrupted nothing there is no task to wait for. The first request starts right after the result or the
  live turn, and the others wait for it.
- **A lookup that was asked for comes before a request**, also one that doesn't wait: its question is asked, and its call made,
  first. When the request is said at that open question, it takes the place of the lookup.
- A request for the active flow, or for the one set aside, is about that task.
- A sentence that asks for several flows starts the first one, and the others that aren't a lookup wait, each with the values that
  the first one can't use. Next to `off_map` and a yes to a `confirm`, a request isn't added
  either, since we didn't understand what they said yes to.
- **None is there twice.** A request with the same values as one for that flow, or with none, isn't added. One with a value
  takes the place of one with none: "cancel my other visit" and "cancel the visit of Leo Marsh" are one cancellation. It is
  another only when a slot has another value. A `partial` value counts as none. Two are compared as they were when the second
  one was said, so "book Monday", "book at ten thirty" and "make it Tuesday" are one booking, for Tuesday at ten thirty. It
  keeps the place of the sentence that asked for it first, also when the live model only finds that out later.
- When a flow starts or ends, a request for it goes too, unless it has a value that is different from those of the flow.

**What was said last wins.** Values said during a call or a live turn, in a sentence that names no flow, go together:

1. To the request that got a value of the same entity last, since the last request was made, if its flow collects all of them.
   After "cancel the visit of Leo Marsh", "no, Sam Lee" is for the cancellation. The last of two values for one slot counts.
2. To the active flow, when that got a value of the same entity after it, or when they would go to two places.
3. When neither did, to the last request whose flow collects them all. With a `deny`, or without such a request, to the active
   flow: after "cancel my other visit", "it's for Leo Marsh" is for the cancellation, and "no, it's for Leo Marsh" corrects the
   booking. When the active flow can't use the value, the request gets it with a `deny` too: "no, Monday" during a
   cancellation is for the booking that waits.

**A `deny` that names no flow always counts for the active flow**, wherever its values go: it can be about the cancellation
too. The cost is one more question, and never a `write` that nobody agreed to.

A value belongs to the request it was said for, whatever is asked for again or dropped after that: when a "no" drops a
cancellation, "it's for Leo Marsh" goes with it, and not to the booking. A name that was said for one request isn't kept for
another that waited with it.

"No, cancel the visit of Sam Lee", when a cancellation already waits, corrects the last one, which goes on waiting. "No,
cancel that visit" adds nothing to it, so it starts right after the call.

**Asked for again at an open question**, a request goes on waiting. A value for the active flow is taken, and else the question
is asked again. It starts at once, with the values it had, when the caller insists:

- with a `deny` or a `stop_task`,
- in reply to a line with nothing to `clear`, such as "what would you like to change?",
- or when it adds nothing, and the same question already came back for it.

With several for that flow and no value in the sentence, the first one starts. With a `deny` and another value, it starts in
place of the last one.

**When they are dropped**

- A `stop_task` with no task open takes all of them back, except what was asked for in that sentence or after it.
- When the task failed, or the caller stopped it, they stay, and the first one starts. **A flow with a `write` that has no
  `confirm` before it doesn't**: nothing may be canceled right after "forget it" that nobody confirmed. It is the same after a
  `deny` with no value and no flow, said during a call or a live turn, and after a `deny` with a lookup, whatever values that
  has: "no, what's the first opening on Friday?" can be about the cancellation that waits.
- A lookup that failed drops none of them. The agent says so and goes on with the first one, or with the task that it
  interrupted.
- The request that the caller names next to the `stop_task` isn't dropped, and starts with the values it had: "forget it, just
  cancel that visit". Nor is one that was asked for after a no or a stop which only the live model finds.
  One that doesn't wait isn't dropped either when the task fails: the caller asked for it in its place.
- `goodbye`, `end` and `handoff` discard them all. So does a `stop_task` with no task: "cancel my visit" and "forget it", both
  said to a busy live model, leave nothing.

### What the runtime guarantees

Only mechanics, the same for every agent:

1. **The graph is complete.** Every outcome of a called tool has a branch, and every line, every value passed to a tool and
   every `set` only uses values known at that point. After a call, those are the ones that every branch that goes on gives,
   by its outcome's `fields` or by its `set`. The branches that go on are `next`, `offer` and `choose`, and `set` counts
   only on the last two. An `offer` or a `choose` that sends a `write` call again doesn't go on: the branches of the new
   call do. A `clear` only names slots that a `collect` fills again, and the `again` of that branch can't
   use them. A compiler refuses a graph that breaks this, because it would fail in the middle of a call.
2. **A retry is not a second call.** It has the same call id, so the client gets the same id too. See
   [the result of a tool](agent.md#the-result-of-a-tool). A `write` that ended in an error may have been done, so when the same tool
   goes out again with the same arguments, also from a later flow, it has the first id. That ends once the id gets an outcome
   of its own. Only a `retry` goes out without a new yes.
3. **The state is honest.** `interrupted` records what was really played, so the graph and the live model can know it.

### What it does not decide

How a good conversation goes. The runtime, the compiler and the libraries add no confirmation, read-back or question that
the agent's author didn't ask for:

| Behavior | Comes from | Checked by |
| :--- | :--- | :--- |
| What to do on an error, a no, silence or a turn off the map | `handlers`, in the bundle | Evals |
| What to say when a task is over, and when to hang up then | The prompt, which becomes `completed` in the bundle | Evals |
| Whether to confirm before booking, and what to read back | The prompt, which becomes a `confirm` step and its line | Evals |
| Asking for a full name, or for its spelling | The prompt | Evals |
| How sure to be before hanging up | `confidence` on that intent, in the bundle | Evals |
| Reading a sentence right | The matcher and its phrasings | Evals |

When an agent books the wrong name, the fix is a better prompt and an eval that catches it. It is not a rule here.

## Call records

A runtime gives the full record of a call as a [vCon](https://datatracker.ietf.org/doc/draft-ietf-vcon-vcon-core/), the IETF's
format for conversations. Answr pins the draft that Fonoster uses, today core draft 04 (`"vcon": "0.4.0"`).

| In the vCon | From Answr |
| :--- | :--- |
| `parties` | The caller, and then the agent with its name and, as `uuid`, the bundle's digest |
| `dialog` | What each one said. For a reply that was interrupted, or whose voice failed, what was really heard: `""` when that is nothing, as for the greeting of a chat that starts with a sentence of the caller |
| `analysis`, type `answr_trace` | Per turn: the reading with its confidence, the steps walked, skipped and run again and why, handlers used, tool calls with their outcome, and what was recorded or live |

The body of the `answr_trace`:

| Key | What |
| :--- | :--- |
| `session` | The id of the call: what the client sent as `Answr-Session`, or one that Answr made |
| `status` | `ended` or `handoff` when the agent closed the call, and `failed` after an error it couldn't survive. **`open` when it didn't end:** the caller hung up, the app never came back, or the record was taken during the call |
| `sensitive` | The slots marked `sensitive` |
| `events` | Every event of the state machine, in order, with `at` (the time), `event` and `effects` as in [How it runs](#how-it-runs). `dialog` has the places in the vCon's `dialog` of what was said in it, and `error` why a tool or the live LLM failed. A `say` without a `line` came from the live LLM |
| `events[].moves` | How it got from the event to the effects: a `step` of a `flow` with a `why`, or a `handler` with the `time` in a row that it was used |
| `notes` | What the components found: the words as they came, also those a recognizer corrected, and each reading. `at` is in ms on the clock of the host |

| `why` | The step |
| :--- | :--- |
| `next` | Ran: it was the first one that wasn't done |
| `changed` | Ran again: a value it was done with had changed |
| `undone` | Has to run again: the yes it got no longer counts |
| `filled` | Was skipped: its slot had a value |
| `done` | Was skipped: it was done with the same values |

A `dialog` starts when the sentence was taken or the reply was ready. Words that the caller said when the call was cut off are
the last `dialog`, without a `start`.

- **Nothing is left out or hidden.** Redaction belongs to another component, and vCon has its own way to link a redacted
  copy to the original. Slots marked `sensitive` are named in the trace, to help it. So a record is never written to a log.
- The engine doesn't store records. It sends them to [`records.url`](server.md) in its configuration, or keeps none.
- An implementation that doesn't know `answr_trace` can ignore it, so the vCon stays valid everywhere.
- The vCon drafts for agent sessions and tool calls are weeks old. We follow them, and move to them once they settle.

## Conformance

[`spec/conformance/`](README.md#conformance-cases) has the cases as JSON: a document and the problems it must give, or a
graph, a list of events and the effects they must give. Cases need no model, network or audio. A runtime in any language
is an Answr runtime when it passes them.

## Not in 0.1

Conditions on values, flows that call flows, lists as slot values such as a food order, knowledge bases, more than one language per bundle.
