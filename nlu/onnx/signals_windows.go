package onnx

// uninterrupted only calls: Go preempts a thread without signals on Windows.
func uninterrupted(call func() error) error { return call() }
