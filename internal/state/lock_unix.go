//go:build !windows

package state

import (
	"fmt"
	"os"
	"syscall"

	"golang.org/x/term"
)

// lockFile takes an exclusive advisory lock without waiting for other callers.
func lockFile(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}

// terminalName identifies a terminal for callers without a task ID, falling back to
// the SSH terminal or device number when procfs is unavailable.
func terminalName() string {
	// Prefer stderr because callers may pipe stdin or capture stdout.
	files := []*os.File{os.Stdin, os.Stdout, os.Stderr}
	for _, fd := range []int{2, 0, 1} {
		if !term.IsTerminal(fd) {
			continue
		}
		if name, err := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", fd)); err == nil {
			return name
		}
		if name := os.Getenv("SSH_TTY"); name != "" {
			return name
		}
		if info, err := files[fd].Stat(); err == nil {
			if stat, ok := info.Sys().(*syscall.Stat_t); ok {
				return fmt.Sprintf("tty:%d", stat.Rdev)
			}
		}
	}
	return ""
}
