# Fake providers

Package `providers/fake` has an LLM, tools, a voice and a recognizer for tests. They answer what you script, can be slow
and can fail, and remember what they were asked. They use loopback and nothing else, and cost nothing.

**A fake proves mechanics, never quality.** It shows that a timeout is handled or that a tool is called once. How well an
agent converses is for the benchmark agents and their evals.

## Run it as a server

`answr-fake` is for an app that talks to Answr. It is the real [engine](ARCHITECTURE.md#llm-interface) and the real matching
model, with fake providers. It asks for no key, and ignores one that is sent.

It is a download of its own, and uses the model that `answr setup` downloads. So first [install Answr](INSTALL.md), and then, in its
folder:

```bash
curl -fLO https://github.com/fonoster/answr/releases/latest/download/answr-fake-macos-arm64.tar.gz
tar -xzf answr-fake-macos-arm64.tar.gz
./answr-fake-macos-arm64/answr-fake agents/dental.answr
```

On Linux, write `linux-x64` or `linux-arm64` instead of `macos-arm64`. On Windows, in PowerShell:

```powershell
curl.exe -fLO https://github.com/fonoster/answr/releases/latest/download/answr-fake-windows-x64.zip
tar -xf answr-fake-windows-x64.zip
.\answr-fake-windows-x64\answr-fake agents/dental.answr
```

Or from the source, with Go, a C compiler and a checkout of this repository. The rest of this page uses this agent. The first
command downloads up to 349 MB, once:

```bash
go run ./cmd/answr setup
go run ./cmd/answr retrain examples/dental -o front-desk.answr
go run ./cmd/answr-fake front-desk.answr
```
```console
answr-fake listening on 127.0.0.1:26797
agents: front-desk
```

| Argument | Default | |
| :--- | :--- | :--- |
| One or more bundles | | Files or directories. The name of an agent is the last part of its path, without `.answr`. Two equal names are an error |
| `--listen` | `127.0.0.1:26797` | With port 0, any free one. The first line has the real address, for a test that starts the command |

Both lines go to stdout once it answers requests, and the log to stderr. Ctrl-C or SIGTERM stops it with exit code 0. An error
is 1, and a mistake in the arguments is 2.

The same call always has the same words. The day of a call is today.

It has the [limits of the engine](ARCHITECTURE.md#llm-interface): a sentence has at most 2,000 characters, and a call is forgotten 1
hour after its last request, or 10 minutes after it once it is over.

### Hold a call

First say what the tools answer, over the [control API](#control-api). It is on the same address, and there is no other way to
script them. Without rules every tool fails, and the agent says that it can't reach its system. All agents share the rules.

```bash
jq '{script: .}' examples/dental/fake-tools.json | curl -X PUT localhost:26797/providers/tools -d @-
```

An app picks a new `Answr-Session` for each call, and sends **the whole conversation** each time:

```bash
call='[]'
say() {
  call=$(jq -c --arg text "$1" '. + [{role: "user", content: $text}]' <<< "$call")
  answer=$(jq '{model: "front-desk", messages: .}' <<< "$call" |
    curl -s localhost:26797/v1/chat/completions -H "Content-Type: application/json" -H "Answr-Session: call-1" -d @-)
  call=$(jq -c --argjson answer "$answer" '. + [$answer.choices[0].message | {role, content}]' <<< "$call")
  jq -r '"\(.answr.status): \(.choices[0].message.content)"' <<< "$answer"
}
say "I want a checkup on Friday at nine"
say "yes please"
say "Ana Perez"
say "yes"
say "no that's all, thanks"
```
```text
open: Sorry, that time is taken. The closest I have is Friday at ten thirty. Would that work?
open: What's your first and last name?
open: So that's a checkup on Friday at ten thirty. Shall I book it?
open: You're all set for Friday at ten thirty. If you're new here, please come ten minutes early to fill in a form. Is there anything else I can help you with?
ended: Thanks for calling. Have a great day!
```

Send the whole history, with the words that the agent gave, and not only the last messages. It is how Answr knows
[which answers the caller heard](ARCHITECTURE.md#llm-interface). If your app says something by itself while it waits, keep it
generic, such as "One moment, please.": a filler with the agent's own words counts as proof that the caller heard the answer.

`curl localhost:26797/providers/tools/requests` then lists what was asked of the tools. The `Idempotency-Key` tells the calls
apart: `"call-1/c1"` is the first request of `call-1`. `POST /reset` starts again, with no sessions and no rules.

**A sentence that the agent has no answer for goes to the fake LLM**, when the bundle has a `live.json`. Script what it says, or
what it hands back to the agent:

```bash
curl -X PUT localhost:26797/providers/llm -d '{"script": [
  { "content": "Sure, parrots are welcome." },
  { "tool_calls": [{ "name": "hand_back", "arguments": { "values": { "day": "friday" } } }] }
]}'
```

Each live turn takes the next entry. Without a script, or when it runs out, the LLM fails and the caller gets the backup line.
`GET /providers/llm/requests` has what it was asked.

The voice and the recognizer are for [calls over audio](ARCHITECTURE.md#speech-interface), at
`ws://localhost:26797/v1/realtime?model=front-desk`. Send `response.create` for the greeting. The recognizer hears its
script, and not the audio. Its clock is the audio that you send, so send silence all the time:

```bash
curl -X PUT localhost:26797/providers/stt -d '{"script": [{"atMs": 5000, "text": "I want a checkup on Friday at nine"}]}'
```

### Read `answr.status`

`open`, `ended` (the agent said goodbye: hang up) or `handoff` (pass the call to a person). It isn't a field of OpenAI's API:

- In OpenAI's Python library it is `reply.answr`, a dictionary.
- When streaming, it is in the chunk with a `finish_reason`. The library's `.stream()` helper loses it from the final
  completion, so read it from the chunks.

### Pipecat

[Connect Pipecat](PIPECAT.md) has a bot that works with `answr-fake` as it does with `answr serve`.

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
- With `stream: true`, Messages answers with the events of a stream.
- It refuses with 400 what Answr never means to send: no `messages` or no `model`. In Chat Completions, also `stream: true`. In
  Messages, also no `max_tokens`, no `anthropic-version` header, or any of `temperature`, `top_p` and `top_k`.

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

`EndMs` of a transcript is its `atMs`, or with `onFinalize` the audio written when `Finalize` came. `StartMs` is the `EndMs` of
the last final transcript, or 0.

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
| `llm` | In order: `content`, `tool_calls` or both. `"stop": "length"` or `"refusal"` ends it that way | `Echo: <last user message>`. In `answr-fake`, 404 `no_script` |
| `tools` | Rules, never used up: `tool`, `arguments`, then `outcome` and `fields`, or `status` with `body` or `text`, and `headers` | 404 `no_rule` |
| `stt` | `atMs`, `text`, `final` (default true), `language` (default the one asked for), `onFinalize` (only on a `Finalize()` after `atMs`), `words` (each with `text`, `confidence`, `startMs` and `endMs`; default none) | Nothing more is heard |

| Failure | LLM and tools | Voice and recognizer |
| :--- | :--- | :--- |
| `provider_unavailable` | 503 | An `Error` of that kind from `Speak` or `Listen` |
| `bad_request` | 400 | The same |
| `provider_timeout` | Held open with no answer until the client leaves | `Speak` waits for its context. `Listen` accepts audio and hears nothing |
| `rejectKey` | 401, with a message that repeats the key, as careless providers do | An `Error` with `KindAuth` |

A failed request takes nothing from the script, and is in the list of requests like any other. An unknown key or a rule that
can't be is an error. From Go, `Set` panics on one.

## Control API

`p.Control()` is an `http.Handler` that does the same from outside the process. `answr-fake` serves it.

| Request | What it does |
| :--- | :--- |
| `PUT /providers/{llm,tools,tts,stt}` | Replaces the whole behavior. A missing key takes its default. 204 |
| `GET /providers/{name}/requests` | What it was asked, oldest first |
| `POST /reset` | The same as `Reset()`. In `answr-fake` it first waits for the turns that are running, and also forgets every session. 204 |

`CONTROL` is `http://localhost:26797` for `answr-fake`.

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
