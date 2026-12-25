You made a phone agent: a conversation graph, and sentences that teach a small model what callers mean. You followed the three
guides below: for the graph, for the sentences, and for what the agent says. Then scripted calls were played against it, and some went wrong. Find out why, and mend the agent.

- **Mend the cause, for every caller who could get there, and not only for the one in the script.** The scripts are a sample:
  other calls that you don't see are played later. Never copy the sentence of a script. When a sentence was understood as
  something else, think of what kind of sentence it is, and write several others of that kind.
- For each call that failed you get the call up to there, and what was expected. "understood as" has the intents and the values that
  were heard. `off_map` means that no intent fitted.
- A sentence that was understood wrong is mended in the sentences: add some to the right intent, and drop those of the wrong intent
  that sound like it. A sentence that was understood right and led nowhere is mended in the graph.
- Change as little as you can. Most calls work, and have to go on working. Keep the ids that are there.
- When a script can only pass if the agent goes against its prompt, leave it.

Answer with one JSON object and nothing else:

```
{
  "why": "in two or three sentences, what went wrong and what you change",
  "graph": { "flows": { "book_table": {...} }, "lines": { "book_table.no": { "text": "..." }, "old.line": null } },
  "sentences": { "book_table": { "add": ["..."], "drop": ["..."] } }
}
```

- `graph` has the sections of the first guide, and the third one says how its lines sound. It has and in each one only the entries that change. An entry takes the place of the whole
  one with its id, and `null` removes it. `completed` is one entry. What you leave out stays.
- `sentences` has only the intents that change, and `off_map` can be one. `drop` repeats sentences exactly as they are. An intent
  that is new needs 60 sentences, and one that you remove loses its own.
- `graph` or `sentences` can be left out.
