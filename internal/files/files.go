// Package files writes files so that a stop can't leave half of one.
package files

import (
	"errors"
	"os"
	"path/filepath"
)

// Replace writes a file under another name and then renames it, so nobody ever sees half of it.
func Replace(path string, data []byte) (err error) {
	f, err := create(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.Remove(f.Name())
		}
	}()
	_, err = f.Write(data)
	// CreateTemp lets only its owner read the file.
	if err := errors.Join(err, f.Chmod(0o644), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// CanWrite makes a directory if it isn't there, and tries to write in it.
func CanWrite(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := create(dir)
	if err != nil {
		return err
	}
	return errors.Join(f.Close(), os.Remove(f.Name()))
}

func create(dir string) (*os.File, error) { return os.CreateTemp(dir, ".answr-*") }
