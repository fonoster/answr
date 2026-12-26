//go:build unix

package onnx

import (
	"errors"
	"os"
	"syscall"
)

var errOpen = errors.New("another process has the file open")

// openAlone opens a file to read and write, or fails with errOpen while another process has it from here.
func openAlone(path string) (*os.File, error) {
	for {
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
		if err != nil {
			return nil, err
		}
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			f.Close()
			if errors.Is(err, syscall.EWOULDBLOCK) {
				return nil, errOpen
			}
			return nil, &os.PathError{Op: "locking", Path: path, Err: err}
		}
		mine, err := f.Stat()
		if err != nil {
			f.Close()
			return nil, err
		}
		if there, err := os.Stat(path); err == nil && os.SameFile(mine, there) {
			return f, nil
		}
		f.Close() // the other one renamed or removed it in the meantime
	}
}

// closeAnd renames or removes a file of openAlone before anyone else can have it.
func closeAnd(f *os.File, do func() error) error { return errors.Join(do(), f.Close()) }
