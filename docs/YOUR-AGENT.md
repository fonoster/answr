# Your agent in one file

An agent is one file:

```yaml
# agent.yaml
answr: "0.1"
name: front-desk
language: en-US
build: { llm: anthropic/claude-opus-5-6 } # writes the conversation, once
firstMessage: Thanks for calling Bright Smile Dental. How can I help you?
goodbyeMessage: Thanks for calling. Have a great day!
systemPrompt: |
  You answer the phone for a small dental clinic. We're open Monday to Friday, nine to five.
  To book a visit you need the day and the caller's full name. Repeat both back before you book.
tools:
  - name: book_visit
    description: Book a visit.
    effect: write
    parameters:
      type: object
      properties:
        day: { type: string, enum: [monday, tuesday, wednesday, thursday, friday] }
        name: { type: string }
      required: [day, name]
    outcomes:
      booked: { description: The visit is booked. }
      full: { description: Nothing is open that day. }
```

Compile it, which is when the LLM works. That costs money, never more than `--max-cost`, and needs `ANTHROPIC_API_KEY`:

```sh
answr compile agent.yaml -o front-desk.answr --paid --max-cost 5
```

This agent has no booking service yet, so say what its tool [answers](FAKES.md#tools), in `front-desk-tools.json`:

```json
[{ "tool": "book_visit", "outcome": "booked" }]
```

Talk to it in your terminal, and serve it to your app. `answr serve` takes the same file, because it is next to the bundle:

```sh
answr run front-desk.answr --tools front-desk-tools.json
answr serve front-desk.answr
```

Your app calls it like any OpenAI-style API:

```sh
curl localhost:8080/v1/chat/completions \
  -H "Content-Type: application/json" -H "Answr-Session: call-1" \
  -d '{"model": "front-desk", "messages": [{"role": "user", "content": "Are you open on Friday?"}]}'
```

- **To call a real service**, give the tool an [`http`](../spec/agent.md#a-tool-over-http) and take `front-desk-tools.json` away.
- **For a live LLM and speech**, add [`call`](../README.md#full-experience).
- **`answr eval` plays scripted calls**, once the agent file has some, as [the dental agent](../examples/dental/agent.yaml) does. With
  `--tools`, `answr compile` plays them too, and the LLM mends what fails.
- **`answr retrain` makes a bundle again** from a finished graph and its phrasings, without an LLM.
- **[`answr-fake`](FAKES.md#run-it-as-a-server)** serves it with fake models, to test your app against.
