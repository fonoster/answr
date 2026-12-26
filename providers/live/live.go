// Package live asks an LLM for the one turn that the graph has no reply for.
package live

import (
	"cmp"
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

	task = "You are on this phone call. A program runs it with you. In some turns it can't answer all of what the caller said. " +
		"Then it says ALREADY SAID, you say the next piece, and it says THE PROGRAM THEN SAYS right after you, in the same reply.\n" +
		"- You decide the answer: what this caller, who just said that, should hear, by the instructions above and the whole call. " +
		"It is one or two short spoken sentences.\n" +
		"- The program does what the tools do, not you. Never say that something is booked, changed or open unless the call or KNOWN says so.\n" +
		"- It asks the questions, one in each reply: you ask none, also not for the next detail, such as their name, nor if a time works. " +
		"You don't offer anything that would need an answer. Your words have to go on from " +
		"ALREADY SAID and lead into what it then says. Repeat neither. When it says nothing after you, the caller has the word next.\n" +
		"- Facts come from the instructions above and the call. Never make one up. When you don't know, say that you don't know.\n" +
		"- When a person would say nothing more there, write only \"\"."
	handOver = "First see if the program can go on by itself. Call " + handBack + " when the caller wants something in the list of topics, " +
		"or gave a detail that the program can use, also when they say it in passing or in words of their own. Do it at once, also " +
		"when all you have is the topic: the program asks for each detail that is missing. Not for a topic that was just answered, " +
		"nor for the task that is going on when they gave no new detail, nor when they can't decide or want something explained. " +
		"Otherwise write what you say, as above."
	handBackTask = "Lets the program go on, with the topic that the caller wants, the details that they gave, or both."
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
	if !t.isPart() {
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
	about = append(about, "")
	add("ALREADY SAID: ", cmp.Or(strings.Join(t.Ask.Said, " "), "(nothing)"))
	then := "(nothing: the caller has the word next)"
	if t.Ask.Asks != nil {
		then = *t.Ask.Asks
	}
	add("THE PROGRAM THEN SAYS: ", then)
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
		return spec.LiveDone{Text: &text}, nil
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
	}
	if err := json.Unmarshal(call.Arguments, &given); err != nil {
		return wrong("the arguments: %v", err)
	}
	if given.Intent == nil && len(given.Values) == 0 {
		return wrong("%s with nothing in it", handBack)
	}
	done := spec.LiveDone{Intent: given.Intent}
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
