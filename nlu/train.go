package nlu

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"sync"

	"github.com/fonoster/answr/spec"
)

const (
	penalty     = 0.05
	maxGradient = 1e-6
	maxSteps    = 3000
	pairs       = 10
	partSize    = 64 // phrasings. Sums are split the same way on any number of processors, so they round the same
	rounds      = 5  // of cross-validation. Each phrasing is left out of the training in one of them
)

// Train makes a classifier from the phrasings to train on. It doesn't look at those to check.
func Train(ctx context.Context, e Embedder, x Examples) (*Head, error) {
	h, _, err := Learn(ctx, e, x)
	return h, err
}

// Learn is Train, and gives how each phrasing was understood by a classifier that wasn't trained on it. The thresholds come
// from the same ones.
func Learn(ctx context.Context, e Embedder, x Examples) (*Head, []Result, error) {
	if err := x.validate(); err != nil {
		return nil, nil, err
	}
	h := &Head{model: e.Model(), intents: slices.Sorted(maps.Keys(x))}
	var texts []string
	var round []int // of each phrasing. It is what the classifier of that round isn't trained on
	for i, intent := range h.intents {
		for n, text := range x[intent].Train {
			v, err := embed(ctx, e, Clean(text))
			if err != nil {
				return nil, nil, err
			}
			h.vectors = append(h.vectors, v...)
			h.owner = append(h.owner, int32(i))
			texts = append(texts, text)
			if len(x[intent].Train) == 1 {
				n = -1 // no classifier can do without it
			}
			round = append(round, n%rounds)
		}
	}
	if err := h.fit(ctx); err != nil {
		return nil, nil, err
	}

	found := make([]best, len(texts))
	errs := make([]error, rounds)
	var wg sync.WaitGroup
	for r := range rounds {
		if !slices.Contains(round, r) {
			continue
		}
		wg.Go(func() {
			d := h.model.Dimensions
			part := &Head{model: h.model, intents: h.intents}
			for i, of := range round {
				if of != r {
					part.vectors = append(part.vectors, h.vectors[i*d:(i+1)*d]...)
					part.owner = append(part.owner, h.owner[i])
				}
			}
			if errs[r] = part.fit(ctx); errs[r] != nil {
				return
			}
			for i, of := range round {
				if of == r {
					found[i] = part.best(h.vectors[i*d : (i+1)*d])
				}
			}
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, nil, err
	}

	var rows []checked
	var results []Result
	for i, of := range round {
		if of >= 0 {
			rows = append(rows, checked{h.intents[h.owner[i]], found[i]})
			results = append(results, Result{Text: texts[i], Want: h.intents[h.owner[i]], Nearest: found[i].intent})
		}
	}
	h.minConfidence, h.minSimilarity = thresholds(rows)
	for i := range results {
		results[i].Got = rows[i].best.decide(h.minConfidence, h.minSimilarity)
	}
	return h, results, nil
}

// fit finds the weights of a head that has its vectors.
func (h *Head) fit(ctx context.Context) error {
	coef, bias, err := fit(ctx, h.vectors, h.owner, len(h.intents))
	if err != nil {
		return fmt.Errorf("training the classifier: %w", err)
	}
	h.coef, h.bias = toFloat32(coef), toFloat32(bias)
	return nil
}

func toFloat32(values []float64) []float32 {
	out := make([]float32, len(values))
	for i, v := range values {
		out[i] = float32(v)
	}
	return out
}

// checked is a phrasing kept out of training, with the intent it should get and its best one.
type checked struct {
	want string
	best best
}

// thresholds finds the pair with the lowest cost, where a wrong intent costs as much as three misses.
func thresholds(rows []checked) (minConfidence, minSimilarity float64) {
	lowest := math.MaxInt
	for c := 20; c <= 70; c += 5 {
		for s := 30; s <= 70; s += 5 {
			confidence, similarity := float64(c)/100, float64(s)/100
			cost := 0
			for _, row := range rows {
				switch row.best.decide(confidence, similarity) {
				case row.want:
				case spec.OffMap:
					cost++
				default:
					cost += 3
				}
			}
			if cost < lowest {
				lowest, minConfidence, minSimilarity = cost, confidence, similarity
			}
		}
	}
	return minConfidence, minSimilarity
}

// fit finds the weights of a logistic regression where every intent counts the same, however many phrasings it has. It
// uses L-BFGS (Nocedal and Wright, Numerical Optimization, algorithms 7.4 and 7.5) with a backtracking line search.
func fit(ctx context.Context, vectors []float32, owner []int32, intents int) (coef, bias []float64, err error) {
	o := newObjective(vectors, owner, intents)
	at := make([]float64, intents*(o.dimensions+1))
	value, gradient := o.eval(at)

	type pair struct {
		step, change []float64 // of the weights, and of the gradient
		product      float64
	}
	var history []pair
	for range maxSteps {
		if largest(gradient) <= maxGradient {
			return at[:intents*o.dimensions], at[intents*o.dimensions:], nil
		}
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}

		direction := slices.Clone(gradient)
		alpha := make([]float64, len(history))
		for i, p := range slices.Backward(history) {
			alpha[i] = dot(p.step, direction) / p.product
			add(direction, -alpha[i], p.change)
		}
		if len(history) > 0 {
			last := history[len(history)-1]
			scale(direction, last.product/dot(last.change, last.change))
		}
		for i, p := range history {
			add(direction, alpha[i]-dot(p.change, direction)/p.product, p.step)
		}
		scale(direction, -1)

		next, nextValue, nextGradient, err := o.search(at, value, direction, dot(gradient, direction))
		if err != nil {
			return nil, nil, err
		}
		// The function is strictly convex where the biases add up to zero, so the product is always positive.
		p := pair{step: slices.Clone(next), change: slices.Clone(nextGradient)}
		add(p.step, -1, at)
		add(p.change, -1, gradient)
		p.product = dot(p.step, p.change)
		if len(history) == pairs {
			history = history[1:]
		}
		history = append(history, p)
		at, value, gradient = next, nextValue, nextGradient
	}
	return nil, nil, fmt.Errorf("no minimum after %d steps", maxSteps)
}

// search halves the step until the function goes down enough for it (the Armijo condition).
func (o *objective) search(at []float64, value float64, direction []float64, slope float64) (
	next []float64, nextValue float64, gradient []float64, err error) {
	for step := 1.0; step > 1e-15; step /= 2 {
		next = slices.Clone(at)
		add(next, step, direction)
		if nextValue, gradient = o.eval(next); nextValue <= value+1e-4*step*slope {
			return next, nextValue, gradient, nil
		}
	}
	return nil, 0, nil, errors.New("no step makes the function smaller")
}

// objective is the function that training makes as small as possible. Its weights are the coefficients of every intent,
// and then their biases.
type objective struct {
	vectors    []float64
	owner      []int32
	weight     []float64 // of a phrasing of each intent
	dimensions int
	parts      []part
}

// part is what some of the phrasings add to the sums.
type part struct {
	from, to int
	value    float64
	gradient []float64
}

func newObjective(vectors []float32, owner []int32, intents int) *objective {
	n := len(owner)
	o := &objective{
		vectors:    make([]float64, len(vectors)),
		owner:      owner,
		weight:     make([]float64, intents),
		dimensions: len(vectors) / n,
	}
	for i, v := range vectors {
		o.vectors[i] = float64(v)
	}
	count := make([]int, intents)
	for _, i := range owner {
		count[i]++
	}
	for i, c := range count {
		o.weight[i] = 1 / float64(intents*c)
	}
	for from := 0; from < n; from += partSize {
		o.parts = append(o.parts, part{from: from, to: min(from+partSize, n), gradient: make([]float64, intents*(o.dimensions+1))})
	}
	return o
}

func (o *objective) eval(at []float64) (value float64, gradient []float64) {
	var wg sync.WaitGroup
	for i := range o.parts {
		wg.Go(func() { o.evalPart(at, &o.parts[i]) })
	}
	wg.Wait()

	coef := at[:len(o.weight)*o.dimensions]
	strength := penalty / float64(len(o.owner))
	value = strength / 2 * dot(coef, coef)
	gradient = make([]float64, len(at))
	add(gradient[:len(coef)], strength, coef)
	for _, p := range o.parts {
		value += p.value
		add(gradient, 1, p.gradient)
	}
	return value, gradient
}

func (o *objective) evalPart(at []float64, p *part) {
	d, intents := o.dimensions, len(o.weight)
	coef, bias := at[:intents*d], at[intents*d:]
	p.value = 0
	clear(p.gradient)
	z := make([]float64, intents)
	for n := p.from; n < p.to; n++ {
		x, owner := o.vectors[n*d:(n+1)*d], int(o.owner[n])
		for i := range z {
			z[i] = dot(coef[i*d:(i+1)*d], x) + bias[i]
		}
		own := z[owner]
		p.value += o.weight[owner] * (softmax(z) - own)
		z[owner]--
		for i, slope := range z {
			slope *= o.weight[owner]
			add(p.gradient[i*d:(i+1)*d], slope, x)
			p.gradient[intents*d+i] += slope
		}
	}
}

// add adds k times b to a.
func add(a []float64, k float64, b []float64) {
	b = b[:len(a)]
	for i := range a {
		a[i] += k * b[i]
	}
}

func scale(a []float64, k float64) {
	for i := range a {
		a[i] *= k
	}
}

func largest(a []float64) float64 {
	top := 0.0
	for _, x := range a {
		top = max(top, math.Abs(x))
	}
	return top
}
