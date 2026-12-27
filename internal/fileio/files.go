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

func Digest(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }

func SaveNew(path string, data []byte) (string, error) {
	dir := filepath.Dir(path)
	if e := os.MkdirAll(dir, 0700); e != nil {
		return "", e
	}
	abs, e := filepath.Abs(dir)
	if e != nil {
		return "", e
	}
	abs, e = filepath.EvalSymlinks(abs)
	if e != nil {
		return "", e
	}
	p := filepath.Join(abs, filepath.Base(path))
	if e = bz.WriteAtomic(p, data, false); e != nil {
		return "", e
	}
	return p, nil
}

func ReadLocal(path string, limit int64) ([]byte, error) {
	st, e := os.Stat(path)
	if e != nil || !st.Mode().IsRegular() {
		return nil, bz.Invalid("Choose a regular local file.")
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, limit+1))
	if e != nil {
		return nil, e
	}
	if int64(len(b)) > limit {
		return nil, bz.Invalid("File exceeds the read limit.")
	}
	return b, nil
}

func Metadata(data []byte) bz.Object { return bz.Object{"bytes": len(data), "sha256": Digest(data)} }

var digestRE = regexp.MustCompile(`^[0-9a-f]{64}$`)

func HasDigest(m bz.Object) bool {
	n, ok := bz.Number(m["bytes"])
	return ok && n >= 0 && digestRE.MatchString(m.String("sha256"))
}
