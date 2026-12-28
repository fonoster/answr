// Command livecheck asks the live LLM of the dental agent the sentences of script.json, to see what it hands over and what it
// says. It costs money. Without --paid it only says what it could cost.
// go run ./internal/livecheck --paid --max-cost 0.05                                       with GROQ_API_KEY
// go run ./internal/livecheck --paid --max-cost 0.05 --llm gemini/gemini-3.1-flash-lite   with GEMINI_API_KEY
package main

import (
	"context"
	_ "embed"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/fonoster/answr/compiler"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/live"
	"github.com/fonoster/answr/providers/openai"
	"github.com/fonoster/answr/providers/secret"
	"github.com/fonoster/answr/spec"
)

//go:embed script.json
var script []byte

const day = "2026-12-21"

// sentence is one that the graph has no reply for, and what is expected of the LLM: an intent, values or both, or words.
type sentence struct {
	Talk  []string    `json:"talk"` // what was said after the greeting, by turns. The last is the agent's
	Flow  *string     `json:"flow"`
	Asks  *string     `json:"asks"` // what the program says next
	Known spec.Values `json:"known"`
	Text  string      `json:"text"`

	Intent string         `json:"intent"`
	Values map[string]any `json:"values"` // at least these
	Say    bool           `json:"say"`    // it also answers the rest of the sentence
	Words  string         `json:"words"`  // what a person has to check in them
}

func main() {
	paid := flag.Bool("paid", false, "ask the real model")
	most := flag.Float64("max-cost", 0, "the most to spend, in dollars")
	llm := flag.String("llm", "", "the model, as gemini/gemini-3.1-flash-lite. Without it, the one of the agent")
	flag.Parse()
	if err := check(context.Background(), *llm, *paid, *most); err != nil {
		fmt.Fprintln(os.Stderr, "livecheck:", err)
		os.Exit(1)
	}
}

func check(ctx context.Context, llm string, paid bool, most float64) error {
	g, with, err := agent("examples/dental")
	if err != nil {
		return err
	}
	if llm != "" {
		with.LLM = llm
	}
	price, err := priceOf(with.LLM)
	if err != nil {
		return err
	}
	l := &limited{price: price, most: most}
	if !paid {
		l.most = 1
		if _, err := ask(ctx, io.Discard, l, g, with.SystemPrompt); err != nil {
			return err
		}
		return fmt.Errorf("nothing was asked. It could cost up to $%.4f, so run it with --paid --max-cost <dollars>", l.spent)
	}
	if !(most > 0) {
		return errors.New("--paid needs --max-cost")
	}
	provider, model, _ := strings.Cut(with.LLM, "/")
	name, ok := map[string]string{"groq": "GROQ_API_KEY", "gemini": "GEMINI_API_KEY", "openai": "OPENAI_API_KEY"}[provider]
	if !ok {
		return fmt.Errorf("no key is known for %s", provider)
	}
	key, err := secret.Resolve("${" + name + "}")
	if err != nil {
		return err
	}
	if l.llm, err = openai.New(openai.Config{Provider: provider, Model: model, Key: key}); err != nil {
		return err
	}
	wrong, err := ask(ctx, os.Stdout, l, g, with.SystemPrompt)
	fmt.Printf("%d wrong, not counting what a person has to read. It cost at most $%.4f\n", wrong, l.spent)
	if err == nil && wrong > 0 {
		err = errors.New("the LLM did something else than expected")
	}
	return err
}

// priceOf also has the one model that only answers calls, and never compiles.
func priceOf(model string) (compiler.Price, error) {
	if model == "gemini/gemini-3.1-flash-lite" {
		// Read on 2026-12-25 at https://aistudio.google.com/docs/pricing. Thinking counts as output.
		return compiler.Price{Input: 0.25, Output: 1.50}, nil
	}
	return compiler.PriceOf(model)
}

