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

	"github.com/fonoster/answr/nlu"
	"github.com/fonoster/answr/spec"
)

//go:embed prompts/phrase.md
var phrasePrompt string

const (
	perIntent    = 60  // sentences
	perOffMap    = 300 // it has to cover everything else
	fewest       = 5   // with fewer, an intent can't be learned
	askedAtOnce  = 5   // intents
	oneInToCheck = 5   // of the sentences, to set the thresholds
)

// phrase asks how callers say each intent.
func phrase(ctx context.Context, a *spec.Agent, g *spec.Graph, l *LLM) (map[string][]string, error) {
	agent, err := about(a)
	if err != nil {
		return nil, err
	}
	names := slices.Sorted(maps.Keys(g.Intents))
	var list strings.Builder
	for _, name := range names {
		fmt.Fprintf(&list, "- %s: %s\n", name, g.Intents[name].Description)
	}
	groups := append(slices.Collect(slices.Chunk(names, askedAtOnce)), []string{spec.OffMap})

	said := map[string][]string{}
	for i, group := range groups {
		count := perIntent
		if group[0] == spec.OffMap {
			count = perOffMap
		}
		question := fmt.Sprintf("%s\nThe intents:\n%s\nWrite %d sentences for each of these: %s\n", agent, list.String(), count, strings.Join(group, ", "))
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
	return said, nil
}

// examples drops what the classifier can't learn from: a sentence without words, the same one twice, and one that two
// intents have, which says nothing about either.
func examples(said map[string][]string) (nlu.Examples, error) {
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
	x := nlu.Examples{}
	for _, intent := range slices.Sorted(maps.Keys(said)) {
		p, n, seen := nlu.Phrasings{Train: []string{}, Check: []string{}}, 0, map[string]bool{}
		for _, text := range said[intent] {
			clean := nlu.Clean(text)
			if clean == "" || seen[clean] || len(owners[clean]) > 1 {
				continue
			}
			seen[clean] = true
			if n++; n%oneInToCheck == 0 {
				p.Check = append(p.Check, text)
			} else {
				p.Train = append(p.Train, text)
			}
		}
		if n < fewest {
			return nil, fmt.Errorf("the LLM gave %d sentences for the intent %q that no other intent has, and it needs %d", n, intent, fewest)
		}
		x[intent] = p
	}
	return x, nil
}
