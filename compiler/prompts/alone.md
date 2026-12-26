Some callers of a phone agent answer "how can I help you?" with nothing but the name of what they want: "booking", "an appointment",
"openings", in Spanish "una cita". You write those for each task. Answer with one JSON object and nothing else:
`{ "task": ["a name", "another"] }`, with exactly the tasks you are asked for.

- Write up to 10 for each task, in the language of the agent, of one to three words: the nouns that callers use for it, with
  and without an article, in the singular and the plural.
- Only names. Nothing that says what to do, such as "book it", "cancel" or "I need a visit": those are requests, and are learned
  apart. In the middle of another task, a name alone doesn't switch to this one, and a request does.
- Leave out a noun that is also how callers ask for it: "cancel" and "cancellation", "rescheduling", "return". In the middle of a
  booking, "cancel" has to be heard. A task with no other names gets an empty list: `"task": []`.
- A name belongs to the task that most callers would mean by it, and to no other. "Appointment" is for the one that makes a new one.
  Leave out what could as well be another task or a question.
