//go:build windows

package state

import (
	"os"

	"golang.org/x/sys/windows"
)

// lockFile locks the first byte of the shared lock file and fails immediately
// if another process holds it.
func lockFile(f *os.File) error {
	const flags = windows.LOCKFILE_EXCLUSIVE_LOCK | windows.LOCKFILE_FAIL_IMMEDIATELY
	return windows.LockFileEx(windows.Handle(f.Fd()), flags, 0, 1, 0, &windows.Overlapped{})
}

// terminalName returns an empty string on Windows, where callerID uses session
// variables instead of a Unix terminal device.
func terminalName() string { return "" }
