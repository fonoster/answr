# Fake providers

Package `providers/fake` has an LLM, tools, a voice and a recognizer for tests. They answer what you script, can be slow
and can fail, and remember what they were asked. They use loopback and nothing else, and cost nothing.

**A fake proves mechanics, never quality.** It shows that a timeout is handled or that a tool is called once. How well an
agent converses is for the benchmark agents and their evals.

## Start them from a Go test

```go
p, err := fake.Start()
if err != nil {
	t.Fatal(err)
}
defer p.Close()
```

`p.LLM` and `p.Tools` are servers, each on a free port of 127.0.0.1. `p.TTS` and `p.STT` are fakes inside the process: a
`providers.TTS` and a `providers.STT`. Two `Start()` share nothing.

Each one has `Set`, which replaces its whole behavior, and `Requests`, which lists what it was asked. `p.Reset()` puts every
behavior back to its default and empties every list. `p.Close()` ends the requests that are held open.

### LLM

```go
p.LLM.Set(fake.Behavior[fake.Reply]{Script: []fake.Reply{
	{Content: "We don't allow pets."},
	{ToolCalls: []fake.ToolCall{{Name: "hand_back", Arguments: map[string]any{"intent": "hours"}}}},
}})
// Point a client at p.LLM.URL() + "/v1/chat/completions" or "/v1/messages".
```

Both wire formats, OpenAI's Chat Completions and Anthropic's Messages, answer from the same script.

- `Arguments` that are a string go out as they are, to script broken JSON in Chat Completions.
- Input tokens are the words in all messages, with the system prompt. Output tokens are the words of the reply, or 10 when it
  only calls tools.
- It refuses with 400 what Answr never means to send: `stream: true`, no `messages` or no `model`. In Messages, also no
  `max_tokens`, no `anthropic-version` header, or any of `temperature`, `top_p` and `top_k`.

### Tools

```go
data, err := os.ReadFile("examples/dental/fake-tools.json")
// ...
rules, err := fake.LoadRules(data)
// ...
p.Tools.Set(fake.Behavior[fake.Rule]{Script: rules})
tool.HTTP = p.Tools.HTTP("first_opening") // for a tool of the graph with no http of its own
```

The first rule that fits answers. A rule fits when every one of its `arguments` has that value in the request. Other
arguments don't matter, and a rule with none fits any call. Arguments come from the JSON body, or for `GET` and `DELETE` from
the query, where they are compared as text.

```jsonc
[
  // Answers {"outcome": "found", "fields": {"first_time": "10:30"}}
  { "tool": "first_opening", "arguments": { "day": "friday" }, "outcome": "found", "fields": { "first_time": "10:30" } },
  // A service with its own answers: status, with body (any JSON) or text (sent as it is), and headers
  { "tool": "find_order", "status": 404, "body": { "message": "no such order" }, "headers": { "X-Shard": "2" } }
]
```

Nothing is remembered between calls. What was booked is in `p.Tools.Requests()`.

`answr run <bundle> --tools <file>` answers every tool of the agent from a file with the same rules. For a tool whose
outcomes have `when`, give a rule `status` and `body` as the real service would: `when` is tried before `outcome`.

### Voice

```go
pcm, err := p.TTS.Speak(ctx, providers.Speech{Text: "Friday", Voice: "anna", Language: "en-US", Rate: 16000})
```

A 440 Hz tone, 60 ms for each character of the text, so "Friday" at 16000 is 11520 bytes. Empty text is a `bad_request`.

### Recognizer

```go
p.STT.Set(fake.Behavior[fake.Heard]{Script: []fake.Heard{{AtMs: 1200, Text: "Friday at nine"}}})
stream, err := p.STT.Listen(ctx, providers.Listen{Language: "en-US", Rate: 16000})
// Write 1200 ms of audio to the stream, then read stream.Transcripts().
```

Its time is the audio written, not the clock. Every stream hears the script from its start. Transcripts that nobody received
before `Close` are lost.

## Behavior

The same four keys for each fake, in Go and in the control API. Every one is optional.

| Key | Meaning |
| :--- | :--- |
| `delayMs` | Wait before each answer, 0 or more. Default 0. For the recognizer, before each transcript |
| `failNext` | How the next request fails, and only that one: `provider_unavailable`, `provider_timeout` or `bad_request` |
| `rejectKey` | `true`: every request fails as with a wrong key, until turned off. It wins over `failNext` and doesn't use it up |
| `script` | What to answer. The voice has none |

| `script` of | Entries | When it runs out, or nothing fits |
| :--- | :--- | :--- |
| `llm` | In order: `content`, `tool_calls` or both. `"stop": "length"` or `"refusal"` ends it that way | `Echo: <last user message>` |
| `tools` | Rules, never used up: `tool`, `arguments`, then `outcome` and `fields`, or `status` with `body` or `text`, and `headers` | 404 `no_rule` |
| `stt` | `atMs`, `text`, `final` (default true), `language` (default the one asked for), `onFinalize` (only on a `Finalize()` after `atMs`) | Nothing more is heard |

| Failure | LLM and tools | Voice and recognizer |
| :--- | :--- | :--- |
| `provider_unavailable` | 503 | An `Error` of that kind from `Speak` or `Listen` |
| `bad_request` | 400 | The same |
| `provider_timeout` | Held open with no answer until the client leaves | `Speak` waits for its context. `Listen` accepts audio and hears nothing |
| `rejectKey` | 401, with a message that repeats the key, as careless providers do | An `Error` with `KindAuth` |

A failed request takes nothing from the script, and is in the list of requests like any other. An unknown key or a rule that
can't be is an error. From Go, `Set` panics on one.

## Control API

`p.Control()` is an `http.Handler` that does the same from outside the process. `answr-fake` will serve it.

| Request | What it does |
| :--- | :--- |
| `PUT /providers/{llm,tools,tts,stt}` | Replaces the whole behavior. A missing key takes its default. 204 |
| `GET /providers/{name}/requests` | What it was asked, oldest first |
| `POST /reset` | The same as `Reset()`. 204 |

```bash
curl -X PUT "$CONTROL/providers/tools" -d '{
  "delayMs": 200,
  "script": [{ "tool": "first_opening", "arguments": { "day": "friday" }, "outcome": "found", "fields": { "first_time": "10:30" } }]
}'
curl "$CONTROL/providers/tools/requests"
```

```json
{"requests": [{"at": 1766600000000, "method": "POST", "path": "/tools/first_opening", "headers": {"Idempotency-Key": "\"s1/c1\""}, "body": {"day": "friday"}}]}
```

- `at` is unix ms, and `path` has the query. A body that isn't JSON is shown as a string.
- Every header is listed by name, but only `Accept`, `Accept-Encoding`, `Anthropic-Version`, `Content-Length`,
  `Content-Type`, `Idempotency-Key` and `User-Agent` show their value. Any other may hold a key, so it reads `[redacted]`.
  `Requests()` in Go has every value.
- The voice and the recognizer have only `at` and `body`: `text`, `voice`, `language` and `rate`, or `model`, `language` and
  `rate`.
- A mistake is 400 `{"error": {"code": "bad_request", "message": "unknown key \"dealyMs\""}}` and changes nothing. An unknown
  provider is 404 `not_found`.
