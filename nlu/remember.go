package nlu

import (
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"slices"
	"sync"
)

// Remember gives an Embedder that asks e only once for each sentence, and with which Learn trains only once on the same
// phrasings. Training again after a few new phrasings is then fast. What already remembers stays as it is.
func Remember(e Embedder) *Memory {
	if m, ok := e.(rememberer); ok {
		return m.memory()
	}
	return &Memory{Embedder: e, vectors: map[string][]float32{}, trained: map[[sha256.Size]byte]training{}}
}

type rememberer interface{ memory() *Memory }

// Memory is what Remember gives. It can be used by several goroutines.
type Memory struct {
	Embedder
	mu      sync.Mutex
	vectors map[string][]float32
	trained map[[sha256.Size]byte]training
}

type training struct {
	head    *Head
	results []Result
}

func (m *Memory) memory() *Memory { return m }

// Embed gives the vector of a clean sentence.
func (m *Memory) Embed(ctx context.Context, clean string) ([]float32, error) {
	m.mu.Lock()
	v, ok := m.vectors[clean]
	m.mu.Unlock()
	if ok {
		return v, nil
	}
	v, err := m.Embedder.Embed(ctx, clean)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	m.vectors[clean] = v
	m.mu.Unlock()
	return v, nil
}

func (m *Memory) learn(ctx context.Context, x Examples) (*Head, []Result, error) {
	data, err := json.Marshal(x, json.Deterministic(true))
	if err != nil {
		return nil, nil, err
	}
	key := sha256.Sum256(data)
	m.mu.Lock()
	t, ok := m.trained[key]
	m.mu.Unlock()
	if !ok {
		if t.head, t.results, err = learn(ctx, m, x, wordFeatures); err != nil {
			return nil, nil, err
		}
		m.mu.Lock()
		m.trained[key] = t
		m.mu.Unlock()
	}
	return t.head, slices.Clone(t.results), nil
}
