package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/fonoster/answr/compiler"
	"github.com/fonoster/answr/providers"
)

// madeUp is an LLM that does what the script expects. No real model gave these answers: they only show that hand_back and the
// graph take each one, and that a wrong one is found.
type madeUp struct {
	sentences []sentence
	asks      string // instead of handing over
	asked     int
}

func (m *madeUp) Complete(_ context.Context, r providers.Request) (providers.Completion, error) {
	s := m.sentences[m.asked]
	m.asked++
	if !strings.HasSuffix(r.Messages[0].Text, "\nCaller: "+s.Text) {
		return providers.Completion{}, errors.New("another sentence")
	}
	c := providers.Completion{Text: "Made up.", Usage: providers.Usage{InputTokens: 1000, OutputTokens: 100}}
	if s.Words != "" || m.asks != "" {
		c.Text += m.asks
		return c, nil
	}
	arguments := map[string]any{}
	if s.Intent != "" {
		arguments["intent"] = s.Intent
	}
	if len(s.Values) > 0 {
		arguments["values"] = s.Values
	}
	if s.Say {
		arguments["say"] = c.Text
	}
	data, err := json.Marshal(arguments)
	c.Calls = []providers.ToolCall{{Name: "hand_back", Arguments: data}}
	return c, err
}

func TestScript(t *testing.T) {
	g, with, err := agent("../../examples/dental")
	if err != nil {
		t.Fatal(err)
	}
	var sentences []sentence
	if err := json.Unmarshal(script, &sentences); err != nil {
		t.Fatal(err)
	}
	price := compiler.Price{Input: 1, Output: 1}
	for name, c := range map[string]struct {
		asks         string
		most         float64
		wrong, asked int
		over         bool
	}{
		"as expected":               {most: 1, asked: 25},
		"questions of its own":      {asks: " Which day would you like?", most: 1, wrong: 13, asked: 25},
		"it stops before the limit": {most: 0.0001, over: true},
	} {
		t.Run(name, func(t *testing.T) {
			llm := &madeUp{sentences: sentences, asks: c.asks}
			wrong, err := ask(t.Context(), io.Discard, &limited{llm: llm, price: price, most: c.most}, g, with.SystemPrompt)
			if wrong != c.wrong || llm.asked != c.asked || errors.Is(err, compiler.ErrOverLimit) != c.over || err != nil && !c.over {
				t.Errorf("%d wrong of %d asked, and %v", wrong, llm.asked, err)
			}
		})
	}
}
