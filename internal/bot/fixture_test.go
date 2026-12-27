package bot

import (
	"os"
	"path/filepath"
	"testing"
)

// newBot prepares a creation request backed by a temporary Rust source file so tests
// can change or remove the file between preview and submission.
func newBot(t *testing.T) Request {
	t.Helper()
	path := filepath.Join(t.TempDir(), "submission.rs")
	if e := os.WriteFile(path, []byte("fn main() {}\n"), 0600); e != nil {
		t.Fatal(e)
	}
	return Request{
		Action:     "create",
		Game:       "Amazons",
		Name:       "Demo",
		Language:   "rs",
		Protocol:   "simple",
		Persistent: true,
		Source:     path,
	}
}
