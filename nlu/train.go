package nlu

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"

	"github.com/fonoster/answr/spec"
)

const (
	penalty     = 0.05
	maxGradient = 1e-6
	maxSteps    = 3000
	pairs       = 10
	partSize    = 16 // rows for each goroutine. No sum is split, so they round the same on any number of processors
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
	if m, ok := e.(rememberer); ok {
		return m.memory().learn(ctx, x)
	}
	return learn(ctx, e, x, wordFeatures)
}

func learn(ctx context.Context, e Embedder, x Examples, words int) (*Head, []Result, error) {
	h := &Head{model: e.Model(), words: words, intents: slices.Sorted(maps.Keys(x))}
	h.vocabulary = vocabulary(h.intents, x)
	var texts []string
	var spelled [][]feature
	var round []int // of each phrasing. It is what the classifier of that round isn't trained on
	for i, intent := range h.intents {
		for n, text := range x[intent].Train {
			clean := Clean(text)
			v, err := embed(ctx, e, clean)
			if err != nil {
				return nil, nil, err
			}
			spelled = append(spelled, spell(clean, words))
			h.vectors = append(h.vectors, v...)
			h.owner = append(h.owner, int32(i))
			texts = append(texts, text)
			if len(x[intent].Train) == 1 {
				n = -1 // no classifier can do without it
			}
			round = append(round, n%rounds)
		}
	}
	for i, intent := range h.intents {
		for _, text := range x[intent].Alone {
			v, err := embed(ctx, e, Clean(text))
			if err != nil {
				return nil, nil, err
			}
			h.alone = append(h.alone, v...)
			h.aloneOwner = append(h.aloneOwner, int32(i))
		}
	}
	if err := h.fit(ctx, spelled); err != nil {
		return nil, nil, err
	}

	// One round after another: each needs hundreds of MB with many intents, and its sums already use every processor.
	found := make([]best, len(texts))
	d := h.model.Dimensions
	for r := range rounds {
		if !slices.Contains(round, r) {
			continue
		}
		part := &Head{model: h.model, words: words, intents: h.intents}
		var spelt [][]feature
		for i, of := range round {
			if of != r {
				part.vectors = append(part.vectors, h.vectors[i*d:(i+1)*d]...)
				part.owner = append(part.owner, h.owner[i])
				spelt = append(spelt, spelled[i])
			}
		}
		if err := part.fit(ctx, spelt); err != nil {
			return nil, nil, err
		}
		for i, of := range round {
			if of == r {
				found[i] = part.best(h.vectors[i*d:(i+1)*d], spelled[i])
			}
		}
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
func (h *Head) fit(ctx context.Context, spelled [][]feature) error {
	used, spelled := onlyUsed(spelled)
	coef, bias, err := fit(ctx, newObjective(h.vectors, spelled, len(used), h.owner, len(h.intents)))
	if err != nil {
		return fmt.Errorf("training the classifier: %w", err)
	}
	h.coef, h.bias = make([]float32, len(h.intents)*(h.model.Dimensions+h.words)), toFloat32(bias)
	for i := range h.intents {
		from, to := coef[i*(h.model.Dimensions+len(used)):], h.coef[i*(h.model.Dimensions+h.words):]
		for j := range h.model.Dimensions {
			to[j] = float32(from[j])
		}
		for j, at := range used {
			to[h.model.Dimensions+at] = float32(from[h.model.Dimensions+j])
		}
	}
	return nil
}

// onlyUsed numbers again the features that some phrasing has, and says which they were. The weight of any other stays 0, so
// training without it gives the same weights, bit for bit, in a fraction of the time.
func onlyUsed(spelled [][]feature) (used []int, out [][]feature) {
	at := map[int]int{}
	for _, features := range spelled {
		for _, f := range features {
			at[f.at] = 0
		}
	}
	used = slices.Sorted(maps.Keys(at))
	for i, feature := range used {
		at[feature] = i
	}
	for _, features := range spelled {
		renamed := slices.Clone(features)
		for i, f := range renamed {
			renamed[i].at = at[f.at]
		}
		out = append(out, renamed)
	}
	return used, out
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

// closeCost is how fast a pair of thresholds counts less, as a share of the lowest cost.
const closeCost = 0.04

// thresholds is the mean of all pairs, where one counts less the more it costs above the lowest. A wrong intent costs as much
// as three misses. The best pair alone won't do: processors round differently, and that is enough to make another one the
// best, which moves a threshold by 0.05 and loses sentences that are right at it.
func thresholds(rows []checked) (minConfidence, minSimilarity float64) {
	type pair struct{ confidence, similarity, cost float64 }
	var all []pair
	lowest := math.Inf(1)
	for c := 20; c <= 70; c += 5 {
		for s := 30; s <= 70; s += 5 {
			p := pair{confidence: float64(c) / 100, similarity: float64(s) / 100}
			for _, row := range rows {
				switch row.best.decide(p.confidence, p.similarity) {
				case row.want:
				case spec.OffMap:
					p.cost++
				default:
					p.cost += 3
				}
			}
			lowest = min(lowest, p.cost)
			all = append(all, p)
		}
	}
	sum := 0.0
	for _, p := range all {
		counts := math.Exp((lowest - p.cost) / (closeCost * max(lowest, 1)))
		sum += counts
		minConfidence += counts * p.confidence
		minSimilarity += counts * p.similarity
	}
	return math.Round(100*minConfidence/sum) / 100, math.Round(100*minSimilarity/sum) / 100
}

// fit finds the weights of a logistic regression where every intent counts the same, however many phrasings it has. It
// uses L-BFGS (Nocedal and Wright, Numerical Optimization, algorithms 7.4 and 7.5) with a backtracking line search. Its steps
// reuse the same memory, because with many intents each of these lists takes megabytes.
func fit(ctx context.Context, o *objective) (coef, bias []float64, err error) {
	size := (o.width() + 1) * len(o.weight)
	at, gradient := make([]float64, size), make([]float64, size)
	next, nextGradient := make([]float64, size), make([]float64, size)
	direction := make([]float64, size)
	value := o.eval(at, gradient)

	type pair struct {
		step, change []float64 // of the weights, and of the gradient
		product      float64
	}
	var history []pair
	for range maxSteps {
		if largest(gradient) <= maxGradient {
			coef, bias = o.byIntent(at)
			return coef, bias, nil
		}
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}

		copy(direction, gradient)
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

		nextValue, err := o.search(at, value, direction, dot(gradient, direction), next, nextGradient)
		if err != nil {
			return nil, nil, err
		}
		// The function is strictly convex where the biases add up to zero, so the product is always positive.
		var p pair
		if len(history) < pairs {
			p = pair{step: make([]float64, size), change: make([]float64, size)}
		} else {
			p, history = history[0], history[1:]
		}
		copy(p.step, next)
		add(p.step, -1, at)
		copy(p.change, nextGradient)
		add(p.change, -1, gradient)
		p.product = dot(p.step, p.change)
		history = append(history, p)
		at, next, value = next, at, nextValue
		gradient, nextGradient = nextGradient, gradient
	}
	return nil, nil, fmt.Errorf("no minimum after %d steps", maxSteps)
}

// search halves the step until the function goes down enough for it (the Armijo condition). It fills in next and its gradient.
func (o *objective) search(at []float64, value float64, direction []float64, slope float64, next, gradient []float64) (float64, error) {
	for step := 1.0; step > 1e-15; step /= 2 {
		copy(next, at)
		add(next, step, direction)
		if nextValue := o.eval(next, gradient); nextValue <= value+1e-4*step*slope {
			return nextValue, nil
		}
	}
	return 0, errors.New("no step makes the function smaller")
}

// objective is the function that training makes as small as possible. Its weights have a row for each feature, with a number
// for each intent, and a last row with the biases. In that order each row of a gradient is a sum of its own, so goroutines share
// one gradient, and every sum has the same order on any number of processors.
type objective struct {
	vectors    []float64   // a row of dimensions for each phrasing
	columns    []float64   // the same numbers, a row of phrasings for each dimension
	spelled    [][]feature // of each phrasing
	spelledBy  [][]feature // the other way around: the phrasings that have each feature of the words
	owner      []int32
	weight     []float64 // of a phrasing of each intent
	dimensions int
	words      int
	costs      []float64 // of each phrasing
	slopes     []float64 // a row for each phrasing, with a number for each intent
}

// width is how many coefficients an intent has: those of the vector, and then those of the words.
func (o *objective) width() int { return o.dimensions + o.words }

func newObjective(vectors []float32, spelled [][]feature, words int, owner []int32, intents int) *objective {
	n := len(owner)
	o := &objective{
		vectors:    make([]float64, len(vectors)),
		columns:    make([]float64, len(vectors)),
		spelled:    spelled,
		spelledBy:  make([][]feature, words),
		words:      words,
		owner:      owner,
		weight:     make([]float64, intents),
		dimensions: len(vectors) / n,
		costs:      make([]float64, n),
		slopes:     make([]float64, n*intents),
	}
	for i, v := range vectors {
		o.vectors[i] = float64(v)
		o.columns[i%o.dimensions*n+i/o.dimensions] = float64(v)
	}
	for i, features := range spelled {
		for _, f := range features {
			o.spelledBy[f.at] = append(o.spelledBy[f.at], feature{i, f.value})
		}
	}
	count := make([]int, intents)
	for _, i := range owner {
		count[i]++
	}
	for i, c := range count {
		o.weight[i] = 1 / float64(intents*c)
	}
	return o
}

// byIntent gives the coefficients of each intent together, and then the biases.
func (o *objective) byIntent(at []float64) (coef, bias []float64) {
	w, intents := o.width(), len(o.weight)
	coef = make([]float64, w*intents)
	for i, v := range at[:w*intents] {
		coef[i%intents*w+i/intents] = v
	}
	return coef, at[w*intents:]
}

// eval gives the value of the function, and fills in its gradient.
func (o *objective) eval(at, gradient []float64) float64 {
	n, d, w, intents := len(o.owner), o.dimensions, o.width(), len(o.weight)
	coef, bias := at[:w*intents], at[w*intents:]
	inParts(n, func(i int) {
		z, owner := o.slopes[i*intents:(i+1)*intents], o.owner[i]
		copy(z, bias)
		addRows(z, o.vectors[i*d:(i+1)*d], coef)
		if o.words > 0 {
			for _, f := range o.spelled[i] {
				add(z, f.value, coef[(d+f.at)*intents:])
			}
		}
		own := z[owner]
		o.costs[i] = o.weight[owner] * (softmax(z) - own)
		z[owner]--
		scale(z, o.weight[owner])
	})

	strength := penalty / float64(n)
	value := strength / 2 * dot(coef, coef)
	for _, cost := range o.costs {
		value += cost
	}
	inParts(w+1, func(j int) {
		g := gradient[j*intents : (j+1)*intents]
		clear(g)
		switch {
		case j < d:
			addRows(g, o.columns[j*n:(j+1)*n], o.slopes)
		case j < w:
			for _, f := range o.spelledBy[j-d] {
				add(g, f.value, o.slopes[f.at*intents:])
			}
		default:
			for i := range n {
				add(g, 1, o.slopes[i*intents:])
			}
			return // the biases have no penalty
		}
		add(g, strength, coef[j*intents:])
	})
	return value
}

// inParts calls do with each number under n, from several goroutines.
func inParts(n int, do func(i int)) {
	var wg sync.WaitGroup
	for from := 0; from < n; from += partSize {
		wg.Go(func() {
			for i := from; i < min(from+partSize, n); i++ {
				do(i)
			}
		})
	}
	wg.Wait()
}

// addRows adds to a each row of rows, times its number in k. Four at once are faster, because a is read and written once for them.
func addRows(a, k, rows []float64) {
	w := len(a)
	for len(k) >= 4 {
		k0, k1, k2, k3 := k[0], k[1], k[2], k[3]
		b0, b1, b2, b3 := rows[:w], rows[w:2*w], rows[2*w:3*w], rows[3*w:4*w]
		for i := range a {
			a[i] += k0*b0[i] + k1*b1[i] + k2*b2[i] + k3*b3[i]
		}
		k, rows = k[4:], rows[4*w:]
	}
	for i, k := range k {
		add(a, k, rows[i*w:])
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

// vocabulary says which intents have each word in their phrasings.
func vocabulary(intents []string, x Examples) map[string][]int32 {
	out := map[string][]int32{}
	for i, intent := range intents {
		for _, text := range slices.Concat(x[intent].Train, x[intent].Alone) {
			for _, word := range strings.Fields(Clean(text)) {
				if of := out[word]; len(of) == 0 || of[len(of)-1] != int32(i) {
					out[word] = append(of, int32(i))
				}
			}
		}
	}
	return out
}
