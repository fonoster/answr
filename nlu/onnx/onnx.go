// Package onnx turns sentences into vectors with the matching model, on this machine. It is the only package with cgo.
package onnx

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	ort "github.com/yalue/onnxruntime_go"

	"github.com/fonoster/answr/spec"
)

const defaultThreads = 2

var model = spec.MatchModel{
	ID:         "Qdrant/paraphrase-multilingual-MiniLM-L12-v2-onnx-Q@faf4aa4225822f3bc6376869cb1164e8e3feedd0",
	Digest:     "sha256:634d0f66c29dc934c8fa72b8a4fe91dd4d420a22f1d82a241058d4316e659a99",
	Tokenizer:  "sha256:fa685fc160bbdbab64058d4fc91b60e62d207e8dc60b9af5c002c5ab946ded00",
	Dimensions: 384,
	MaxTokens:  128,
	Pooling:    "mean",
	Cleaning:   "words-1",
}

// Config says where the files are. Setup downloads them.
type Config struct {
	Model, Tokenizer, Library string // paths
	Threads                   int    // for one sentence. The default is 2
}

// Embedder runs the model. It is safe for concurrent use.
type Embedder struct {
	tokenizer tokenizer
	mu        sync.RWMutex // Close waits for the sentences that are running
	session   *ort.DynamicAdvancedSession
}

// Open loads the model. It fails when the model or the tokenizer isn't the exact file this package is made for.
func Open(c Config) (*Embedder, error) {
	e, err := open(c)
	if err != nil {
		return nil, fmt.Errorf("opening the matching model: %w", err)
	}
	return e, nil
}

func open(c Config) (*Embedder, error) {
	if err := checkDigest("model", c.Model, model.Digest); err != nil {
		return nil, err
	}
	if err := checkDigest("tokenizer", c.Tokenizer, model.Tokenizer); err != nil {
		return nil, err
	}
	t, err := loadTokenizer(c.Tokenizer, model.MaxTokens)
	if err != nil {
		return nil, fmt.Errorf("the tokenizer: %w", err)
	}
	if err := start(c.Library); err != nil {
		return nil, err
	}
	session, err := newSession(c.Model, c.Threads)
	if err != nil {
		return nil, fmt.Errorf("loading %s: %w", c.Model, err)
	}
	return &Embedder{tokenizer: t, session: session}, nil
}

// started is the state of ONNX Runtime, which belongs to the process.
var started struct {
	sync.Mutex
	library string // empty until it starts
}

func start(library string) error {
	library, err := filepath.Abs(library)
	if err != nil {
		return fmt.Errorf("the path of ONNX Runtime: %w", err)
	}
	started.Lock()
	defer started.Unlock()
	if started.library == library {
		return nil
	}
	if started.library != "" {
		return fmt.Errorf("ONNX Runtime already started from %s, and a process can't start another one from %s",
			started.library, library)
	}
	// The official builds send usage data to Microsoft unless this is set before they start.
	if err := os.Setenv("ORT_DISABLE_TELEMETRY", "1"); err != nil {
		return fmt.Errorf("turning off the telemetry of ONNX Runtime: %w", err)
	}
	ort.SetSharedLibraryPath(library)
	if err := ort.InitializeEnvironment(); err != nil {
		if runtime.GOOS == "windows" { // whose error doesn't name what is missing
			err = fmt.Errorf("%w. It needs Microsoft's Visual C++ Redistributable: https://aka.ms/vs/17/release/vc_redist.x64.exe", err)
		}
		return fmt.Errorf("starting ONNX Runtime: %w", err)
	}
	started.library = library
	return nil
}

func newSession(path string, threads int) (*ort.DynamicAdvancedSession, error) {
	if threads == 0 {
		threads = defaultThreads
	}
	options, err := ort.NewSessionOptions()
	if err != nil {
		return nil, err
	}
	defer options.Destroy()
	if err := options.SetIntraOpNumThreads(threads); err != nil {
		return nil, err
	}
	var session *ort.DynamicAdvancedSession
	err = uninterrupted(func() error {
		session, err = ort.NewDynamicAdvancedSession(path,
			[]string{"input_ids", "attention_mask", "token_type_ids"}, []string{"last_hidden_state"}, options)
		return err
	})
	return session, err
}

// Model names the model, for the classifiers trained on it.
func (e *Embedder) Model() spec.MatchModel { return model }

// Embed turns a sentence, already clean, into a vector of length 1.
func (e *Embedder) Embed(ctx context.Context, clean string) ([]float32, error) {
	ids, err := e.tokenizer.encode(clean)
	if err != nil {
		return nil, fmt.Errorf("splitting the sentence into tokens: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	hidden, err := e.run(ids)
	if err != nil {
		return nil, fmt.Errorf("running the matching model: %w", err)
	}
	return pool(hidden), nil
}

// run gives a row of model.Dimensions for each token.
func (e *Embedder) run(ids []int64) ([]float32, error) {
	mask := make([]int64, len(ids))
	for i := range mask {
		mask[i] = 1
	}
	var inputs []ort.Value
	for _, values := range [][]int64{ids, mask, make([]int64, len(ids))} {
		t, err := ort.NewTensor(ort.NewShape(1, int64(len(ids))), values)
		if err != nil {
			return nil, err
		}
		defer t.Destroy()
		inputs = append(inputs, t)
	}
	// Its memory is a Go slice, which stays valid after Destroy.
	hidden, err := ort.NewEmptyTensor[float32](ort.NewShape(1, int64(len(ids)), int64(model.Dimensions)))
	if err != nil {
		return nil, err
	}
	defer hidden.Destroy()

	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.session == nil {
		return nil, errors.New("it is closed")
	}
	if err := uninterrupted(func() error { return e.session.Run(inputs, []ort.Value{hidden}) }); err != nil {
		return nil, err
	}
	return hidden.GetData(), nil
}

// pool averages the rows and scales the result to length 1.
func pool(hidden []float32) []float32 {
	sum := make([]float64, model.Dimensions)
	for i, x := range hidden {
		sum[i%len(sum)] += float64(x)
	}
	length := 0.0
	for _, x := range sum {
		length += x * x
	}
	length = math.Sqrt(length)
	v := make([]float32, len(sum))
	for i, x := range sum {
		v[i] = float32(x / length)
	}
	return v
}

// Close frees the model. ONNX Runtime stays loaded, so Open works again.
func (e *Embedder) Close() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.session == nil {
		return nil
	}
	err := e.session.Destroy()
	e.session = nil
	if err != nil {
		return fmt.Errorf("closing the matching model: %w", err)
	}
	return nil
}
