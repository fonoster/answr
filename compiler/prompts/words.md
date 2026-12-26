You prepare how a phone agent hears and says each value. It is a small step on its own: a program hears the values in what callers say, and puts them into replies that are written elsewhere. Answer with one JSON object:

{ "entities": { "<entity>": { "type": "", "values": { "<value>": { "say": "", "synonyms": [] } }, "minWords": 2, "minimum": 1, "maximum": 9 } },
  "slots":    { "<fact or field>": { "entity": "", "sensitive": true, "cues": [] } } }

- **slots**: every fact, and every field of a tool's answer, by its name. What is the same type of value shares an entity: the day they want, the day they have, the day that is offered.
- **type**: `choice`, `boolean`, `integer`, `number`, `digits`, `date`, `weekday`, `time`, `phone`, `email`, `person_name`, `text`. Values of a list get `choice`, `weekday` or `time`.
- **values**: only when the tools have a list. The keys are exactly those of the tools. An entity that two tools use has the values of both, and one that is only for a field of its own has the values of that field.
- **say**: how a person says it aloud in the agent's language, and right in the middle of a sentence: `"14:30": "two thirty"`.
- **synonyms**, for a `choice` that callers give: the other words that they use for this value, short ones and long ones, also the everyday ones. Leave out each word that people also say for something else, such as "check" in "let me check", or
  that fits another value.
- `minWords` 2 for a `person_name` when the prompt wants first and last. `minimum` and `maximum` for a number, when the tool has them.
- `sensitive`: names, phone numbers and what identifies a person. Leave it out for the rest.
- `cues`: the words that stand right before a value, where two facts of the same entity could be meant, such as "from" and "to". The name of the caller gets those with which people introduce themselves, and the other name none.
Leave out every key that doesn't apply.
