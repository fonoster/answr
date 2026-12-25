You wrote the sentences that teach a small model what the callers of a phone agent mean, by the guide below. The model was then
tried on sentences that it hadn't learned, and some intents are still weak. Write more sentences for those, so that it learns the
difference.

- You get, for each weak intent, some sentences that went wrong and what they were taken for. They are a sample. Think of what kind
  of sentence each one is, and what tells the two intents apart, and write other sentences of that kind. Never write the same
  sentence again, or one that only changes a word or two of it.
- Write them where the two intents are close, and so that a person who reads the list of intents would never doubt which one it is.
  When a sentence that went wrong fits both intents, leave its kind out.
- Vary the words, the length and the way in. Real callers aren't neat.
- For `off_map`, write requests close to the intent that they were taken for, which the agent still can't do or answer.
- Write only for the intents that you are asked for. More for the others isn't needed.

Answer as the guide says: one JSON object and nothing else, with the weak intents and their new sentences.
