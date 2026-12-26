// Package nlu tells which intent a sentence has. It trains a linear classifier on the vectors of example phrasings, and
// runs it. The model that makes the vectors is behind Embedder.
package nlu

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode"

	"github.com/fonoster/answr/spec"
)

// ErrOtherModel says that a classifier can't run on a model, because it was trained on another one.
var ErrOtherModel = errors.New("the classifier was trained on another model")

// ErrModel says that the matching model gave no answer for a sentence. What it wraps can quote the sentence.
var ErrModel = errors.New("the matching model failed")

// Embedder turns a clean sentence into a vector of length 1. It must be safe for concurrent use.
type Embedder interface {
	Model() spec.MatchModel
	Embed(ctx context.Context, clean string) ([]float32, error)
}

// Clean prepares a sentence for the model, by the rules named "words-1".
func Clean(text string) string {
	text = strings.ToLower(strings.ReplaceAll(text, "’", "'"))
	text = strings.Map(func(r rune) rune {
		// A "ñ" can come as "n" and a mark, which the tokenizer joins.
		if unicode.In(r, unicode.L, unicode.M, unicode.N) || strings.ContainsRune("_':", r) {
			return r
		}
		return ' '
	}, text)
	return strings.Join(strings.Fields(text), " ")
}

// Matcher finds the intent of a sentence. It is safe for concurrent use.
type Matcher struct {
	head     *Head
	embedder Embedder
}

// Match is the intent of a sentence.
type Match struct {
	Intent     string  // spec.OffMap when not sure enough
	Confidence float64 // of the best intent, also when it was not enough
	Alone      string  // the intent that the sentence only names, as in "appointment", or "". Whether it counts depends on the call
}

// NewMatcher runs h on the vectors of e. The error is ErrOtherModel when h was trained on another model.
func NewMatcher(h *Head, e Embedder) (*Matcher, error) {
	trained, given := h.model, e.Model()
	var differs []string
	for _, field := range []struct {
		name           string
		trained, given any
	}{
		{"id", trained.ID, given.ID},
		{"digest", trained.Digest, given.Digest},
		{"tokenizer", trained.Tokenizer, given.Tokenizer},
		{"dimensions", trained.Dimensions, given.Dimensions},
		{"maxTokens", trained.MaxTokens, given.MaxTokens},
		{"pooling", trained.Pooling, given.Pooling},
		{"cleaning", trained.Cleaning, given.Cleaning},
	} {
		if field.trained != field.given {
			differs = append(differs, fmt.Sprintf("%s was %v and is %v", field.name, field.trained, field.given))
		}
	}
	if len(differs) > 0 {
		return nil, fmt.Errorf("%w: %s", ErrOtherModel, strings.Join(differs, ", "))
	}
	return &Matcher{head: h, embedder: e}, nil
}

// Match finds the intent of a sentence as the caller said it.
func (m *Matcher) Match(ctx context.Context, text string) (Match, error) {
	clean := Clean(text)
	if clean == "" {
		return Match{Intent: spec.OffMap}, nil
	}
	v, err := embed(ctx, m.embedder, clean)
	if err != nil {
		return Match{}, err
	}
	b := m.head.best(v, spell(clean, m.head.words))
	return Match{b.decide(m.head.minConfidence, m.head.minSimilarity), b.confidence, m.head.named(v, b.similarity)}, nil
}

func embed(ctx context.Context, e Embedder, clean string) ([]float32, error) {
	v, err := e.Embed(ctx, clean)
	if err != nil {
		return nil, fmt.Errorf("embedding %q: %w", clean, err)
	}
	if want := e.Model().Dimensions; len(v) != want {
		return nil, fmt.Errorf("embedding %q: got %d dimensions, not %d", clean, len(v), want)
	}
	return v, nil
}

// best is the most likely intent of a vector, before any threshold.
type best struct {
	intent     string
	confidence float64
	similarity float64 // with the closest training phrasing of that intent
}

func (h *Head) best(v []float32, spelled []feature) best {
	d := len(v)
	w := d + h.words
	p := make([]float64, len(h.intents))
	for i := range p {
		p[i] = dot(h.coef[i*w:i*w+d], v) + float64(h.bias[i])
		for _, f := range spelled {
			p[i] += float64(h.coef[i*w+d+f.at]) * f.value
		}
	}
	softmax(p)
	top := 0
	for i := range p {
		if p[i] > p[top] {
			top = i
		}
	}
	similarity, miss := math.Inf(-1), math.Inf(-1)
	for i, owner := range h.owner {
		switch {
		case int(owner) == top:
			similarity = max(similarity, dot(h.vectors[i*d:(i+1)*d], v))
		case h.intents[owner] == spec.OffMap:
			miss = max(miss, dot(h.vectors[i*d:(i+1)*d], v))
		}
	}
	if p[top] < sure && miss >= nearMiss && miss > similarity {
		return best{spec.OffMap, p[top], miss}
	}
	return best{h.intents[top], p[top], similarity}
}

// nearMiss is how close a sentence has to be to a phrasing of off_map to be off the map, whatever intent it sounds like. The
// weights can't tell "why was my visit canceled" from "I want my visit canceled", since off_map has phrasings about everything.
const nearMiss = 0.85

// sure is the confidence from where that doesn't count: "cancel my visit" is close to "who canceled my visit" too.
const sure = 0.9

// nearName is how close a sentence has to be to a phrasing of "alone" to only name what a task is for. "An appointment, please"
// is, and "a visit for my son" isn't.
const nearName = 0.9

// named gives the intent that a sentence only names, when nothing it was trained on is closer.
func (h *Head) named(v []float32, similarity float64) string {
	d, name := len(v), ""
	top := max(nearName, similarity)
	for i, owner := range h.aloneOwner {
		if s := dot(h.alone[i*d:(i+1)*d], v); s >= top && (name == "" || s > top) {
			top, name = s, h.intents[owner]
		}
	}
	return name
}

func (b best) decide(minConfidence, minSimilarity float64) string {
	if b.confidence >= minConfidence && b.similarity >= minSimilarity {
		return b.intent
	}
	return spec.OffMap
}

// softmax turns scores into probabilities, in place. It returns the log of the sum of their exponentials.
func softmax(z []float64) float64 {
	top := math.Inf(-1)
	for _, x := range z {
		top = max(top, x)
	}
	sum := 0.0
	for i, x := range z {
		z[i] = math.Exp(x - top)
		sum += z[i]
	}
	for i := range z {
		z[i] /= sum
	}
	return top + math.Log(sum)
}

func dot[T float32 | float64](a, b []T) float64 {
	b = b[:len(a)]
	sum := 0.0
	for i, x := range a {
		sum += float64(x) * float64(b[i])
	}
	return sum
}
