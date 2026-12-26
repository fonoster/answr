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

	task = "You are on this phone call. A program handles what is planned, and it had no reply for the caller's last message, so you " +
		"take this turn. Do one of these.\n" +
		"1. Call " + handBack + " when the caller wants something in the list of topics, or gave a detail that the program can use, also when " +
		"they say it in passing or in words of their own. Do it at once, also when all you have is the topic: the program asks for each " +
		"detail that is missing. So never answer a request with a question of your own, such as for a day or a name, whatever is written " +
		"above. Not for a topic that was just answered, nor for the task that is going on when they gave no new detail, nor when they " +
		"can't decide or want something explained.\n" +
		"2. Otherwise, write what you say, and nothing else. React to what they really said, as a kind and quick receptionist would: " +
		"when they are worried, unsure, joking or annoyed, or tell you about somebody, answer that first, in a few words of your own. " +
		"Otherwise go straight to the answer. When they can't decide, give them something that helps to choose, such as what each option is in " +
		"a few plain words. One or two short spoken sentences, at most 30 words. Never list what " +
		"you can do unless they ask, and never repeat something you already said in this call: say it in other words, or something " +
		"else. Begin with what you have to tell them, and never in the same way as one of the agent's earlier replies. Apologize only when " +
		"something went wrong for them, never because the program had no reply. Use only the facts above, and when you don't know, say so. " +
		"You are an automated assistant: say so only when they ask. You can't book or change anything yourself."
	asks = "When the program is waiting for an answer to a question, end with that question, short and in your own words. Otherwise " +
		"most replies just end. Ask only what helps you to help, about what they just told you. Never offer more help, as in " +
		"\"anything else?\". Offer a visit or anything else at most once in the call: when the agent already did, don't do it again, " +
		"in any words. Never end two replies in a row with the same words. If they need a moment, just give it."
	repeats      = "Don't ask anything: the program asks its own question right after you."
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
}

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
	c, err := llm.Complete(ctx, providers.Request{
		System:    systemPrompt + "\n\n---\n" + task + "\n\n" + topics(g),
		Messages:  []providers.Message{{Text: prompt(g, t)}},
		Tools:     []providers.Tool{{Name: handBack, Description: handBackTask, Parameters: parameters}},
		MaxTokens: maxTokens,
	})
	var done spec.LiveDone
	if err == nil {
		done, err = read(g, parameters, c)
	}
	if err != nil {
		failed := true
		return spec.LiveDone{Failed: &failed}, c.Usage, asProviderError(err)
	}
	return done, c.Usage, nil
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
		add("Known: ", string(known))
	}
	if t.Ask.Question != nil {
		add("The program is waiting for the answer to: ", g.Lines[*t.Ask.Question].Text)
	}
	if len(about) > 0 {
		about = append(about, "")
	}
	ending := asks
	if t.Ask.Repeats != nil && *t.Ask.Repeats {
		ending = repeats
	}
	for _, said := range append(slices.Clip(t.Talk), Said{Text: t.Ask.Text}) {
		who := "Caller: "
		if said.Agent {
			who = "Agent: "
		}
		about = append(about, who+oneLine(said.Text))
	}
	return strings.Join(append(about, "", ending), "\n")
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

func read(g *spec.Graph, parameters map[string]any, c providers.Completion) (spec.LiveDone, error) {
	wrong := func(format string, a ...any) (spec.LiveDone, error) {
		return spec.LiveDone{}, &providers.Error{Kind: providers.KindBadAnswer, Message: fmt.Sprintf(format, a...)}
	}
	if len(c.Calls) == 0 {
		text := strings.TrimSpace(c.Text)
		if text == "" {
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
