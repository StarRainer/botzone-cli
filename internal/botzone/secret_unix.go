//go:build !windows

package botzone

import (
	"os"
	"path/filepath"
	"syscall"
)

const sessionName = "botzone.session"
const KeySuffix = ".key"

func stateRoot() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".local", "state", "crystaskills")
}

func Redirected() bool { return false }

// Files must be private. Directories may be readable by others but must
// only be writable by their owner.
func ownerOnly(info os.FileInfo, dir bool) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	mask := os.FileMode(0077)
	if dir {
		mask = 0022
	}
	return ok && int(stat.Uid) == os.Geteuid() && info.Mode().Perm()&mask == 0
}

func openPrivate(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}

// Unix sessions rely on ownership and permission checks for protection.
func Protect(data []byte, decrypt bool) ([]byte, error) { return data, nil }
