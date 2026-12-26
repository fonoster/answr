package compiler

import (
	"context"
	_ "embed"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/fonoster/answr/internal/limit"
	"github.com/fonoster/answr/nlu"
	"github.com/fonoster/answr/spec"
)

//go:embed prompts/phrase.md
var phrasePrompt string

//go:embed prompts/alone.md
var alonePrompt string

const (
	perIntent    = 60  // sentences
	perOffMap    = 300 // it has to cover everything else
	fewest       = 5   // with fewer, an intent can't be learned
	askedAtOnce  = 5   // intents
	oneInToCheck = 5   // of the sentences, for the test
)

// phrase asks how callers say each intent.
func phrase(ctx context.Context, a *spec.Agent, g *spec.Graph, l *LLM) (nlu.Examples, error) {
	agent, err := about(a)
	if err != nil {
		return nil, err
	}
	names := slices.Sorted(maps.Keys(g.Intents))
	groups := append(slices.Collect(slices.Chunk(names, askedAtOnce)), []string{spec.OffMap})

	said := map[string][]string{}
	for i, group := range groups {
		count := perIntent
		if group[0] == spec.OffMap {
			count = perOffMap
		}
		question := fmt.Sprintf("%s\nThe intents:\n%s\nWrite %d sentences for each of these: %s\n", agent, listed(g), count, strings.Join(group, ", "))
		err := l.answer(ctx, fmt.Sprintf("phrase.%02d", i+1), phrasePrompt, question, func(answer jsontext.Value) error {
			var got map[string][]string
			if err := json.Unmarshal(answer, &got); err != nil {
				return err
			}
			for _, intent := range group {
				said[intent] = got[intent]
			}
			_, err := examples(said) // those of the groups before this one are right already
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	x, err := examples(said)
	if err != nil {
		return nil, err
	}
	return x, name(ctx, agent, g, x, l)
}

// name asks how callers name each task, when they say nothing else.
func name(ctx context.Context, agent string, g *spec.Graph, x nlu.Examples, l *LLM) error {
	tasks := slices.DeleteFunc(slices.Sorted(maps.Keys(g.Intents)), func(id string) bool { return g.Intents[id].Kind != spec.KindFlow })
	if len(tasks) == 0 {
		return nil
	}
	question := fmt.Sprintf("%s\nThe intents:\n%s\nWrite the names of each of these tasks: %s\n", agent, listed(g), strings.Join(tasks, ", "))
	return l.answer(ctx, "phrase.alone", alonePrompt, question, func(answer jsontext.Value) error {
		var got map[string][]string
		if err := json.Unmarshal(answer, &got); err != nil {
			return err
		}
		names := map[string][]string{}
		for _, task := range tasks {
			if _, ok := got[task]; !ok {
				return fmt.Errorf("there are no names for the task %q", limit.Short(task))
			}
			names[task] = got[task]
		}
		named(x, names)
		return nil
	})
}

// named sets what only names each task. One that is another sentence already is left out, and one of two tasks goes to the first.
func named(x nlu.Examples, names map[string][]string) {
	owners := map[string]string{"": ""}
	for intent, p := range x {
		for _, text := range slices.Concat(p.Train, p.Check) {
			owners[nlu.Clean(text)] = intent
		}
	}
	for _, task := range slices.Sorted(maps.Keys(names)) {
		p, ok := x[task]
		if !ok {
			continue
		}
		p.Alone = nil
		for _, text := range names[task] {
			if clean := nlu.Clean(text); owners[clean] == "" && clean != "" {
				owners[clean] = task
				p.Alone = append(p.Alone, text)
			}
		}
		x[task] = p
	}
}

// listed is what every prompt says about the intents.
func listed(g *spec.Graph) string {
	var list strings.Builder
	for _, name := range slices.Sorted(maps.Keys(g.Intents)) {
		fmt.Fprintf(&list, "- %s: %s\n", name, g.Intents[name].Description)
	}
	return list.String()
}

// examples keeps some of the sentences of each intent for the test. Nothing else reads those: neither the training, nor the
// thresholds, nor a prompt.
func examples(said map[string][]string) (nlu.Examples, error) {
	usable, err := sift(said, nil)
	if err != nil {
		return nil, err
	}
	x := nlu.Examples{}
	for intent, sentences := range usable {
		p := nlu.Phrasings{Train: []string{}, Check: []string{}}
		for i, text := range sentences {
			if (i+1)%oneInToCheck == 0 {
				p.Check = append(p.Check, text)
			} else {
				p.Train = append(p.Train, text)
			}
		}
		x[intent] = p
	}
	return x, nil
}

// sift drops what the classifier can't learn from: a sentence without words, the same one twice, and one that two intents
// have, which says nothing about either. It also drops those that are kept for the test, and says so to nobody.
func sift(said, tests map[string][]string) (map[string][]string, error) {
	owners := map[string]map[string]bool{}
	for intent, sentences := range said {
		for _, text := range sentences {
			clean := nlu.Clean(text)
			if owners[clean] == nil {
				owners[clean] = map[string]bool{}
			}
			owners[clean][intent] = true
		}
	}
	seen := map[string]bool{"": true}
	for _, sentences := range tests {
		for _, text := range sentences {
			seen[nlu.Clean(text)] = true
		}
	}
	out := map[string][]string{}
	for _, intent := range slices.Sorted(maps.Keys(said)) {
		out[intent] = []string{}
		for _, text := range said[intent] {
			if clean := nlu.Clean(text); !seen[clean] && len(owners[clean]) == 1 {
				seen[clean] = true
				out[intent] = append(out[intent], text)
			}
		}
		if n := len(out[intent]) + len(tests[intent]); n < fewest {
			return nil, fmt.Errorf("the LLM gave %d sentences for the intent %q that no other intent has, and it needs %d", n, intent, fewest)
		}
	}
	return out, nil
}
