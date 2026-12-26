# The dental agent, written by hand

The same clinic as in the folder above, with a graph that uses [replies for a moment](../../../spec/answr.md#replies-for-a-moment). It
shows what the compiler should write one day, and it goes away then. The lines and the phrasings in `nlu/` were written for this file, by
hand and by an AI, and none comes from a real call. A release has this one, and the tests use the agent in the folder above.

```bash
go run ./cmd/answr retrain examples/dental/by-hand -o by-hand.answr
go run ./cmd/answr run by-hand.answr --tools examples/dental/fake-tools.json
```

| Say | What it shows |
| :--- | :--- |
| "How much is a cleaning?", "yes", "not yet", "where are you?", "okay" | An answer leaves you the word, and the task waits |
| "What's your first opening on Tuesday?", "do you have eleven o'clock?" | Another time than the one offered is checked, and booked |
| "It's for my son", in the middle of a booking | Your name isn't his |
| "My crown came off", "yes" | The question offers what fits |
| "I have a terrible toothache", "yes", "yes", "book me a cleaning" | Nothing is booked in an emergency |
