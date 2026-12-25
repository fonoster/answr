//go:build unix

package onnx

// #include <signal.h>
//
// static int change_preemption(int how) {
//	sigset_t set;
//	sigemptyset(&set);
//	sigaddset(&set, SIGURG);
//	return pthread_sigmask(how, &set, NULL);
// }
// static int hold_preemption(void) { return change_preemption(SIG_BLOCK); }
// static int allow_preemption(void) { return change_preemption(SIG_UNBLOCK); }
import "C"

import (
	"fmt"
	"runtime"
	"syscall"
)

// uninterrupted calls ONNX Runtime without the signal that Go preempts a thread with. On an M4, that signal damages what the
// SME kernels are computing: with several sentences at once, some vectors came out slightly wrong and nothing failed.
func uninterrupted(call func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if code := C.hold_preemption(); code != 0 {
		return fmt.Errorf("holding the signals of the thread: %w", syscall.Errno(code))
	}
	defer C.allow_preemption()
	return call()
}
