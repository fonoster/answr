// Package live asks an LLM for the one turn that the graph has no reply for.
package live

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/spec"
)

const (
	patience  = 8 * time.Second
	maxTokens = 2000 // leaves room for a model that thinks
	handBack  = "hand_back"

	task = "You are the agent on this phone call, together with a program. The program runs the tasks: it looks up times, books, changes " +
		"and cancels, and it asks the caller for each detail that it needs and for their yes. Where the instructions above tell you to do " +
		"or to ask any of that, the program does it, not you. You get a sentence that it can't handle by itself, and you deal with all of it.\n" +
		"- Say one or two short spoken sentences, always as the agent and never as the caller.\n" +
		"- Never say that you are checking, or that something is booked, changed or open, unless the call or KNOWN says so.\n" +
		"- Facts come only from the instructions above and the call. For anything else, also when the answer seems likely, say that you " +
		"don't know: whether something is allowed, offered, there, or open on a certain date.\n" +
		"- When the program has something to say after your words, lead into it, and don't say or ask it yourself."
	handOver = "Choose one of these:\n" +
		"1. The caller wants something in the list of topics, or gave a detail for the task. Call " + handBack + " with the topic and every " +
		"detail that they gave, also when the topic is all you have. If the same sentence has something else, always answer that in " + words + ". " +
		"If it hasn't, leave " + words + " out. The program asks its question right after, so " + words + " never has one. At a hotel, for " +
		"\"A room for Friday, and can my cat come?\", it is the topic of booking, the day friday, and in " + words + ": \"I'm not sure " +
		"about cats.\"\n" +
		"2. The instructions above want something about the caller's situation known before that topic, such as whether it is an emergency. " +
		"Ask it, without a call. Once they answered and it is fine to go on, call " + handBack + " with the topic that they wanted before.\n" +
		"3. Anything else: a remark, a worry, a question that no topic answers, or when they can't decide. Write what you say, without a " +
		"call. Don't offer a task, and end without a question, unless you can't tell what they want."
	partly = "- The agent's last line is what was said about the caller's last sentence. Answer only what it leaves open. When that is " +
		"nothing, write nothing."
	handBackTask = "Lets the program go on, with the topic that the caller wants, the details that they gave, or both."
	words        = "say"
)

// controls are the intents that every graph has without naming them.
var controls = []string{"affirm", "deny", "goodbye", "greet", "repeat", "stop_task", "thanks"}

// Turn is what the LLM gets to know.
type Turn struct {
	Ask   spec.AskLive
	Date  string      // as in the start event
	Known spec.Values // slot to value
	Talk  []Said      // the call so far, oldest first, without Ask.Text
	// Context is what the client adds to the prompt, as it is.
	Context string
}

// isPart says that the program has done or said something about the sentence. Then there is nothing to hand back, and there may
// be nothing to add.
func (t Turn) isPart() bool { return len(t.Ask.Said) > 0 }

// Said is what one side said.
type Said struct {
	Agent bool
	Text  string
}

// Answer always returns an event for the state machine. On any problem it is {"failed": true}, and err says why. That is a
// *providers.Error, whose Provider is "" when the LLM answered and the answer is wrong.
func Answer(ctx context.Context, llm providers.LLM, g *spec.Graph, systemPrompt string, t Turn) (spec.LiveDone, providers.Usage, error) {
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	parameters := parametersOf(g)
	r := providers.Request{
		System:    withContext(systemPrompt, t.Context) + "\n\n---\n" + task,
		Messages:  []providers.Message{{Text: prompt(g, t)}},
		MaxTokens: maxTokens,
	}
	if t.isPart() {
		r.System += "\n" + partly
	} else {
		r.System += "\n\n" + handOver + "\n\n" + topics(g)
		r.Tools = []providers.Tool{{Name: handBack, Description: handBackTask, Parameters: parameters}}
	}
	c, err := llm.Complete(ctx, r)
	var done spec.LiveDone
	if err == nil {
		done, err = read(g, parameters, c, t.isPart())
	}
	if err != nil {
		failed := true
		return spec.LiveDone{Failed: &failed}, c.Usage, asProviderError(err)
	}
	return done, c.Usage, nil
}

func withContext(systemPrompt, context string) string {
	if strings.TrimSpace(context) == "" {
		return systemPrompt
	}
	return systemPrompt + "\n\n---\n" + context
}

func asProviderError(err error) error {
	if e, ok := errors.AsType[*providers.Error](err); ok {
		return e
	}
	kind := providers.KindUnavailable
	if errors.Is(err, context.DeadlineExceeded) {
		kind = providers.KindTimeout
	}
	return &providers.Error{Kind: kind, Message: err.Error()}
}

