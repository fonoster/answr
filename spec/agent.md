# The agent file

What a person writes. It is close to a Fonoster Autopilot file, without the telephony.

```yaml
answr: "0.1"
name: Bright Smile Dental
language: en-US
timezone: America/New_York
firstMessage: Thanks for calling Bright Smile Dental. How can I help you?
goodbyeMessage: Thanks for calling. Have a great day!
systemPrompt: |
  You answer the phone for Bright Smile Dental...

tools:
  - name: check_availability
    description: Check whether a day and time are open.
    effect: read
    parameters:                       # JSON Schema, as in every LLM API
      type: object
      properties:
        day: { type: string, enum: [monday, tuesday, wednesday, thursday, friday] }
        time: { type: string, enum: ["09:00", "09:30"] }
      required: [day, time]
    outcomes:
      open: { description: The time is open., when: { match: { /status: open } } }
      taken:
        description: The time is taken. This is the closest open one.
        fields: { offer_day: { type: string, enum: [monday, tuesday] } }
        when: { match: { /status: taken } }
    http: { method: POST, url: https://clinic.example/availability, headers: { Authorization: secret://clinic } }

models:                               # catalog ids, never credentials
  compile: anthropic/claude-opus-5-6
  judge: anthropic/claude-opus-5-6
  live: anthropic/claude-haiku-5-5
speech:                               # leave out for a text-only bundle
  voice: deepgram/aura-2-thalia-en
  stt: deepgram/flux-general-en-v1.5

evals:
  toolResults: { check_availability: { outcome: open } }
  scenarios:
    - ref: book
      conversation:
        - userInput: I'd like to book a cleaning
          expected: { text: { type: CONTAINS, response: What day } }
  simulations:
    - { ref: hurried, caller: A student in a hurry, goal: Book a cleaning on Thursday at nine }
```

## What it adds to an Autopilot file

- **`outcomes`**: everything a tool can answer. The compiler writes a reply for each one before any call happens, so an
  outcome that isn't listed can't be answered from the graph. `error` is always implied: a timeout, a failed request, or
  an answer that matches no outcome.
- **`effect`**: `read` or `write`. A fact about the tool: a `read` changes nothing, so it can run in the middle of another
  task. It doesn't add a confirmation. If the agent should confirm before booking, the prompt says so.
- **`when`**: how an HTTP answer becomes an outcome, by status or by exact values. There is no expression language. A
  service that needs more returns `{"outcome": "taken", "fields": {...}}` itself, which needs no `when`.
- **No `http`**: the engine hands the call to the connected client, as an OpenAI function call.
- **Errors, a no, silence and turns off the map** have standard behavior. To change it, say so in the prompt: "if the
  calendar is down, offer to call back". Without `models.live`, or when it fails, turns off the map get a
  recorded reply: the backup line of the `live` branch. The prompt can change that line too.
- **How a call ends** has standard behavior too: when a task is over, the agent asks if there is anything else, and says
  goodbye on a no or a thank-you. To change it, say so in the prompt: "when they need nothing else, remind them to
  arrive ten minutes early and say goodbye". It becomes [`completed`](answr.md#when-a-task-is-over) in the bundle.
- **A list of options** is an outcome field of type `array` whose items are objects, such as the open times of a day.
- **`evals.simulations`**: a model plays the caller. Scenarios catch regressions; simulations find new failures.

## What it leaves out

Phone numbers, transfers, DTMF, idle timers, voice activity settings, credentials and provider URLs. The host and the engine
own those.

## Moving from Autopilot

`conversationSettings` and `languageModel.tools` map one to one. `operation` becomes `http`. `outcomes` and `effect`
have no equivalent, so an importer can only suggest them, and a person has to check them.
