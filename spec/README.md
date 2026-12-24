# Answr formats, version 0.1 (draft)

| File | What it is | Written by |
| :--- | :--- | :--- |
| [`agent.md`](agent.md), [`agent.schema.json`](agent.schema.json) | The source: a prompt, tools and evals in YAML or JSON | A person |
| [`answr.md`](answr.md), [`answr.schema.json`](answr.schema.json) | The `.answr` bundle: the state machine and everything needed to run it | The compiler |

[`examples/dental`](../examples/dental) holds one agent in both forms. It was converted from the AoTVoiceAI prototype.
