//go:build !windows

package botzone

import (
	"os"
	"path/filepath"
	"syscall"
)

const sessionName = "botzone.session"
const KeySuffix = ".key"

// stateRoot locates the shared CrystaSkills state directory under the user's home,
// returning an empty path if the home is unavailable.
func stateRoot() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".local", "state", "crystaskills")
}

// Redirected returns false because the sandbox marker is specific to Windows.
func Redirected() bool { return false }

// ownerOnly requires ownership by the effective user. Files must be private, while
// directories may allow others to read but never write.
func ownerOnly(info os.FileInfo, dir bool) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	mask := os.FileMode(0077)
	if dir {
		mask = 0022
	}
	return ok && int(stat.Uid) == os.Geteuid() && info.Mode().Perm()&mask == 0
}

// openPrivate refuses to follow a final symlink and avoids blocking if a pipe
// replaces the file before it is opened.
func openPrivate(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}

// Protect returns the original bytes on Unix, where private file permissions and
// ownership checks protect saved sessions.
func Protect(data []byte, decrypt bool) ([]byte, error) { return data, nil }
