package onnx

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCached(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ANSWR_CACHE", dir)
	missing := "the matching model isn't in " + dir + ": run .scripts/fetch-model.sh"
	if _, err := Cached(); err == nil || err.Error() != missing {
		t.Errorf("got %v", err)
	}

	for _, path := range []string{
		"minilm/model_optimized.onnx", "minilm/tokenizer.json",
		"onnxruntime-1.32.0/lib/libonnxruntime.so", "onnxruntime-1.32.0/lib/libonnxruntime.dylib",
	} {
		path = filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c, err := Cached()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "minilm", "model_optimized.onnx"); c.Model != want {
		t.Errorf("got %q, want %q", c.Model, want)
	}
	if err := os.Remove(c.Library); err != nil {
		t.Fatal(err)
	}
	if _, err := Cached(); err == nil || err.Error() != missing {
		t.Errorf("without the library: got %v", err)
	}
}
