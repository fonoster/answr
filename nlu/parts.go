package nlu

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/fonoster/answr/spec"
)

// between is where one thing that a caller says ends and another starts: the end of a sentence, "and" or "but".
var between = regexp.MustCompile(`(?i)[.;:?!¿¡]+|(?:^|,?\s)(?:and|but|y|e|pero)(?:\s|$)`)

// eachPart reads each part of a sentence by itself, so that a request next to another one isn't lost. It says no when the
// sentence has one part, or when cutting it changes a value. A part that fits nothing is off_map, and then the caller said
// something that we can't act on. While a question is open, "yes, but I need a different day" is one answer, so there the parts
// count only when the whole is a request and they add to it: "where are you, and is there parking?"
func (r *Reader) eachPart(ctx context.Context, text string, t spec.Turn, values []spec.ValueReading, whole []spec.IntentReading, left string) ([]spec.IntentReading, bool, error) {
	open := t.Waiting != "" && t.Waiting != spec.WaitingCompleted
	if open && (left != "" || len(whole) == 0 || slices.ContainsFunc(whole, func(i spec.IntentReading) bool { return !r.isRequest(i.ID) })) {
		return nil, false, nil
	}
	var parts []string
	for _, p := range between.Split(text, -1) {
		if Clean(p) != "" {
			parts = append(parts, strings.TrimSpace(p))
		}
	}
	if len(parts) < 2 {
		return nil, false, nil
	}
	var found []spec.IntentReading
	var heard []string
	requests := 0
	for _, p := range parts {
		m, err := r.match(ctx, p, t)
		if err != nil {
			return nil, false, err
		}
		of, _, _ := r.values(p, t, false)
		for _, v := range of {
			heard = append(heard, valueKey(v))
		}
		switch {
		case open && m.Intent == t.Flow: // "okay, I'll take that" goes on with the task
			continue
		case m.Intent == spec.OffMap && len(of) > 0:
			if left, _ := r.left(p, whole, of, false); left == "" {
				continue // "a cleaning": the values say all of it
			}
		case m.Intent == inform, m.Intent == thanks, m.Intent == greet, m.Intent == spec.OffMap && len(strings.Fields(p)) < enough:
			continue
		case m.Intent == spec.OffMap:
		case r.isRequest(m.Intent):
			requests++
		default: // a yes, a no or a goodbye is about the whole
			return nil, false, nil
		}
		if !has(found, m.Intent) {
			found = append(found, spec.IntentReading{ID: m.Intent, Confidence: m.Confidence})
		}
	}
	if requests == 0 || open && slices.ContainsFunc(whole, func(i spec.IntentReading) bool { return !has(found, i.ID) }) {
		return nil, false, nil // with a question open, the parts only add to the whole
	}
	for _, v := range values {
		if !slices.Contains(heard, valueKey(v)) {
			return nil, false, nil
		}
	}
	return found, true, nil
}

func (r *Reader) isRequest(intent string) bool {
	kind := r.graph.Intents[intent].Kind
	return intent != inform && (kind == spec.KindFlow || kind == spec.KindAnswer)
}

func valueKey(v spec.ValueReading) string { return fmt.Sprint(v.Entity, v.Value) }

// saysAs says that the parts add nothing to the reading of the whole. When both have something that we can't act on, the sentence
// goes to the live model anyway. When the whole has as many requests, it is better, since a part has lost what "it" is.
func (r *Reader) saysAs(intents []spec.IntentReading, left string, parts []spec.IntentReading) bool {
	unknown := left != "" || has(intents, spec.OffMap)
	if unknown || has(parts, spec.OffMap) {
		return unknown && has(parts, spec.OffMap)
	}
	requests := 0
	for _, i := range intents {
		if r.isRequest(i.ID) {
			requests++
		}
	}
	return requests >= len(parts)
}
