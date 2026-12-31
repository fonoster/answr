# Serve an agent

`answr serve` answers as OpenAI does: chats over Chat Completions, and voice with the Realtime API. Any OpenAI client connects to
it. On this page, a call is one conversation, typed or spoken, and the caller is the person in it. **Your app runs the tools**, as with any LLM. To test an app against a server whose LLM and speech you script, use
[`answr-fake`](FAKES.md#run-it-as-a-server).

## Book a visit

You need Go, a C compiler and [uv](https://docs.astral.sh/uv/getting-started/installation/). The second command downloads the
matching model and ONNX Runtime, up to 349 MB, once:

```bash
git clone https://github.com/fonoster/answr && cd answr
go run ./cmd/answr setup
go run ./cmd/answr retrain examples/dental -o front-desk.answr
go run ./cmd/answr serve front-desk.answr
```
```console
Answr is running on http://127.0.0.1:26797, for this machine only

front-desk
  Chat              on, POST /v1/chat/completions
  Live LLM          off, backup lines only. It wants groq/openai/gpt-oss-20b: set GROQ_API_KEY to use it
  Speech to speech  off. It wants deepgram/flux-general-en-v1.5 and deepgram/aura-2-thalia-en: set DEEPGRAM_API_KEY to use it
```

**The start says what each agent has**, and what to do about the rest. It never asks a provider, which can cost money, so it says
"key not checked". What is off answers 503 with the code `unavailable`.

This is a chat app for it, with OpenAI's own library. Save it as `front_desk.py`, and run it with `uv run front_desk.py` in a second
terminal:

```python
# /// script
# dependencies = ["openai"]
# ///
import json
from openai import OpenAI

answr = OpenAI(base_url="http://127.0.0.1:26797/v1", api_key="unused")
visits, done = [], {}


def check_availability(day, time, **_):
    return {"outcome": "open"} if time != "09:00" else {"outcome": "taken", "fields": {"offer_day": day, "offer_time": "10:30"}}


def book_visit(**visit):
    visits.append(visit)
    return {"outcome": "booked"}


tools = {"check_availability": check_availability, "book_visit": book_visit}
offered = [{"type": "function", "function": {"name": name}} for name in tools]
messages, status = [], "open"
while status == "open":
    messages.append({"role": "user", "content": input("You:   ")})
    while messages[-1]["role"] != "assistant":
        reply = answr.chat.completions.create(model="front-desk", messages=messages, tools=offered)
        message, status = reply.choices[0].message, reply.answr["status"]
        messages.append(message.model_dump(exclude_none=True))
        if message.content:
            print("Agent:", message.content)
        for call in message.tool_calls or []:
            if call.id not in done:  # the same id is the same work, so it never books twice
                done[call.id] = tools[call.function.name](**json.loads(call.function.arguments))
            messages.append({"role": "tool", "tool_call_id": call.id, "content": json.dumps(done[call.id])})
print("Booked:", visits)
```
```text
You:   I want a checkup on Friday at nine
Agent: Sorry, that time is taken. The closest I have is Friday at ten thirty. Would that work?
You:   yes please
Agent: What's your first and last name?
You:   Ana Perez
Agent: So that's a checkup on Friday at ten thirty. Shall I book it?
You:   yes
Agent: You're all set for Friday at ten thirty. If you're new here, please come ten minutes early to fill in a form. Is there anything else I can help you with?
You:   no that's all, thanks
Agent: Thanks for calling. Have a great day!
Booked: [{'day': 'friday', 'name': 'Ana Perez', 'service': 'checkup', 'time': '10:30'}]
```

The words can change a little from one start of the server to the next. [What a tool sends back](../spec/agent.md#the-result-of-a-tool)
is up to the agent file, and [`ARCHITECTURE.md`](ARCHITECTURE.md#tools) has what goes over the wire.

### When a tool fails

Send any text that isn't a result, such as the error, or `{"outcome": "error"}`. The agent asks for the tool once more, with the same id,
and then says that it can't and goes on:

```text
Agent: One moment, please.
Agent: Sorry, I can't reach our system right now. Is there anything else I can help you with?
```

The log of the server has the reason for each try, without what the caller said:

```text
level=WARN msg="a tool failed" agent=front-desk session=chat-x7k2 call=c1 reason="tool \"check_availability\": the client says that it failed"
```

**A tool that you don't offer in `tools` fails at once**, so send the list with every request.

## Write a file

A file has more than one agent, the key that clients need, and those of the providers. The dental agent
asks for a model at [Groq](https://console.groq.com/keys), and for a recognizer and a voice at [Deepgram](https://console.deepgram.com), so this one needs a key from each. Stop the server, and write
`answr.yaml` next to the bundle:

```yaml
# answr.yaml
listen: 127.0.0.1:26797
apiKey: "${ANSWR_API_KEY}"

agents:
  front-desk: ./front-desk.answr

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

front-desk
  Chat              on, POST /v1/chat/completions
  Live LLM          groq/openai/gpt-oss-20b, key not checked
  Speech to speech  on, GET /v1/realtime
    STT             deepgram/flux-general-en-v1.5, key not checked
    TTS             deepgram/aura-2-thalia-en, key not checked
```

The fourth command prints the key, for the clients. In another terminal, set `ANSWR_API_KEY` to it:

```bash
curl localhost:26797/v1/chat/completions \
  -H "Authorization: Bearer $ANSWR_API_KEY" -H "Content-Type: application/json" \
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
- For chat only, take `speech.json` out of the directory of the agent, or leave out `call.stt`.

### Knowledge of your own

Answr has no knowledge base. Look it up in your app, and send what you find as a `system` message, or as `instructions` over audio. The live LLM
gets it as it is. [More about it](ARCHITECTURE.md#knowledge).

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
- **Which call:** `analysis[0].body.session` is your `Answr-Session`. Without one, and over audio, Answr makes an id.
- **Answer with any 2xx**, within 10 seconds. On a 408, a 429, a 5xx or no answer Answr tries again after 1, 5 and 30 seconds. Any
  other status is final, a redirect too.
- **A record can be lost:** after the last try, when 1000 others are waiting, or when the process dies. The log then has its `uuid`
  and the reason, except when the process dies, and never what was said. No reply waits for a record.

### Without a file

`answr serve <bundle>` serves one agent on `127.0.0.1:26797`, without a key. Its name is the last part of its path, without
`.answr`. The port spells ANSWR on a phone keypad. To use another, [write a file](#write-a-file) with `listen`, such as
`listen: 127.0.0.1:9000`.

With a bundle, an `answr.yaml` isn't read. The key of the live LLM comes from
`OPENAI_API_KEY`, `GEMINI_API_KEY` or `GROQ_API_KEY`, and those of speech from `DEEPGRAM_API_KEY` and `ELEVENLABS_API_KEY`. Without
them the server starts anyway, with backup lines or text only, and says which key is missing.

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
- **Run each tool call id once.** The same id can come again, and it is the same work.
- **Read [`answr.status`](FAKES.md#read-answrstatus)** to know when the conversation is over: close the chat, or hang up.
- **An app that cuts or changes the history, or leaves the tool calls out of it,** sends an `Answr-Session`, a new one for each call. Otherwise Answr knows the call by its
  conversation, and starts over when it isn't sure.

[Connect Pipecat](PIPECAT.md) has a bot that does it.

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

The log goes to stderr: tools that failed, live LLMs that failed, turns that failed, fields that were ignored, words of a
caller that came more than 2 seconds late, and the `Answr-Session` of each. It never has a key, a secret, or what a caller said. So don't put a caller's name or number in
`Answr-Session`.

This line means that the recognizer, or the network to it, is slow, and not the agent. A call has at most one:

```text
level=WARN msg="the caller's words come late" agent=front-desk session=rt-1 late=2.5s
```
