//go:build windows

package buildinfo

import (
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

const attachParentProcess = ^uint32(0) // (DWORD)-1

func writeConsoleOutput(s string) {
	if h, err := windows.GetStdHandle(windows.STD_OUTPUT_HANDLE); err == nil && h != 0 && h != windows.InvalidHandle {
		if ft, ftErr := windows.GetFileType(h); ftErr == nil && ft != windows.FILE_TYPE_UNKNOWN {
			_, _ = os.Stdout.WriteString(s)
			return
		}
	}

	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	attachConsole := kernel32.NewProc("AttachConsole")
	r1, _, _ := attachConsole.Call(uintptr(attachParentProcess))
	if r1 != 0 {
		if conOut, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
			_, _ = conOut.WriteString(s)
			_ = conOut.Close()
			return
		}
	}
	fmt.Print(s)
}
