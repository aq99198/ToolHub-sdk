//go:build !windows

package updater

import (
	"syscall"
	"time"
)

// WaitForProcessExit waits up to timeout for the specified Unix PID to exit.
func WaitForProcessExit(pid int, timeout time.Duration) {
	if pid <= 0 {
		return
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); err != nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}
