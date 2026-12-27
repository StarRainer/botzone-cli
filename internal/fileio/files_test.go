package fileio

import (
	"path/filepath"
	"testing"
)

// TestSaveNewAndReadLimit checks that a second save preserves the first file and that
// the read limit accepts an exact fit.
func TestSaveNewAndReadLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "source.txt")
	if _, err := SaveNew(path, []byte("first")); err != nil {
		t.Fatal(err)
	}
	if _, err := SaveNew(path, []byte("second")); err == nil {
		t.Fatal("overwrote an existing file")
	}
	data, err := ReadLocal(path, 5)
	if err != nil || string(data) != "first" {
		t.Fatalf("expected original file at the size limit, got %q, %v", data, err)
	}
	if _, err := ReadLocal(path, 4); err == nil {
		t.Fatal("accepted an oversized file")
	}
}
