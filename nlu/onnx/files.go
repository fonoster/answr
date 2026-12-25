package onnx

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"strings"

	hf "github.com/sugarme/tokenizer"
	"github.com/sugarme/tokenizer/pretrained"
	"golang.org/x/text/unicode/norm"
)

func checkDigest(what, path, want string) error {
	got, err := digestOf(path)
	if err != nil {
		return fmt.Errorf("the %s: %w", what, err)
	}
	if got != want {
		return fmt.Errorf("the %s %s has the digest %s, not %s", what, path, got, want)
	}
	return nil
}

func digestOf(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("sha256:%x", h.Sum(nil)), nil
}

// tokenizer splits a sentence into the ids that the model reads. It is safe for concurrent use.
type tokenizer interface {
	encode(text string) ([]int64, error)
}

type sugarme struct{ *hf.Tokenizer }

func loadTokenizer(path string, maxTokens int) (tokenizer, error) {
	t, err := pretrained.FromFile(path)
	if err != nil {
		return nil, err
	}
	// The file asks to fill every sentence up to 128 tokens.
	t.WithPadding(nil)
	t.WithTruncation(&hf.TruncationParams{MaxLength: maxTokens, Strategy: hf.LongestFirst})
	return sugarme{t}, nil
}

func (s sugarme) encode(text string) (ids []int64, err error) {
	// A panic of the library would end every call of the process.
	defer func() {
		if r := recover(); r != nil {
			ids, err = nil, fmt.Errorf("the tokenizer panicked: %v", r)
		}
	}()
	// The library can't read an accent that is a character of its own, as in an "n" and a tilde.
	text = norm.NFC.String(strings.ToValidUTF8(text, "\uFFFD"))
	encoding, err := s.EncodeSingle(text, true)
	if err != nil {
		return nil, err
	}
	ids = make([]int64, len(encoding.Ids))
	for i, id := range encoding.Ids {
		ids[i] = int64(id)
	}
	return ids, nil
}
