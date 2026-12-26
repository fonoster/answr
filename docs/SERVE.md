# Serve an agent

`answr serve` answers calls over HTTP, as OpenAI's Chat Completions, and calls the real services of its agents. To test an app
without any service, use [`answr-fake`](FAKES.md#run-it-as-a-server).

A sentence that the agent has no answer for goes to [a live LLM](#a-live-llm). Your app brings the voice, or
sends [audio](#calls-over-audio).

## Book a visit

The dental agent of this repository comes with a small booking service, the clinic, that keeps its visits in memory. You need
Go, a C compiler, `curl` and `jq`. The last command downloads the matching model and ONNX Runtime, up to 349 MB, once:

```bash
git clone https://github.com/fonoster/answr && cd answr
go run ./cmd/answr setup
```

Start the clinic in one terminal, and leave it there:

```bash
go run ./examples/dental/clinic
```
```console
the clinic listens on 127.0.0.1:8099
```

Make the bundle and serve it in a second one, also in the `answr` folder:

```bash
go run ./cmd/answr retrain examples/dental -o front-desk.answr
go run ./cmd/answr serve front-desk.answr
```
```console
Answr is running on http://127.0.0.1:26797, for this machine only
agents: front-desk
Chat Completions: POST /v1/chat/completions
off the map: backup lines only. front-desk wants groq/openai/gpt-oss-20b: set GROQ_API_KEY to use it
speech: text only. front-desk wants deepgram/flux-general-en-v1.5 and deepgram/aura-2-thalia-en: set DEEPGRAM_API_KEY to use it
```

Call it from a third one. An app picks a new `Answr-Session` for each call, and sends **the whole conversation** each time:

```bash
call() { session=$1; talk='[]'; }
say() {
  talk=$(jq -c --arg text "$1" '. + [{role: "user", content: $text}]' <<< "$talk")
  answer=$(jq '{model: "front-desk", messages: .}' <<< "$talk" |
    curl -s localhost:26797/v1/chat/completions -H "Content-Type: application/json" \
      -H "Authorization: Bearer $ANSWR_API_KEY" -H "Answr-Session: $session" -d @-)
  talk=$(jq -c --argjson answer "$answer" '. + [$answer.choices[0].message | {role, content}]' <<< "$talk")
  jq -r '"\(.answr.status): \(.choices[0].message.content)"' <<< "$answer"
}
call call-1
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

The words can change a little from one start of the server to the next. The clinic has the visit:

```console
booked: checkup, friday at 10:30, Ana Perez
```

A second call finds it and cancels it:

```bash
call call-2
say "Can I cancel my appointment? It's under Ana Perez"
say "yes please"
say "bye"
```
```text
open: I found your checkup. Your visit is on Friday at ten thirty. Shall I cancel it?
open: Okay, your visit is canceled. Is there anything else I can help you with?
ended: Thanks for calling. Have a great day!
```
```console
canceled: checkup, friday at 10:30, Ana Perez
```

### When a service is down

Stop the clinic with Ctrl-C, and call again:

```bash
call call-3
say "I want a checkup on Friday at nine"
```
```text
open: One moment, please. Sorry, I can't reach our system right now. Is there anything else I can help you with?
```

The agent tries twice, says that it can't, and goes on. The log of the server has the reason for each try, without what the
caller said:

```text
level=WARN msg="a tool failed" agent=front-desk session=call-3 call=c1 reason="tool \"check_availability\": dial tcp 127.0.0.1:8099: connect: connection refused"
```

## Write a file

A file has more than one agent, the key that clients need, the live LLMs, and the secrets of the services. The dental agent
asks for a model at [Groq](https://console.groq.com/keys), and for a recognizer and a voice at [Deepgram](https://console.deepgram.com), so this one needs a key from each. Stop the server, and write
`answr.yaml` next to the bundle:

```yaml
# answr.yaml
listen: 127.0.0.1:26797
apiKey: "${ANSWR_API_KEY}"

agents:
  front-desk: ./front-desk.answr

llm:
  enabled: true

providers:
  groq: { apiKey: "${GROQ_API_KEY}" }
  deepgram: { apiKey: "${DEEPGRAM_API_KEY}" }
```
```bash
export GROQ_API_KEY=...
export DEEPGRAM_API_KEY=...
export ANSWR_API_KEY=$(openssl rand -hex 32)
echo "$ANSWR_API_KEY"
go run ./cmd/answr serve
```
```console
Answr is running on http://127.0.0.1:26797, clients need the key
agents: front-desk
Chat Completions: POST /v1/chat/completions
off the map: front-desk asks groq/openai/gpt-oss-20b
speech: on, GET /v1/realtime. front-desk hears with deepgram/flux-general-en-v1.5 and speaks with deepgram/aura-2-thalia-en
```

The fourth command prints the key, for the clients. In another terminal, set `ANSWR_API_KEY` to it:

```bash
curl localhost:26797/v1/chat/completions \
  -H "Authorization: Bearer $ANSWR_API_KEY" -H "Content-Type: application/json" -H "Answr-Session: call-4" \
  -d '{"model": "front-desk", "messages": [{"role": "user", "content": "How much is a checkup?"}]}'
```

[`spec/server.md`](../spec/server.md) has every key of the file. `--config <file>` reads another one. Every mistake is
found at the start, before the model loads, and stops the server.

### A live LLM

An agent picks its model in `call.llm`, as `provider/model`, and it goes in the bundle as
[`live.json`](../spec/answr.md#the-live-llm). `providers` says how to reach it:

```yaml
providers:
  openai: { apiKey: "${OPENAI_API_KEY}" }
  gemini: { apiKey: "${GEMINI_API_KEY}" }
  groq: { apiKey: "${GROQ_API_KEY}" }
  our-llama: { type: openai, baseUrl: "http://10.0.0.5:11434/v1" }   # apiKey is optional here
```

- **Any server that speaks OpenAI's Chat Completions works** under a name of your own, such as `our-llama/llama-3.3`. Only
  OpenAI, Gemini and Groq are tested, and so far only against a fake.
- **Not every model of OpenAI takes tools there**, and a live turn needs one. See
  [which do](ARCHITECTURE.md#which-speech-and-models-to-use).
- A provider that isn't in the file, or a key that is missing, stops the server. Nothing asks a provider at the start, so a
  wrong key or model shows up in the log of the first live turn.
- When the model fails, or takes more than 8 seconds, the caller gets the backup line. The log says why:
  ```text
  level=WARN msg="the live LLM failed" agent=front-desk session=call-4 provider=groq kind=auth status=401 request=req_1
  ```
- **What callers say goes to that provider**, with the values that the agent has so far, such as a name.
- For backup lines only, leave out `call.llm`. `retrain` doesn't read `agent.yaml` yet, so take `live.json` out of the
  directory of the agent.

### Calls over audio

An app can send the caller's audio and play the agent's, over a WebSocket at `/v1/realtime?model=front-desk`, with the same key. The
[events](ARCHITECTURE.md#speech-interface) are those of OpenAI's Realtime API: send `response.create` when you can play sound, and
the agent greets. The agent picks `call.stt` and `call.voice`,
which go in the bundle as [`speech.json`](../spec/answr.md#the-recognizer-and-the-voice). `providers` has the keys:

```yaml
providers:
  deepgram: { apiKey: "${DEEPGRAM_API_KEY}" }
  elevenlabs: { apiKey: "${ELEVENLABS_API_KEY}" }   # only if your agent hears or speaks with it
```

- **Answr hears with a Flux model of Deepgram**, such as `deepgram/flux-general-en-v1.5`, **or a realtime model of ElevenLabs**, such as
  `elevenlabs/scribe_v3_live`. It speaks with a voice of either, and any recognizer goes with any voice. So far all of
  this is only tested against a fake, hearing with ElevenLabs too.
- A provider that isn't in the file, or a key that is missing, stops the server, as for the live LLM. **The audio of the caller goes to
  the one that hears**, and what the agent says goes to the one with the voice.
- **What was recorded by `answr compile --paid` plays from the bundle**, and doesn't ask the voice. The rest is spoken live.
- **An agent with recordings in a voice that Answr can't ask for more**, as the ready-made dental one, plays those. What isn't
  recorded counts as a voice that failed: the agent says that it can't, and the call goes on.
- For text only, take `speech.json` out of the directory of the agent, or leave out `call.stt`.

### A service with a key

The agent file names a secret, and `answr.yaml` says what it is. A header is one whole secret, `Bearer` included:

```yaml
# agent.yaml, in a tool
http:
  method: POST
  url: https://clinic.example/book_visit
  headers: { Authorization: secret://clinic }
```
```yaml
# answr.yaml
secrets:
  clinic: "Bearer ${CLINIC_TOKEN}"
```

`answr compile` puts it in the bundle. `retrain` reads `graph.json` instead, so write the same `http` there.

### Call records

Answr can send the record of each call to an address of yours, as a [vCon](../spec/answr.md#call-records): what each one said, and
every step and tool call behind it. **It has everything the caller said, names included.** Without `records` in the file, nothing is
kept or sent.

```yaml
records:
  url: https://example.com/answr-records   # http only for this machine
  key: "${RECORDS_KEY}"                     # optional
```

What receives it gets a POST with `Authorization: Bearer <key>` and the vCon as its body, of the type `application/vcon`. To see
one, run this with Python and `url: http://127.0.0.1:9000`:

```python
import http.server, json

class Records(http.server.BaseHTTPRequestHandler):
    def do_POST(self):
        vcon = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        with open(vcon["uuid"] + ".json", "w") as f:  # the same record can come twice, with the same uuid
            json.dump(vcon, f, indent=2)
        self.send_response(204)
        self.end_headers()

http.server.HTTPServer(("127.0.0.1", 9000), Records).serve_forever()
```

- **When:** the agent ends the call or hands it off, or it fails. A call over audio also when the caller leaves, and one in Chat Completions
  1 hour after its last request. Stopping the server sends those of the calls that are open.
- **Did it end?** `analysis[0].body.status` is `ended`, `handoff`, `failed`, or `open` when the agent didn't end it.
- **Which call:** `analysis[0].body.session` starts with your `Answr-Session`, followed by `-` and 8 letters or digits. A call over audio has its own id.
- **Answer with any 2xx**, within 10 seconds. On a 408, a 429, a 5xx or no answer Answr tries again after 1, 5 and 30 seconds. Any
  other status is final, a redirect too.
- **A record can be lost:** after the last try, when 1000 others are waiting, or when the process dies. The log then has its `uuid`
  and the reason, except when the process dies, and never what was said. No reply waits for a record.

### Without a file

`answr serve <bundle>` serves one agent on `127.0.0.1:26797`, without a key. Its name is the last part of its path, without
`.answr`. The port spells ANSWR on a phone keypad. To use another, [write a file](#write-a-file) with `listen`, such as
`listen: 127.0.0.1:9000`.

With a bundle, an `answr.yaml` isn't read, so a tool that needs a secret can't be called. The key of the live LLM comes from
`OPENAI_API_KEY`, `GEMINI_API_KEY` or `GROQ_API_KEY`, and those of speech from `DEEPGRAM_API_KEY` and `ELEVENLABS_API_KEY`. Without
them the server starts anyway, with backup lines or text only, and says which key is missing. A ready-made agent with recordings
needs none, so for that one the start is shorter until you set a key.

**With an `<agent>-tools.json` next to `<agent>.answr`, the tools are fake**: they answer [what the file says](FAKES.md#tools), and no
real service is called. The start says so. If a tool has an `http` of its own, it refuses to start: take the file or the `http` away. The ready-made agents have one. An `answr.yaml` doesn't use it.

### A tool that can't be called

A tool without `http`, or without its secret when there is no file, doesn't stop the server. The log says so at the start.
When a call needs it, nothing is sent and the agent says its error line:

```text
level=WARN msg="a tool can't be called" agent=front-desk reason="tool \"book_visit\": it has no http"
```

## Who can call it

| | With `apiKey` | Without it |
| :--- | :--- | :--- |
| Listens on | Any address | This machine only. Any other address is an error, and the server doesn't start |
| A request needs | `Authorization: Bearer <key>`, for every path. Otherwise a 401 `invalid_api_key` | Nothing |
| A web page of another site | Needs the key | A 403 `forbidden_origin`, so that no page you open can book through your own machine |

**Whoever has the key can use every agent.** Keep it on your server, and never in a web page or a mobile app.

**There is no TLS.** On a network, put a proxy that has it in front, such as Caddy, and let the server listen on
`127.0.0.1`. Keep the `apiKey`: the proxy makes every request look local.

```text
answr.example.com {
  reverse_proxy 127.0.0.1:26797
}
```

## What an app has to do

- **Send back the words that it got**, in the `assistant` messages. It is how Answr knows
  [which answers the caller heard](ARCHITECTURE.md#llm-interface). An app that changes them hears each question again.
- **Keep its own fillers generic**, such as "One moment, please.". One with the agent's words counts as proof that the caller
  heard the answer.
- **Use a new `Answr-Session` for each call**, and read [`answr.status`](FAKES.md#read-answrstatus) to know when to hang up.

[Connect Pipecat](PIPECAT.md) has a bot that does all three.

## Stop it

Ctrl-C or SIGTERM. The server takes no new connection, and the turns that are running end first, so a booking isn't cut
halfway. Calls over audio end at once, and a booking that was sent still gets its answer. After 20 seconds it stops anyway, says how many turns it cut, and exits with 1. The [records](#call-records) that wait are sent in the same time, or in 5 seconds more when a turn used it up. A second Ctrl-C stops it at once.

**A restart forgets the calls that are open.** Their next sentence starts from the beginning, and nothing is booked without a new
yes. The last line of the log says how many there were:

```text
level=INFO msg="stopped with 2 open calls"
```

| Exit code | |
| :--- | :--- |
| 0 | It was stopped |
| 1 | An error, or turns that were cut |
| 2 | A mistake in the arguments |

## What is logged

The log goes to stderr: tools that can't be called or that failed, live LLMs that failed, turns that failed, fields that were ignored, words of a
caller that came more than 2 seconds late, and the `Answr-Session` of each. It never has a key, a secret, or what a caller said. So don't put a caller's name or number in
`Answr-Session`.

This line means that the recognizer, or the network to it, is slow, and not the agent. A call has at most one:

```text
level=WARN msg="the caller's words come late" agent=front-desk session=rt-1 late=2.5s
```
