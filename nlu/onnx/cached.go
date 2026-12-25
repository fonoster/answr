package onnx

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
)

// Where each file is in the cache.
var (
	modelPath     = filepath.Join("minilm", "model_optimized.onnx")
	tokenizerPath = filepath.Join("minilm", "tokenizer.json")
	libraryPath   = filepath.Join("onnxruntime-1.32.0", "lib", libraryName())
)

func libraryName() string {
	switch runtime.GOOS {
	case "darwin":
		return "libonnxruntime.dylib"
	case "windows":
		return "onnxruntime.dll"
	}
	return "libonnxruntime.so"
}

// cache is $ANSWR_CACHE or ~/.cache/answr.
func cache() (string, error) {
	if dir := os.Getenv("ANSWR_CACHE"); dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("looking for the matching model: %w", err)
	}
	return filepath.Join(home, ".cache", "answr"), nil
}

// ErrMissing is for a model that wasn't downloaded yet.
var ErrMissing = errors.New("the matching model is missing")

// Cached finds what was downloaded, or gives ErrMissing.
func Cached() (Config, error) {
	dir, err := cache()
	if err != nil {
		return Config{}, err
	}
	c := Config{
		Model:     filepath.Join(dir, modelPath),
		Tokenizer: filepath.Join(dir, tokenizerPath),
		Library:   filepath.Join(dir, libraryPath),
	}
	for _, path := range []string{c.Model, c.Tokenizer, c.Library} {
		if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
			return Config{}, fmt.Errorf("%w from %s", ErrMissing, dir)
		} else if err != nil {
			return Config{}, fmt.Errorf("looking for the matching model: %w", err)
		}
	}
	return c, nil
}
