//go:build windows

package updater

import (
	"time"

	"golang.org/x/sys/windows"
)

// WaitForProcessExit waits up to timeout for the specified Windows PID to exit.
func WaitForProcessExit(pid int, timeout time.Duration) {
	if pid <= 0 {
		return
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		// Process already exited or inaccessible.
		return
	}
	defer windows.CloseHandle(h)

	ms := uint32(timeout.Milliseconds())
	if ms == 0 {
		ms = 5000
	}
	_, _ = windows.WaitForSingleObject(h, ms)
}
