// Package fileio reads bounded local inputs and saves downloads without overwriting files.
package fileio

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"regexp"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
)

// Digest returns the lowercase hexadecimal SHA-256 digest used for local and
// remote content comparisons.
func Digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// SaveNew resolves the parent directory but leaves the final name untouched.
// WriteAtomic must fail if anything already occupies that name.
func SaveNew(path string, data []byte) (string, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	directory, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", err
	}
	destination := filepath.Join(directory, filepath.Base(path))
	if err = bz.WriteAtomic(destination, data, false); err != nil {
		return "", err
	}
	return destination, nil
}

// ReadLocal reads a regular file and checks one byte beyond the limit to distinguish
// an exact fit from an oversized input.
func ReadLocal(path string, limit int64) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, bz.Invalid("Choose a regular local file.")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, bz.Invalid("File exceeds the read limit.")
	}
	return data, nil
}

// Metadata records the byte length and SHA-256 digest used to verify
// transfers and compare previews.
func Metadata(data []byte) bz.Object {
	return bz.Object{"bytes": len(data), "sha256": Digest(data)}
}

var digestRE = regexp.MustCompile(`^[0-9a-f]{64}$`)

// HasDigest checks the shape of saved metadata without reading the file.
func HasDigest(metadata bz.Object) bool {
	size, ok := bz.Number(metadata["bytes"])
	return ok && size >= 0 && digestRE.MatchString(metadata.String("sha256"))
}
