// Package modeltest finds the files that answr setup downloads, for the tests that run the real model.
package modeltest

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Files gives the paths of the model, its tokenizer and ONNX Runtime. It skips the test unless ANSWR_MODEL_TESTS is 1, and
// then a missing file is a failure.
func Files(t *testing.T) (model, tokenizer, library string) {
	t.Helper()
	if os.Getenv("ANSWR_MODEL_TESTS") != "1" {
		t.Skip("needs the matching model: run answr setup and set ANSWR_MODEL_TESTS=1")
	}
	cache := os.Getenv("ANSWR_CACHE")
	if cache == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			t.Fatal(err)
		}
		cache = filepath.Join(home, ".cache", "answr")
	}
	name := "libonnxruntime.so"
	switch runtime.GOOS {
	case "darwin":
		name = "libonnxruntime.dylib"
	case "windows":
		name = "onnxruntime.dll"
	}
	model = filepath.Join(cache, "minilm", "model_optimized.onnx")
	tokenizer = filepath.Join(cache, "minilm", "tokenizer.json")
	library = filepath.Join(cache, "onnxruntime-1.32.0", "lib", name)
	for _, file := range []string{model, tokenizer, library} {
		if _, err := os.Stat(file); err != nil {
			t.Fatalf("run answr setup first: %v", err)
		}
	}
	return model, tokenizer, library
}
