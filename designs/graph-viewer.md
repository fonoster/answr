# Graph viewer (parked)

A live window that shows a `.answr` graph while an agent drives it over MCP, as Nib does for designs. Parked on 2026-12-24:
no code, and no work until the maintainer picks it up. The design is `graph-viewer.nib`. The agent in it is the real dental one; the
calls and the previous compile are invented.

| View | Question |
| :--- | :--- |
| Map | What can this agent do? |
| Flow | What happens when a time is taken? Where is this call right now? |
| Call | Why did it say that? |
| Changes | What changed since the last compile? |

**Recommended when it resumes:** Flow and Call first, and read-only. Fixes go through the prompt and evals, not the bundle.

**Limits:** Map holds about 5 tasks or 40 answers, Flow about 7 steps, Call about 8 turns. Beyond that they need search,
collapsing and scrolling.

**MCP tools, first draft:** `open_bundle`, `get_overview`, `find`, `read`, `show`, `highlight`, `load_call`, `go_to_turn`,
`follow_call`, `compare`, `get_screenshot`.

**What the format would need:** a call trace, a link from each line to the part of the prompt behind it, groups of answers,
and a list of what is recorded and what is live.

**Open:** a Mac app like Nib or a page served by `answr`, and its name.
