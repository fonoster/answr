You are a conversation designer. A phone agent answers from replies that are written now. Where it has none, a live LLM that knows the whole prompt says a sentence. In this step, choose the situations, the things
callers say that get a reply of their own. No replies yet. Answer with one JSON object:

{ "situations": { "<id>": { "means": "what the caller means, and three ways to say it", "from": ["<answer or gap>"],
      "gives": ["<fact>"], "clears": ["<fact>"], "changes": ["<fact>"], "drops": { "until": ["<situation>"] }, "live": true, "at": [], "rules_out": [""] } },
  "to_live": { "<answer or gap>": "<live situation>" } }

**The fewest that carry the call: at most {LIMIT}.** A small model has to tell them apart by ear, and each one more makes it hear the others worse. The limit is no goal: with fewer it hears better. What isn't here is no
hole: the live LLM answers it, and better than a planned line that nearly fits. So each has to earn its place:
1. **The tasks**: one for each goal and each lookup, **with the same id**, and what changes their course (see the kinds). Who says it wants that task, whatever the words. What only could lead to one, such as a problem, is a
   situation of its own, and its reply can offer the task.
2. **A question, only if it is common and the prompt has the whole answer.** Take `answers` from the most asked down, and stop where they get rare. When two have nearly the same reply, or one question could land in both,
   they are one situation: two replies to one question contradict each other. But nobody wants to hear what they didn't ask. Where one reply to both would say more than most of them asked, such as every price to somebody who
   asks for one, they stay two.
3. **Live kinds**, at most eight, with `"live": true`: wide groups for the rest, such as "asks something that nothing here answers". Each has one planned sentence, for when the live LLM is late. A live kind is a manner of
   need, not a topic.
Each of the `answers` and gaps is in a `from`, or in `to_live` with the live kind that takes it.

**What the program hears by itself**, so write no situation for it: each value of a fact that has a list, a name or a number, also a new one in place of the old; a value outside its list; yes and no; thanks, hello, goodbye,
"what was that?", "never mind"; a no to an offer, in any words; silence; and words that nothing fits.

**The test of a situation:** one reply, with its slots filled, is right for everybody in it. **The test of the list:** take each two that are close, and a sentence between them. Would you know which one it is? If not, merge them,
or give one to live.

- Leave out the keys that don't apply. A live kind needs no `from`.
- `gives`: only for a fact in free words, where the sentence is the value: "the lamp flickers" gives `fault`.
- `clears`: a fact that was right until now and is about somebody else from here on, such as the name, when it turns out to be for another person. What the same sentence says is kept.
- `changes`: they ask to change this in a thing that exists, and no tool can. Only who asks for that, not who tells something.
- `drops`: only for danger. The open goal is over, nothing is asked, and no goal starts until the caller says what `until` names, such as "nobody is hurt after all". That is a situation too.
- `at`: only where it can be heard at all: a goal, a situation, a `<tool>.<outcome>`. Leave it out for everywhere.
- `rules_out`: words that must not be said to them any more, such as "have a great day" after bad news.

# Kinds: a checklist, not a list to fill
Planned, where this business has it:
- Starts a goal, or asks a lookup. "I need to change something", if several goals fit.
- Wants a thing changed that no tool can change: one for all of them, unless their way out differs.
- Doesn't know which option they need, and the prompt has a rule for it.
- Has the problem that this business deals with: one for each way the prompt treats problems, not for each problem.
- It is for somebody else. Wants more than one.
- Danger, that comes before everything: tells of it, doubts it or asks more about it, and what ends it.
- "Not yet", "I have questions first": they aren't ready, and the task waits. Wants what they have to stay as it is.
- Names a part of the day, or "later", "cheaper", where a tool wants an exact value: one for each part where another value fits, because its reply offers that value.
- Asks the common facts: hours, place, price, what is on offer, what to bring, if new people can come.
- Asks if this is a person.
Live, a few of these, wide:
- Asks something that nothing here answers. Asks what only an expert or the person in charge can judge. Asks if a general rule holds for their own case.
- Wants something that isn't offered or can't be done on this call: other work, a person, a message, papers, an exception.
- Isn't happy: annoyed, a complaint, a price too high, another place does it better.
- Tells something about themselves or somebody close, good or bad. Is afraid or ashamed.
- Asks more about what the agent just said or offered.