// prompt ends with what was said last. A model goes on from the last line, so a label of ours there would be said to the caller.
func prompt(g *spec.Graph, t Turn) string {
	var about []string
	add := func(label, text string) {
		if text != "" {
			about = append(about, label+oneLine(text))
		}
	}
	if t.Date != "" {
		add("Today is ", t.Date+".")
	}
	if t.Ask.Flow != nil {
		add("Task: ", g.Intents[*t.Ask.Flow].Description)
	}
	if len(t.Known) > 0 {
		known, _ := json.Marshal(t.Known, json.Deterministic(true)) // came from JSON
		add("KNOWN: ", string(known))
	}
	if t.Ask.Asks != nil {
		add("After your words, the program says: ", *t.Ask.Asks)
	}
	if len(about) > 0 {
		about = append(about, "")
	}
	for _, said := range append(slices.Clip(t.Talk), Said{Text: t.Ask.Text}) {
		who := "Caller: "
		if said.Agent {
			who = "Agent: "
		}
		about = append(about, who+oneLine(said.Text))
	}
	if t.isPart() {
		add("Agent: ", strings.Join(t.Ask.Said, " "))
	}
	return strings.Join(about, "\n")
}

var lineBreaks = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ")

// topics says what each intent of the graph means.
func topics(g *spec.Graph) string {
	lines := []string{"Topics:"}
	for _, id := range slices.Sorted(maps.Keys(g.Intents)) {
		if id != "inform" && id != "greet" && id != "thanks" {
			lines = append(lines, "- "+id+": "+oneLine(g.Intents[id].Description))
		}
	}
	return strings.Join(lines, "\n")
}

// oneLine keeps what someone said from looking like another part of the message.
func oneLine(text string) string { return lineBreaks.Replace(text) }

// parametersOf is the JSON Schema of what hand_back takes.
func parametersOf(g *spec.Graph) map[string]any {
	intents := map[string]bool{}
	for _, id := range slices.Concat(controls, slices.Collect(maps.Keys(g.Intents))) {
		intents[id] = true
	}
	values := map[string]any{}
	for name, slot := range g.Slots {
		if slot.FilledBy == spec.FilledByCaller {
			values[name] = valueOf(g.Entities[slot.Entity])
		}
	}
	return map[string]any{
		"type": "object", "additionalProperties": false,
		"properties": map[string]any{
			"intent": map[string]any{"type": "string", "enum": list(slices.Sorted(maps.Keys(intents)))},
			"values": map[string]any{"type": "object", "additionalProperties": false, "properties": values},
			words:    map[string]any{"type": "string", "description": "The answer to what else the caller said. Never a question. Leave it out when there was nothing else"},
		},
	}
}

var weekdays = []string{"monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"}

// valueOf is the JSON Schema of a value. An nlu.Reader takes no other types for what a caller says.
func valueOf(e spec.Entity) map[string]any {
	switch {
	case len(e.Values) > 0:
		return map[string]any{"type": "string", "enum": list(slices.Sorted(maps.Keys(e.Values)))}
	case e.Type == "weekday":
		return map[string]any{"type": "string", "enum": list(weekdays)}
	case e.Type == "boolean", e.Type == "integer", e.Type == "number":
		return map[string]any{"type": e.Type}
	}
	return map[string]any{"type": "string", "minLength": 1}
}

// list is []any because the schema library takes only what JSON decodes to.
func list(texts []string) []any {
	out := make([]any, len(texts))
	for i, text := range texts {
		out[i] = text
	}
	return out
}

func read(g *spec.Graph, parameters map[string]any, c providers.Completion, part bool) (spec.LiveDone, error) {
	wrong := func(format string, a ...any) (spec.LiveDone, error) {
		return spec.LiveDone{}, &providers.Error{Kind: providers.KindBadAnswer, Message: fmt.Sprintf(format, a...)}
	}
	if len(c.Calls) == 0 {
		text := strings.TrimSpace(c.Text)
		if text == `""` {
			text = ""
		}
		if text == "" && !part {
			return wrong("neither words nor a call")
		}
		return spec.LiveDone{Text: &text, Asks: !part && strings.HasSuffix(text, "?")}, nil
	}
	call := c.Calls[0]
	if call.Name != handBack {
		return wrong("a call of %q", call.Name)
	}
	var arguments any
	if err := json.Unmarshal(call.Arguments, &arguments); err != nil {
		return wrong("the arguments: %v", err)
	}
	if err := check(parameters, arguments); err != nil {
		return wrong("the arguments: %v", err)
	}
	var given struct {
		Intent *string        `json:"intent"`
		Values map[string]any `json:"values"`
		Say    string         `json:"say"`
	}
	if err := json.Unmarshal(call.Arguments, &given); err != nil {
		return wrong("the arguments: %v", err)
	}
	if given.Intent == nil && len(given.Values) == 0 {
		return wrong("%s with nothing in it", handBack)
	}
	done := spec.LiveDone{Intent: given.Intent}
	if text := strings.TrimSpace(given.Say); text != "" {
		done.Text = &text
	}
	for _, name := range slices.Sorted(maps.Keys(given.Values)) {
		value := given.Values[name]
		reading := spec.ValueReading{Entity: g.Slots[name].Entity, Slot: &name, Value: value}
		// Such as a first name alone. The graph then asks for the rest.
		if text, ok := value.(string); ok && len(strings.Fields(text)) < g.Entities[reading.Entity].MinWords {
			problem := spec.ProblemPartial
			reading.Problem = &problem
		}
		done.Values = append(done.Values, reading)
	}
	return done, nil
}

func check(schema map[string]any, value any) error {
	c := jsonschema.NewCompiler()
	if err := c.AddResource(handBack, schema); err != nil {
		return err
	}
	compiled, err := c.Compile(handBack)
	if err != nil {
		return err
	}
	return compiled.Validate(value)
}
