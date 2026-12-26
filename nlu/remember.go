package nlu

import (
	"context"
	"sync"
)

// Remember gives an Embedder that asks e only once for each sentence. Training again after a few new phrasings is then fast.
func Remember(e Embedder) Embedder { return &memory{Embedder: e, vectors: map[string][]float32{}} }

type memory struct {
	Embedder
	mu      sync.Mutex
	vectors map[string][]float32
}

func (m *memory) Embed(ctx context.Context, clean string) ([]float32, error) {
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
