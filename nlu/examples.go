package nlu

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/fonoster/answr/spec"
)

// Examples is nlu/examples.json: how callers say each intent.
type Examples map[string]Phrasings

// Phrasings are the ways to say one intent. Check are the ones kept for the test. Alone only name what a task is for, such as
// "appointment". They start it when nothing else is open, and never switch to it from another one.
type Phrasings struct {
	Train []string `json:"train"`
	Check []string `json:"check"`
	Alone []string `json:"alone,omitzero"`
}

// ReadExamples reads and checks an examples.json.
func ReadExamples(data []byte) (Examples, error) {
	var file map[string]map[string][]string
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("reading the examples: %w", err)
	}
	x := Examples{}
	for _, intent := range slices.Sorted(maps.Keys(file)) {
		lists := file[intent]
		for _, key := range slices.Sorted(maps.Keys(lists)) {
			if key != "train" && key != "check" && key != "alone" {
				return nil, fmt.Errorf("intent %q has an unknown key %q", intent, key)
			}
		}
		for _, key := range []string{"train", "check"} {
			if lists[key] == nil {
				return nil, fmt.Errorf("intent %q has no list %q", intent, key)
			}
		}
		x[intent] = Phrasings{Train: lists["train"], Check: lists["check"], Alone: lists["alone"]}
	}
	if err := x.validate(); err != nil {
		return nil, err
	}
	return x, nil
}

func (x Examples) validate() error {
	if _, ok := x[spec.OffMap]; !ok {
		return errors.New("the examples have no intent " + spec.OffMap)
	}
	seen := map[string]string{}
	for _, intent := range slices.Sorted(maps.Keys(x)) {
		p := x[intent]
		if len(p.Train) == 0 {
			return fmt.Errorf("intent %q has no phrasings to train on", intent)
		}
		if intent == spec.OffMap && len(p.Alone) > 0 {
			return errors.New(spec.OffMap + " is no task, so it can't have phrasings in \"alone\"")
		}
		for _, text := range slices.Concat(p.Train, p.Check, p.Alone) {
			clean := Clean(text)
			if clean == "" {
				return fmt.Errorf("intent %q has a phrasing with no words: %q", intent, text)
			}
			if other, ok := seen[clean]; ok {
				return fmt.Errorf("the phrasing %q is in intent %q and again in %q", clean, other, intent)
			}
			seen[clean] = intent
		}
	}
	return nil
}
