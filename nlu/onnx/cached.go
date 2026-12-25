package onnx

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
)

// Cached finds what .scripts/fetch-model.sh downloaded, in $ANSWR_CACHE or ~/.cache/answr.
func Cached() (Config, error) {
	dir := os.Getenv("ANSWR_CACHE")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return Config{}, fmt.Errorf("looking for the matching model: %w", err)
		}
		dir = filepath.Join(home, ".cache", "answr")
	}
	library := "libonnxruntime.so"
	if runtime.GOOS == "darwin" {
		library = "libonnxruntime.dylib"
	}
	c := Config{
		Model:     filepath.Join(dir, "minilm", "model_optimized.onnx"),
		Tokenizer: filepath.Join(dir, "minilm", "tokenizer.json"),
		Library:   filepath.Join(dir, "onnxruntime-1.32.0", "lib", library),
	}
	for _, path := range []string{c.Model, c.Tokenizer, c.Library} {
		if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
			return Config{}, fmt.Errorf("the matching model isn't in %s: run .scripts/fetch-model.sh", dir)
		} else if err != nil {
			return Config{}, fmt.Errorf("looking for the matching model: %w", err)
		}
	}
	return c, nil
}
