package nlu

import (
	"context"
	"slices"
	"strings"

	"github.com/fonoster/answr/nlu/lang"
	"github.com/fonoster/answr/spec"
)

// meant matches a sentence again without what isn't its point, or with what the call already says:
//
//   - "Hi, my name is Maria Lopez, my crown came off" is about the crown.
//   - "How long does it take?" after talking about whitening is about whitening.
//   - "I'm interested in whitening" is no question about its price, though the matcher only knows the word from there.
func (r *Reader) meant(ctx context.Context, text, before string, t spec.Turn, values []spec.ValueReading, m Match) (Match, error) {
	if rest := r.introduced(text, values); rest != "" && (m.Intent == spec.OffMap || m.Confidence < surely) {
		n, err := r.match(ctx, rest, t)
		if err != nil {
			return m, err
		}
		if n.Intent != spec.OffMap && n.Intent != inform {
			m = n
		}
	}
	if i := slices.IndexFunc(values, r.isThing); i >= 0 && values[i].Value != nil && m.Intent == spec.OffMap && t.Flow == "" {
		e, ok := r.matcher.(explainer)
		if !ok {
			return m, nil
		}
		if _, known := e.Explains("", nil); !known {
			return m, nil
		}
		n, err := r.match(ctx, r.unnamed(text, values[i]), t) // "I have some questions about whitening first"
		if err != nil {
			return m, err
		}
		if r.answers(n) && n.Confidence >= surely {
			return n, nil
		}
		return m, nil
	}
	if e, ok := r.matcher.(explainer); !ok || !r.answers(m) {
		return m, nil
	} else if _, known := e.Explains("", nil); !known {
		return m, nil
	}
	i := slices.IndexFunc(values, r.isThing)
	if i < 0 {
		return r.specific(ctx, text, r.topic(before, t), t, m)
	}
	thing := r.lang.Say(r.graph.Entities[values[i].Entity], values[i].Value)
	if m.Confidence >= surely || !r.owns(m.Intent, thing) {
		return m, nil
	}
	rest := r.unnamed(text, values[i])
	n, err := r.match(ctx, rest, t)
	switch {
	case err != nil:
		return m, err
	case !r.answers(n):
		m.Intent = spec.OffMap
	case n.Confidence >= surely: // "I have a question about cleanings" is only that. "What does a whitening run?" is its price
		return r.specific(ctx, rest, thing, t, n)
	}
	return m, nil
}

// specific is the answer about a thing, when the matcher has one: "how long does it take" and "whitening".
func (r *Reader) specific(ctx context.Context, text, thing string, t spec.Turn, m Match) (Match, error) {
	if thing == "" || r.owns(m.Intent, thing) {
		return m, nil
	}
	n, err := r.match(ctx, strings.TrimRight(text, " .?!")+" "+thing, t)
	if err == nil && r.answers(n) && n.Confidence >= surely && r.owns(n.Intent, thing) {
		m = n
	}
	return m, err
}

// introduced is what follows the name in "hi, this is Maria Lopez, do you take Delta Dental?", or "".
func (r *Reader) introduced(text string, values []spec.ValueReading) string {
	for _, v := range values {
		name, ok := v.Value.(string)
		if !ok || r.graph.Entities[v.Entity].Type != typeName {
			continue
		}
		parts, ws := words(name), words(text)
		for i := 0; i+len(parts) < len(ws); i++ {
			if small, _ := r.lang.Adds(Clean(ws[i].text), "", lang.Heard{Name: true}); small {
				continue
			}
			for j, p := range parts {
				if !strings.EqualFold(p.text, ws[i+j].text) {
					return ""
				}
			}
			if len(ws)-i-len(parts) < 3 { // "y García"
				return ""
			}
			return text[ws[i+len(parts)].from:]
		}
	}
	return ""
}

// topic is the thing, such as a service, that the open task has, or that the caller named just before.
func (r *Reader) topic(before string, t spec.Turn) string {
	for _, e := range r.entities {
		if e.Type != typeChoice {
			continue
		}
		for _, slot := range e.slots {
			if value := t.Slots[slot]; value != nil {
				return r.lang.Say(e.Entity, value)
			}
		}
	}
	if before == "" {
		return ""
	}
	said, _, _ := r.values(before, spec.Turn{Date: t.Date}, false)
	if i := slices.IndexFunc(said, r.isThing); i >= 0 && said[i].Value != nil {
		return r.lang.Say(r.graph.Entities[said[i].Entity], said[i].Value)
	}
	return ""
}

// owns says that an intent has a thing in its phrasings.
func (r *Reader) owns(intent, thing string) bool {
	m, ok := r.matcher.(explainer)
	if !ok {
		return false
	}
	for _, w := range strings.Fields(Clean(thing)) {
		if explains, _ := m.Explains(w, []string{intent}); !explains {
			return false
		}
	}
	return thing != ""
}

// unnamed is a sentence without a thing that it names.
func (r *Reader) unnamed(text string, v spec.ValueReading) string {
	e := r.graph.Entities[v.Entity]
	names := []string{r.lang.Say(e, v.Value)}
	if key, ok := v.Value.(string); ok {
		names = append(append(names, key), e.Values[key].Synonyms...)
	}
	slices.SortFunc(names, func(a, b string) int { return len(b) - len(a) })
	text = " " + Clean(text) + " "
	for _, name := range names {
		text = strings.ReplaceAll(strings.ReplaceAll(text, " "+Clean(name)+"s ", " "), " "+Clean(name)+" ", " ")
	}
	return Clean(text)
}
