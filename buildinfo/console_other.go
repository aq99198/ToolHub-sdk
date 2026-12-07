//go:build !windows

package buildinfo

import "fmt"

func writeConsoleOutput(s string) {
	fmt.Print(s)
}
