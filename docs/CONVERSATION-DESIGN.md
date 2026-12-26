# How a good phone conversation works

What conversation designers and people who study calls have found, and what Answr does with it. The compiler's conversation
designer, [`compiler/prompts/replies.md`](../compiler/prompts/replies.md), is written from this page. Read on 2026-12-25.

**[J]** marks our own judgment. Everything else is in the source that is linked, and some of those we could only read in part:
see [what we didn't read](#what-we-didnt-read).

## What changes most for Answr

1. **After a failure, move on. Don't ask for the same thing again.** In 2005, Bohus and Rudnicky compared ten ways to recover in a
   system that books rooms. Going on with another question worked 64% of the time, help with examples 59%, asking to rephrase
   49%, and asking to repeat 34%. "Sorry, I didn't catch that" alone (their `Notify`) worked 36%.
   [Paper](https://aclanthology.org/2005.sigdial-1.14/). They warn that this may not carry over to other tasks.
   *Answr:* `common.not_understood` twice and then a goodbye is close to the worst of these. Each failure in a row gets other help.
2. **Give options.** 203 people compared eight ways in which a chatbot can recover. Offering options won against each other one.
   When the first repair had failed, passing them to a person rose to second place.
   [Ashktorab et al., 2019](https://mohitjaindr.github.io/pdfs/c25-chi-2019.pdf). It was text, with scenarios about shopping and
   the like, and some found options less natural.
   *Answr:* the second failure names two or three things that fit this moment, in a sentence and not as a menu.
3. **When you can't, say at once what you can.** In 447 calls to three GP practices, callers had to push when the receptionist
   turned a request down and offered nothing else, or let the call end without saying what comes next. The practices where they
   pushed more had less satisfied patients. The better receptionists gave an alternative right away.
   [Summary of Stokoe, Sikveland and Symonds, 2016](https://sciencedaily.com/releases/2016/08/160818090152.htm).
   *Answr:* a refusal is never a whole answer, and a finished task ends with what happens next.
4. **A closing is an opening too.** People don't stop, they agree to stop. One of them passes, with a "well" or an "okay" at the
   end of a topic, and the other can still bring up something new.
   [Schegloff and Sacks, 1973](https://conversationanalysis.org/mp-files/opening-up-closings.pdf).
   *Answr:* **[J]** "Anything else?" after every answer sounds pushy because it proposes to close when no topic is over. The answer
   alone, and then silence, is that pass. Offer help once, after a task.
5. **The most specific question wins.** In twelve languages, people who have trouble understanding choose the most specific
   repair that they can: they show what they did get. [Dingemanse et al., 2015](https://pmc.ncbi.nlm.nih.gov/articles/PMC4573759).
   *Answr:* at an open question, the repair is about that question: "Any weekday is fine", and then the question. The runtime knows
   the step, so each important one can have its own.
6. **Confirm by going on, and ask only before what is hard to undo.** Google's guide confirms most things in passing, and explicitly only what is costly to
   get wrong or can't be undone. [Google, confirmations](https://developers.google.com/assistant/conversation-design/confirmations).
   Amazon says the same. [Alexa, design principles](https://developer.amazon.com/en-US/alexa/alexa-haus/design-principles).
   *Answr:* the next line carries the value ("Friday at ten is open") and only a write gets a `confirm`.
7. **First work out who is speaking.** Google's guide writes a short persona before any line, so that all of them sound like
   one character, and says that the aim isn't to pass for a human.
   [Google, persona](https://developers.google.com/assistant/conversation-design/create-a-persona).
   *Answr:* the designer writes down who it is and a few sample calls before the lines.
8. **Don't act friendly, be useful.** Stokoe's advice on calls to strangers is to stop "building rapport": scripted small talk
   sounds like a manual. [The Psychologist](https://www.bps.org.uk/psychologist/how-talk-so-people-listen).
   *Answr:* warmth is in how fast and how exactly it helps. Small talk gets one short, real reply, and no speech.
9. **Upset callers get one sentence about them, and then help.** On a helpline, call takers said what the caller must be feeling, carefully: "this must be
   difficult for you", or gave them time. [Hepburn and Potter, 2023](https://www.frontiersin.org/articles/10.3389/fpsyg.2023.1236148/full).
   Call center guides add: never "calm down", and never a promise only to smooth things over.
   [RingCentral](https://www.ringcentral.com/gb/en/blog/angry-phone-call-techniques-to-handle-an-angry-caller/), a vendor's advice and no study.
10. **Plan the turns that aren't tasks.** Rasa ships a default for each: clarify, can't handle, small talk, a person please, repeat,
    correct, interrupted, done. [Rasa patterns](https://www.rasa.com/docs/reference/primitives/patterns).
    *Answr:* they are `answer` intents that the designer adds, in the words of this agent. See [the list](#which-intents-an-agent-gets).

## The questions

### Acknowledge without parroting

- "Okay", "sure" and "got it" show that the caller was heard. Vary them, and leave some out, or they sound mechanical. After a no,
  "okay" or "no problem" fits, and "sure" or "got it" doesn't: it sounds as if they had said yes.
  [Google, acknowledgements](https://developers.google.com/assistant/conversation-design/acknowledgements)
- **[J]** The best acknowledgement is a next step that could only follow from what was said. A line that follows a detail needs no
  "Great!" and doesn't say the detail back, unless it could have been misheard.
- **[J]** A recorded line is played whatever the caller said before it. So "Great!" may follow bad news. Leave out what depends on
  their mood, except in a line that only plays then.

### Ask, or be silent

- End a turn with one clear question when you need something, and never talk on after it.
  [Google, learn about conversation](https://developers.google.com/assistant/conversation-design/learn-about-conversation)
- Don't ask what you can't handle the answer to. Wide questions suit what people know well, narrow ones suit the unfamiliar and
  what comes after an error. [Google, questions](https://developers.google.com/assistant/conversation-design/questions)
- An answer gives the core and stops. More only when it matters to that question.
  [Google, informational statements](https://developers.google.com/assistant/conversation-design/informational-statements)
- **[J]** So: a question while a task is open, or when the request is unclear. Otherwise none.

### Close

- Say what was done, then what comes next. When the caller signals the end, stop: no more offers.
  [Google, endings](https://developers.google.com/assistant/conversation-design/endings)
- "That's it", "thanks" and "I'm done" are ways to say goodbye, and not errors (same guide as above).
- **Timing matters more than words.** In 407 visits to a doctor, asking about other concerns brought up something new more often
  early than late. [Robinson, Tate and Heritage, 2016](https://escholarship.org/uc/item/6qx4080r). An
  older trial found that "something else" got far more out of patients than "anything else", and a later one in Britain
  [didn't clearly repeat it](https://eprints.soton.ac.uk/418659). So we don't build on the word.

### Repair, step by step

| Failure in a row | What to do | Why |
| :--- | :--- | :--- |
| 1 | Short and light, then the question in other words | Long explanations dwell on the error ([Google](https://developers.google.com/assistant/conversation-design/errors)) |
| 2 | Help: options or an example that fit this question | Findings 1 and 2 |
| 3 | Say plainly what you can do here, and any other way that the prompt gives | Finding 3 |
| 4 | End kindly, or pass the call on if the agent can | Google and Amazon stop after a few |

- **Never the same words twice**: in one study, a repeated "Oh, my mistake" lost its sincerity the second time.
  [Pearl, 2002](https://www.ida.liu.se/~arnjo82/chi-ws-02/papers/pearl.doc)
- **Never blame the caller, or state a cause that you don't know.** Few apologies.
  [Alexa, errors](https://developer.amazon.com/en-US/alexa/alexa-haus/patterns-and-components/patterns-errors),
  [Google, apologies](https://developers.google.com/assistant/conversation-design/apologies)
- **[J] The line has to be true in both cases.** Off the map there are words that were heard badly, and clear requests that the agent
  has no reply for. "I didn't hear you" is false for the second. "I'm not sure I followed" is true for both.

### Clarify, or just act

- When a request can mean two things, ask which, with both in the question. Don't guess.
  [Pearl, in UXmatters](http://www.uxmatters.com/mt/archives/2018/01/designing-voice-user-interfaces.php)
- **[J]** Act when a wrong guess is cheap and the caller can correct it in the next turn: starting a task, or looking something up.
  Ask when the two meanings lead to different writes, such as move or cancel.
- **[J]** Never ask what the call has already answered.

### Vary the words

- Two to five wordings for the few lines that are heard often, with the order of the call unchanged. Contractions, short phrases, one
  breath. [Alexa, five benchmarks](https://developer.amazon.com/en-US/blogs/alexa/alexa-skills-kit/2019/08/five-benchmarks-for-writing-dialog-that-sounds-great-to-alexa-customers)
- **[J]** All wordings come from one person: same warmth, same level of formality. Vary how it begins and how it is built, and not by
  rare synonyms. A line that is said once per call needs none.

### Say the right amount

Grice's maxims, as Google's guide applies them: true, enough and no more, relevant, clear.
[Learn about conversation](https://developers.google.com/assistant/conversation-design/learn-about-conversation).
**[J]** For a recording, that gives one test: said alone, right after the caller's words, does it answer them?

## Which intents an agent gets

The program has yes, no, thanks, goodbye, hello, "repeat that", "never mind" and "hold on". The designer writes the others, in the words of
the agent, or leaves them out. Nothing of this is a list in the code.

**How many of nine tools ship it**, by default or as something to add: Dialogflow CX and ES, Rasa CALM, Lex, Alexa, IBM watsonx, Copilot
Studio, Microsoft's chat pack for bots, and Botpress 12. It is "at least", since not every list could be read in full.

| The caller | Tools | An agent has it | The reply |
| :--- | ---: | :--- | :--- |
| Is this a robot? Who is this? | 4 | always | Says plainly that it is an automated assistant, and of whom |
| A real person, please | 3 | always | Whether it can. If not, says so once, and what it can do now |
| What can you do? | 5 | always | Two or three things, in one sentence |
| Is vague: "it's about my booking" | 3 | always | A question that names the choices, and stays open |
| Is upset, or complains | 3 | always | One sentence that fits any cause, then what can be done here. Never a promise |
| What do you mean? Why do you need that? | 1 | always | What the question is for |
| What a person would drop everything for: pain, locked out | 0 | always **[J]** | That it was heard, then the fastest help that the prompt gives |
| Asks how you are | 6, as small talk | if callers of the place do | A short reply in kind |
| Chats and jokes | 6 | never | It has no topic, so the model can't learn it: 10% of the kept-out sentences were understood. Repair has to fit it |
| Can't decide | 0 | if there is a choice to make | A fact from the prompt that helps to choose |
| Has the wrong number | 0 | if it happens there | Says whose number it is |
| Asks what the prompt says nothing about | 0 | four at most | That it isn't known here, and the nearest thing that is |
| That's not what I said | 3 | never | It is a no, and the program has it |
| Insults, praise, "I love you", riddles | 3 | never | Off the map, or upset |
| Something that a task could answer: "when is my visit?" | | never | It belongs to the task |

Sources: [CX prebuilt agents](https://docs.cloud.google.com/dialogflow/cx/docs/concept/agents-prebuilt),
[ES small talk](https://docs.cloud.google.com/dialogflow/es/docs/agents-small-talk),
[Rasa's patterns](https://www.rasa.com/docs/reference/primitives/patterns.md),
[Lex](https://docs.aws.amazon.com/lexv2/latest/dg/built-in-intents.html),
[Alexa](https://developer.amazon.com/en-US/docs/alexa/custom-skills/standard-built-in-intents.html),
[Copilot Studio](https://learn.microsoft.com/en-us/microsoft-copilot-studio/authoring-system-topics),
[Microsoft's chat pack](https://github.com/microsoft/botframework-cli/blob/main/packages/qnamaker/docs/chit-chat-dataset.md) and
[Botpress 12](https://github.com/botpress/v12/tree/master/modules/builtin/src/bot-templates/small-talk/qna). IBM's names are from
[a file with test results](https://github.com/IBM-DSE/Watson-Assistant-Testing-Tools/tree/HEAD/K-Fold%20testing/results).

**Each intent has a price, and the number of them counts more than which ones.** We gave the dental agent 21 more, and looked at 396 sentences
kept out of training, for the intents that it had before. The matching model was the real one.

| | Right | Missed | Wrong |
| :--- | ---: | ---: | ---: |
| Before | 322 | 63 | 11 |
| With 21 more | 282 | 101 | 13 |
| Before, with the thresholds held at 0.45 and 0.50 | 335 | 43 | 18 |
| With 21 more, with the same thresholds | 323 | 52 | 21 |

- With the thresholds held, one more intent alone never cost anything (4 to 9 more were right), and leaving one of the 21 out changed 3 at
  most. Much of the loss came with the thresholds that training chooses when there are more intents.
- With all 21, 3 of the 44 scripted calls failed. Without four that overlapped with a task or with a no, all 44 passed.
- **Near twins fail most.** What another reply already says, or almost, is taken for it: "other treatments" was understood 38% of the time,
  and mostly taken for the draft's "medical advice". So twins are one intent with one reply.
- So the prompt has a limit of ten, and says what to group.
- This is one agent, and the sentences to check come from the same writer as those to train on.

**What the designer takes from the agent's prompt, and what is a default.** From the prompt: every fact, limit, style and order, what to do
with an emergency or an angry caller, whom to hand over to, and what not to talk about. When it says nothing, the default is the table
above, four steps of repair, one offer of more help after a task, and to say that it is automated when asked. **[J]**

**A vague request gets a question that stays open.** An answer that asks something is forgotten with the caller's next sentence: "Do you
want to move it, or cancel it?", "I don't know, my husband made it", "What can I do for you?". So the designer writes it as a flow with one
question. In a test it kept the subject through that sentence, through a "yes" and through a question about parking.

**How often the others let a caller fail**: Copilot Studio asks to rephrase
[at most twice](https://learn.microsoft.com/en-us/microsoft-copilot-studio/authoring-system-fallback-topic) and then hands over, IBM
[three times](https://github.com/ibm-cloud-docs/watson-assistant/blob/HEAD/handle-errors.md), and Dialogflow CX has
[six events in a row](https://docs.cloud.google.com/dialogflow/cx/docs/concept/handler), for each page or parameter. We say something
else three times and end at the fourth, as most of our agents have nobody to hand over to.

## Does the prompt need examples?

We gave three versions of the prompt to an LLM, for the dental agent in English and the first and last for the hotel in Spanish. The examples were from an animal clinic. One run
each, so this is a hint and no proof.

| Version | Dental agent | Hotel, in Spanish |
| :--- | :--- | :--- |
| Rules, with a few words quoted | "Do you want to" 20 times in 319 wordings, taken from a rule | Nothing copied |
| And six pairs, "a form says" and "a person says" | One of the sentences copied word for word | Not tried |
| And one whole call | None of its sentences copied. "Do you want to" 6 times in 302 | Nothing copied. About as good as without |

So the prompt has one whole call, from a field that no example agent is in, and says not to take its sentences. **What is quoted in a rule is
copied too**, so a rule gets as few words in quotes as it can. That is what others found: examples close to the case are
[copied](https://arxiv.org/html/2402.09954), while without any, texts were [less varied still](https://arxiv.org/html/2407.12813v2).
OpenAI's guide for voice agents warns that a model
[overuses sample phrases](https://developers.openai.com/cookbook/examples/realtime_prompting_guide).

## What the code still decides

A rule about behavior belongs to the prompt. These are in Go today, each as a default that a draft or the designer can replace, or can't:

| Where | What | To move it |
| :--- | :--- | :--- |
| `compiler/draft.go`, `standardHandlers` | Two times `common.not_understood`, then goodbye. What a tool error, a no and silence do | The designer already writes `off_map` and `silence`. Then the standard is only for a designer that leaves them out, so it could be refused instead |
| `compiler/draft.go`, `standardCompleted` | When more help is offered, how often, and what a no or a thank-you does then | Let the designer write `completed`. Its rules would move from `answr.md` to `design.md` |
| `compiler/draft.go`, `controls` | The eight intents that steer a call, with their descriptions | They have to stay: the state machine acts on them. No words of the agent are in them |
| `nlu/lang` | "Hold on" is taken as an aside, so nothing is said | A `control` intent with a line, which changes the format |
| `providers/live/live.go` | How the live LLM talks: one or two sentences, and when to ask | The designer's `who` could go into `live.json`, so that both speak as one person |

Telling callers that they talk to a machine may also be the law. An analysis of Article 50 of the EU AI Act says that people must be told
[no later than the first message](https://closebot.com/blog/ai-chatbot-disclosure-requirements/). That is up to the
`firstMessage`, which the agent's author writes. We are no lawyers, and we didn't find a source about phone calls.

## What we didn't read

- The books of Cathy Pearl, and of Cohen, Giangola and Balogh, are only cited through articles or not at all.
- The GP study, the paper on repair in twelve languages, and the British trial: a summary or the abstract.
- We found no study of calls to front desks in Spanish. How the persona speaks there comes from the prompt and the model.
- Most platform guides are practice and not evidence. The studies are about other settings than an agent like ours, so
  the evals and blind comparisons decide.
