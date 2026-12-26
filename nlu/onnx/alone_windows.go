package onnx

import (
	"errors"
	"os"
	"syscall"
)

var errOpen = errors.New("another process has the file open")

const sharingViolation = syscall.Errno(32)

// openAlone opens a file to read and write, or fails with errOpen while another process has it open.
func openAlone(path string) (*os.File, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	const share = 0 // with nobody
	handle, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE, share, nil, syscall.OPEN_ALWAYS,
		syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if errors.Is(err, sharingViolation) {
		return nil, errOpen
	} else if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(handle), path), nil
}

// closeAnd renames or removes a file of openAlone. Windows can't do that while it is open.
func closeAnd(f *os.File, do func() error) error { return errors.Join(f.Close(), do()) }
