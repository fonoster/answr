// Package limit bounds what a file made by somebody else can cost, and what an error shows of it.
package limit

import (
	"fmt"
	"io"
)

// The most a file of a bundle can have.
const (
	JSONSize = 4 << 20 // decoded, JSON can take 50 times its size
	FileSize = 64 << 20

	ClipSize  = 4 << 20   // a recording, of almost 3 minutes
	ClipsSize = 256 << 20 // all of them
)

// Read reads a file of at most size bytes, and stops there. It never asks for the size, which can be a lie.
func Read(r io.Reader, path string, size int) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, int64(size)+1))
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	if len(data) > size {
		return nil, fmt.Errorf("%s is over the limit of %d MiB", path, size>>20)
	}
	return data, nil
}

// maxShown is how many characters an error shows of a name or value. The formats set no limit on names, and a hundred
// problems can be about the same one.
const maxShown = 80

// Short cuts a name or value of a file for an error.
func Short(text string) string {
	characters := 0
	for i := range text {
		if characters == maxShown {
			return text[:i] + "…"
		}
		characters++
	}
	return text
}
