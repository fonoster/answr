package onnx

import (
	"encoding/json/v2"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/text/unicode/norm"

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
	check := func(text string, want []int64) {
		t.Helper()
		got, err := tokens.encode(text)
		if err != nil {
			t.Errorf("%+q: %v", text, err)
		} else if !slices.Equal(got, want) {
			t.Errorf("%+q\n got %v\nwant %v", text, got, want)
		}
	}
	decomposed := 0
	for _, row := range reference.Rows {
		check(row.Clean, row.IDs)
		// The same sentence, with each accent as a character of its own.
		if text := norm.NFD.String(row.Clean); text != norm.NFC.String(row.Clean) {
			check(text, row.IDs)
			decomposed++
		}
	}
	if decomposed != 45 {
		t.Errorf("%d sentences have an accent, not 45", decomposed)
	}
}

func TestModelTokenizerPanicIsAnError(t *testing.T) {
	tokens, err := loadTokenizer(config(t).Tokenizer, model.MaxTokens)
	if err != nil {
		t.Fatal(err)
	}
	// No single character has this Greek letter with this mark, and the library panics on the pair.
	_, err = tokens.encode("\u03d1\u0339")
	wantError(t, err, "panicked")
}

func TestModelTokenizerReplacesInvalidUTF8(t *testing.T) {
	tokens, err := loadTokenizer(config(t).Tokenizer, model.MaxTokens)
	if err != nil {
		t.Fatal(err)
	}
	want, err := tokens.encode("book \uFFFD a cleaning")
	if err != nil {
		t.Fatal(err)
	}
	got, err := tokens.encode("book \xff\xcc a cleaning")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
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