func agent(dir string) (*spec.Graph, *spec.Live, error) {
	data, err := os.ReadFile(filepath.Join(dir, "graph.json"))
	if err != nil {
		return nil, nil, err
	}
	g, err := spec.ParseGraph(data)
	if err != nil {
		return nil, nil, err
	}
	if data, err = os.ReadFile(filepath.Join(dir, "live.json")); err != nil {
		return nil, nil, err
	}
	with, err := spec.ParseLive(data)
	return g, with, err
}

// ask goes through the script, and counts what is wrong. An error is one after which the rest isn't asked.
func ask(ctx context.Context, out io.Writer, l *limited, g *spec.Graph, systemPrompt string) (wrong int, err error) {
	var sentences []sentence
	if err := json.Unmarshal(script, &sentences, json.RejectUnknownMembers(true)); err != nil {
		return 0, err
	}
	for i, s := range sentences {
		talk := []live.Said{{Agent: true, Text: g.Lines[spec.LineGreeting].Text}}
		for j, text := range s.Talk {
			talk = append(talk, live.Said{Agent: (len(s.Talk)-j)%2 == 1, Text: text})
		}
		done, _, err := live.Answer(ctx, l, g, systemPrompt, live.Turn{
			Ask: spec.AskLive{Text: s.Text, Flow: s.Flow, Asks: s.Asks}, Date: day, Known: s.Known, Talk: talk,
		})
		if l.over != nil {
			return wrong, l.over
		}
		verdict := "ok   "
		switch {
		case !s.fits(done):
			verdict = "WRONG"
			wrong++
		case s.Words != "":
			verdict = "read "
		}
		got, _ := json.Marshal(done, json.Deterministic(true)) // it came from JSON
		fmt.Fprintf(out, "%s %2d. %s\n      got  %s\n      want %s\n", verdict, i+1, s.Text, got, s.want())
		if err != nil {
			fmt.Fprintf(out, "      %v\n", err)
		}
	}
	return wrong, nil
}

func (s sentence) want() string {
	if s.Words != "" {
		return s.Words
	}
	values, _ := json.Marshal(s.Values, json.Deterministic(true))
	want := strings.TrimSpace(s.Intent + " " + string(values))
	if s.Say {
		want += ", and words"
	}
	return want
}

func (s sentence) fits(done spec.LiveDone) bool {
	if s.Words != "" {
		return done.Text != nil
	}
	// With the task under way, its own name next to the detail changes nothing.
	if done.Intent == nil && s.Intent != "" || done.Intent != nil && *done.Intent != s.Intent && (s.Flow == nil || *done.Intent != *s.Flow) {
		return false
	}
	if s.Say && done.Text == nil {
		return false
	}
	got := map[string]any{}
	for _, v := range done.Values {
		got[*v.Slot] = v.Value
	}
	for slot, value := range s.Values {
		if !reflect.DeepEqual(got[slot], value) {
			return false
		}
	}
	return done.Failed == nil
}

// limited stops before a request that could go over the limit. Without an llm it only counts the most that each could cost.
type limited struct {
	llm         providers.LLM
	price       compiler.Price
	most, spent float64 // in dollars
	over        error
}

func (l *limited) Complete(ctx context.Context, r providers.Request) (providers.Completion, error) {
	// A token is at least one byte. What the provider adds around the text is less than 1000.
	data, err := json.Marshal(r)
	if err != nil {
		return providers.Completion{}, err
	}
	cost := l.of(providers.Usage{InputTokens: len(data) + 1000, OutputTokens: r.MaxTokens})
	if l.spent+cost > l.most {
		l.over = fmt.Errorf("%w: the next request could cost up to $%.4f, and $%.4f is left", compiler.ErrOverLimit, cost, l.most-l.spent)
		return providers.Completion{}, l.over
	}
	if l.llm == nil {
		l.spent += cost
		return providers.Completion{Text: "nothing"}, nil
	}
	c, err := l.llm.Complete(ctx, r)
	if c.Usage.InputTokens > 0 && c.Usage.OutputTokens > 0 {
		cost = l.of(c.Usage)
	}
	l.spent += cost
	return c, err
}

func (l *limited) of(u providers.Usage) float64 {
	return (l.price.Input*float64(u.InputTokens) + l.price.Output*float64(u.OutputTokens)) / 1e6
}
