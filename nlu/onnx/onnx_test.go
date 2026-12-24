package onnx

import (
	"encoding/json/v2"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fonoster/answr/nlu/internal/modeltest"
)

func config(t *testing.T) Config {
	t.Helper()
	var c Config
	c.Model, c.Tokenizer, c.Library = modeltest.Files(t)
	return c
}

func wantError(t *testing.T, err error, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if err == nil || !strings.Contains(err.Error(), part) {
			t.Errorf("got the error %v, want one with %q", err, part)
		}
	}
}

func TestModelTokenIDs(t *testing.T) {
	c := config(t)
	data, err := os.ReadFile("../testdata/reference.json")
	if err != nil {
		t.Fatal(err)
	}
	var reference struct {
		Rows []struct {
			Clean string  `json:"clean"`
			IDs   []int64 `json:"ids"`
		} `json:"rows"`
	}
	if err := json.Unmarshal(data, &reference); err != nil {
		t.Fatal(err)
	}
	if len(reference.Rows) != 526 {
		t.Fatalf("got %d rows", len(reference.Rows))
	}
	tokens, err := loadTokenizer(c.Tokenizer, model.MaxTokens)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range reference.Rows {
		got, err := tokens.encode(row.Clean)
		if err != nil {
			t.Errorf("%q: %v", row.Clean, err)
		} else if !slices.Equal(got, row.IDs) {
			t.Errorf("%q\n got %v\nwant %v", row.Clean, got, row.IDs)
		}
	}
}

func TestModelTokenizerNeverPanics(t *testing.T) {
	tokens, err := loadTokenizer(config(t).Tokenizer, model.MaxTokens)
	if err != nil {
		t.Fatal(err)
	}
	// The library panics on an "ñ" made of two characters. An error is fine, and so are the right ids.
	ids, err := tokens.encode("man\u0303ana")
	if want := []int64{0, 55371, 2}; err == nil && !slices.Equal(ids, want) {
		t.Errorf("got %v, want %v", ids, want)
	}
}

func TestModelOpen(t *testing.T) {
	c := config(t)
	wrong := filepath.Join(t.TempDir(), "wrong")
	if err := os.WriteFile(wrong, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	other := c
	other.Model = wrong
	_, err := Open(other)
	wantError(t, err, "the model "+wrong, "digest")

	other = c
	other.Tokenizer = wrong
	_, err = Open(other)
	wantError(t, err, "the tokenizer "+wrong, "digest")

	e, err := Open(c)
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("ORT_DISABLE_TELEMETRY") != "1" {
		t.Error("ONNX Runtime started with its telemetry on")
	}
	first, err := e.Embed(t.Context(), "book a cleaning")
	if err != nil {
		t.Fatal(err)
	}
	length := 0.0
	for _, x := range first {
		length += float64(x) * float64(x)
	}
	if len(first) != e.Model().Dimensions || math.Abs(length-1) > 1e-6 {
		t.Errorf("got %d dimensions with the length %v", len(first), math.Sqrt(length))
	}

	other = c
	other.Library = wrong
	_, err = Open(other)
	wantError(t, err, "already started from "+c.Library, wrong)

	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	_, err = e.Embed(t.Context(), "book a cleaning")
	wantError(t, err, "closed")

	e, err = Open(c)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	again, err := e.Embed(t.Context(), "book a cleaning")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(again, first) {
		t.Error("the vector differs after opening again")
	}
}
