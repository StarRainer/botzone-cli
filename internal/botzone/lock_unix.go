//go:build !windows

package botzone

import (
	"fmt"
	"golang.org/x/term"
	"os"
	"syscall"
)

func lockFile(f *os.File) error { return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) }
func terminalName() string {
	for _, fd := range []int{2, 0, 1} {
		if term.IsTerminal(fd) {
			if s, e := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", fd)); e == nil {
				return s
			}
			if name := os.Getenv("SSH_TTY"); name != "" {
				return name
			}
			if info, e := []*os.File{os.Stdin, os.Stdout, os.Stderr}[fd].Stat(); e == nil {
				if st, ok := info.Sys().(*syscall.Stat_t); ok {
					return fmt.Sprintf("tty:%d", st.Rdev)
				}
			}
		}
	}
	return ""
}
