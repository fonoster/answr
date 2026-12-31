# About Answr

## What the prototype showed

We tested the idea in a [prototype](https://github.com/psanders/AoTVoiceAI), with one dental agent and a small number of
simulated calls, in text and over audio. It was much faster and cheaper. It also **completed fewer calls**.

| | Compiled | Usual pipeline |
| :--- | ---: | ---: |
| Wait before the agent is heard, median | 0.57 s | 2.12 s |
| LLM and speech cost per audio call | $0.0004 | $0.043 |
| Calls completed, text (24 each) | **75%** | **96%** |
| Calls completed, audio (8 each) | **38%** | **88%** |

Closing that gap is the main job here. Not yet: the same comparison for the
[benchmark agents](ARCHITECTURE.md#benchmark-agents), in English and Spanish.

## The family

Answr is part of [Fonoster](https://github.com/fonoster/fonoster), and is built to be used on its own.
In a phone call, [Routr](https://github.com/fonoster/routr) routes it, [Roomr](https://github.com/fonoster/roomr) carries the audio,
and Answr knows what to say. A chat needs only Answr.

## Thanks

Thank you to Kelsey Hightower for the inspiration. The talk
[Zero Token Architecture](https://www.youtube.com/watch?v=WtPoI8jrBLs) makes the case for inferring once and running the
result everywhere, as reliable, deterministic code. Answr applies that idea to conversations, by voice and in chat: the LLM does
its work before they begin, and a live one answers only what is off the map.
