# The server file: `answr.yaml`

The configuration of `answr serve`, in YAML or JSON. `ParseServer` reads it, and
[`server.schema.json`](server.schema.json) describes it once its variables are filled in.

```yaml
# answr.yaml
listen: 0.0.0.0:26797
apiKey: "${ANSWR_API_KEY}"

agents:
  front-desk: ./agents/front-desk.answr
  billing: ./agents/billing.answr

llm:
  enabled: true

providers:
  groq: { apiKey: "${GROQ_API_KEY}" }
  our-llama: { type: openai, baseUrl: "http://10.0.0.5:11434/v1" }

secrets:
  clinic: "Bearer ${CLINIC_TOKEN}"

records:
  url: https://example.com/answr-records
  key: "${RECORDS_KEY}"
```

| Key | Needed | What |
| :--- | :--- | :--- |
| `listen` | no | `host:port`, with a port up to 65535. Default `127.0.0.1:26797` |
| `apiKey` | no | A secret. What clients send as `Authorization: Bearer` |
| `agents` | yes | A name and its bundle, one or more. A name has 1 to 64 letters, digits, `.`, `_` or `-`. A relative path starts at the directory of the file |
| `llm.enabled` | no | Chat Completions. A mode that isn't there is off |
| `providers` | no | How to reach the models that agents ask for. See [providers](#providers) |
| `secrets` | no | What each `secret://name` of an [agent file](agent.md) is |
| `records` | no | Where the [record](answr.md#call-records) of each call is sent. Without it none is kept |
| `records.url` | yes, in `records` | An `https` address. `http` is only for this machine: `localhost` or a loopback IP. A user or a password in it is refused |
| `records.key` | no | A secret. What the receiver gets as `Authorization: Bearer` |

Any other key is an error. So is `speechToSpeech`: an agent with `call.stt` and `call.voice` takes audio without it.

## Providers

The name is what `call.llm` of an [agent file](agent.md) starts with: `groq/openai/gpt-oss-20b` asks `groq`. So do `call.stt` and `call.voice`. It has lowercase
letters, digits and `-`.

| Name | Keys |
| :--- | :--- |
| `openai`, `gemini`, `groq`, `anthropic` for `answr compile`, and `deepgram`, `elevenlabs` for speech | `apiKey`, required. Answr knows the address, so `baseUrl` is refused |
| One of your own | `type: openai` and `baseUrl`, required: a server that speaks OpenAI's Chat Completions. `apiKey` is optional |

`answr serve` ignores `anthropic`, even when its key is unset: no agent can ask it during a call.

## References

They are the same as in Routr and Roomr.

| Written | Gives |
| :--- | :--- |
| `${NAME}` | The environment variable, anywhere in a value: `"Bearer ${TOKEN}"`. Unset or empty is an error |
| `${NAME:-default}` | The default when the variable is unset or empty. `${NAME:-}` gives an empty text |
| `secret://env/NAME` | The variable, as the whole value. Only in a secret |
| `secret://file/<path>` | A file, as the whole value. Only in a secret. The path is absolute: `secret://file/run/secrets/key` is `/run/secrets/key`, and on Windows `secret://file/C:/run/key` is `C:/run/key`. One line break at its end is dropped. It has to be a regular file of at most 1 MiB |

- Variables are filled in after the YAML is read, so a value with `:` or `#` can't change the file. Keys aren't filled in.
- A value that had a reference gets the type of what comes out: `enabled: "${LLM}"` works with `LLM=true`.
- What comes out isn't filled in again. Only a secret goes one step further: when the whole value comes out as
  `secret://env/NAME` or `secret://file/<path>`, that reference is read. Any other text with a `$` stays as it is.

## Secrets

`apiKey`, also that of a provider, `records.key` and the values of `secrets` are secrets. Reading the file only checks how they are written. Their values are read
later, by `providers/secret`, and no error shows one.

- A secret needs a reference. A key written in the file is an error, and so is a default: `${NAME:-default}`. Routr and Roomr
  allow both.
- A secret that turns out empty is an error, so a forgotten variable never means "no key".
- `secret://k8s/...`, which Routr and Roomr know, isn't supported yet.
